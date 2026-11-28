// qqt-game-over-mock encodes the native settlement request and exercises its
// transport. Proxy mode keeps the test client's existing server connection.
package main

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

//go:embed game-over.example.json
var example []byte

const (
	testServerIP = "152.136.174.65"
	gameTCPPort  = 18000
	maxFrame     = 1024 * 1024
)

func parseBody(raw []byte) (game.GameOverData, error) {
	var data game.GameOverData
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return data, fmt.Errorf("parse GAME_OVER JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return data, errors.New("expected a single GAME_OVER JSON object")
	}
	if data.GameMode != game.SettlementGameModeCompetitive && data.GameMode != game.SettlementGameModeAdventure {
		return data, fmt.Errorf("unsupported GameMode %d", data.GameMode)
	}
	seen := map[uint16]bool{}
	for _, result := range data.Results {
		if result.Result > game.GameResultWin || seen[result.PlayerID] {
			return data, fmt.Errorf("invalid result code or duplicate PlayerID %d", result.PlayerID)
		}
		seen[result.PlayerID] = true
	}
	_, err := data.MarshalNetworkBinary()
	return data, err
}

// fixtureFrame supplies a synthetic envelope for the loopback mock only.
// Live forwarding always takes its envelope from the test client's own frame.
func fixtureFrame(uin uint32, data game.GameOverData) ([]byte, error) {
	body, err := data.MarshalNetworkBinary()
	if err != nil {
		return nil, err
	}
	payload, err := game.MarshalGameEventPayload(uin, 0, game.NotifyGameOverEvent, body)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, 14, 14+len(payload))
	binary.BigEndian.PutUint16(plain[:2], game.GameEventRequestCommand)
	binary.BigEndian.PutUint16(plain[6:8], 1)
	binary.BigEndian.PutUint16(plain[8:10], 3)
	binary.BigEndian.PutUint16(plain[10:12], 0xffff)
	binary.BigEndian.PutUint16(plain[12:14], 1)
	ciphertext, err := qqtea.Encrypt(append(plain, payload...), directory.LocalKey)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 18+len(directory.LocalST), 18+len(directory.LocalST)+len(ciphertext))
	frame = append(frame, ciphertext...)
	binary.BigEndian.PutUint32(frame[:4], uint32(len(frame)))
	binary.BigEndian.PutUint32(frame[4:8], 1)
	binary.BigEndian.PutUint16(frame[8:10], 1)
	binary.BigEndian.PutUint16(frame[10:12], 0xffff)
	binary.BigEndian.PutUint32(frame[12:16], uin)
	frame[16], frame[17] = 1, byte(len(directory.LocalST))
	copy(frame[18:], directory.LocalST)
	return frame, nil
}

func readFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size < 4 || size > maxFrame {
		return nil, fmt.Errorf("invalid TCP frame length %d", size)
	}
	frame := make([]byte, int(size))
	copy(frame, header[:])
	_, err := io.ReadFull(r, frame[4:])
	return frame, err
}

func inspect(frame []byte, uin uint32) (game.GameEvent, game.GameOverData, bool, error) {
	packet, err := game.InspectLocalPacket(frame)
	if err != nil || packet.Command != game.GameEventRequestCommand || packet.Route != 3 || packet.EnvelopeUIN != uin {
		return game.GameEvent{}, game.GameOverData{}, false, nil
	}
	event, err := game.ParseGameEventPayload(packet.Payload)
	if err != nil || event.Schema != game.NotifyGameOverEvent || event.UIN != uin {
		return game.GameEvent{}, game.GameOverData{}, false, nil
	}
	body, err := game.ParseGameOverData(event.Body)
	return event, body, true, err
}

func samePlayersAndMode(original, replacement game.GameOverData) bool {
	if original.GameMode != replacement.GameMode || len(original.Results) != len(replacement.Results) {
		return false
	}
	players := map[uint16]bool{}
	for _, result := range original.Results {
		players[result.PlayerID] = true
	}
	for _, result := range replacement.Results {
		if !players[result.PlayerID] {
			return false
		}
		delete(players, result.PlayerID)
	}
	return true
}

type gameOverProxy struct {
	uin         uint32
	replacement *game.GameOverData
	replaced    atomic.Bool
}

func (p *gameOverProxy) rewrite(frame []byte) []byte {
	_, original, matched, err := inspect(frame, p.uin)
	if !matched {
		return frame
	}
	if err != nil {
		log.Printf("GAME_OVER parse failed: %v", err)
		return frame
	}
	data, _ := json.Marshal(original)
	log.Printf("GAME_OVER UIN %d original body %s", p.uin, data)
	if p.replacement == nil || p.replaced.Load() {
		return frame
	}
	if !samePlayersAndMode(original, *p.replacement) {
		log.Print("replacement skipped: GameMode or PlayerID set differs from the live request")
		return frame
	}
	// The existing relay codec preserves all routing/sequence data and the
	// event's UIN/tag. Its output is also a valid request on the same socket.
	updated, _, err := game.BuildLocalGameOverRelay(frame, *p.replacement)
	if err != nil {
		log.Printf("replacement failed: %v", err)
		return frame
	}
	if !p.replaced.CompareAndSwap(false, true) {
		return frame
	}
	return updated
}

func (p *gameOverProxy) forward(client net.Conn, target string) error {
	defer client.Close()
	upstream, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return err
	}
	defer upstream.Close()
	go func() {
		defer client.Close()
		_, _ = io.Copy(client, upstream)
	}()
	for {
		frame, err := readFrame(client)
		if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		updated := p.rewrite(frame)
		if _, err := upstream.Write(updated); err != nil {
			return err
		}
		if !bytes.Equal(frame, updated) {
			data, _ := json.Marshal(p.replacement)
			log.Printf("GAME_OVER UIN %d sent to %s with body %s", p.uin, target, data)
		}
	}
}

func serve(listen, target string, proxy *gameOverProxy) error {
	host, _, err := net.SplitHostPort(listen)
	if err != nil || !net.ParseIP(host).IsLoopback() || listen == target {
		return errors.New("use a loopback -listen address different from the target")
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	log.Printf("GAME_OVER proxy %s -> %s for test UIN %d", listener.Addr(), target, proxy.uin)
	for {
		client, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			if err := proxy.forward(client, target); err != nil {
				log.Printf("proxy connection: %v", err)
			}
		}()
	}
}

func loopbackMock(frame []byte, uin uint32) (game.GameEvent, game.GameOverData, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return game.GameEvent{}, game.GameOverData{}, err
	}
	defer listener.Close()
	client, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		return game.GameEvent{}, game.GameOverData{}, err
	}
	defer client.Close()
	receiver, err := listener.Accept()
	if err != nil {
		return game.GameEvent{}, game.GameOverData{}, err
	}
	defer receiver.Close()
	deadline := time.Now().Add(5 * time.Second)
	_ = client.SetDeadline(deadline)
	_ = receiver.SetDeadline(deadline)
	if _, err := client.Write(frame); err != nil {
		return game.GameEvent{}, game.GameOverData{}, err
	}
	received, err := readFrame(receiver)
	if err != nil {
		return game.GameEvent{}, game.GameOverData{}, err
	}
	event, data, matched, err := inspect(received, uin)
	if !matched {
		return event, data, errors.New("mock receiver did not recognize GAME_OVER")
	}
	return event, data, err
}

func run() error {
	server := flag.String("server-ip", testServerIP, "target game server IP")
	port := flag.Int("port", gameTCPPort, "target game TCP port")
	proxy := flag.Bool("proxy", false, "forward an authenticated test client's TCP connection")
	listen := flag.String("listen", "127.0.0.1:18000", "local proxy TCP listener")
	file := flag.String("body", "", "GAME_OVER body JSON (omit in proxy mode to observe only)")
	uin := flag.Uint64("uin", 0, "test account UIN (required in proxy mode)")
	flag.Parse()
	ip := net.ParseIP(*server)
	if ip == nil || *port < 1 || *port > 65535 || *uin > math.MaxUint32 {
		return errors.New("invalid -server-ip, -port or -uin")
	}
	target := net.JoinHostPort(ip.String(), strconv.Itoa(*port))
	if *proxy && *uin == 0 {
		return errors.New("-proxy requires an explicit test account -uin")
	}
	if *proxy && *file == "" {
		return serve(*listen, target, &gameOverProxy{uin: uint32(*uin)})
	}
	raw := example
	if *file != "" {
		var err error
		raw, err = os.ReadFile(*file)
		if err != nil {
			return err
		}
	}
	body, err := parseBody(raw)
	if err != nil {
		return err
	}
	if *proxy {
		return serve(*listen, target, &gameOverProxy{uin: uint32(*uin), replacement: &body})
	}
	if *uin == 0 {
		*uin = 1000001
	}
	frame, err := fixtureFrame(uint32(*uin), body)
	if err != nil {
		return err
	}
	event, decoded, err := loopbackMock(frame, uint32(*uin))
	if err != nil {
		return err
	}
	report := struct {
		Mode     string            `json:"mode"`
		Target   string            `json:"configured_target"`
		Command  string            `json:"command"`
		Schema   string            `json:"schema"`
		UIN      uint32            `json:"uin"`
		Body     game.GameOverData `json:"received_body"`
		BodyHex  string            `json:"body_hex"`
		FrameHex string            `json:"frame_hex"`
	}{"loopback_mock", target, "0x0083", "0x0FBB", event.UIN, decoded, hex.EncodeToString(event.Body), hex.EncodeToString(frame)}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(report)
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
