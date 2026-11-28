// qqt-room-pool-smoke exercises an isolated running server through real TCP.
// It deliberately refuses non-loopback endpoints and needs an explicit fixture flag.
package main

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

type peer struct {
	conn      net.Conn
	uin       uint32
	sequence  uint16
	responses chan game.LocalPacketInspection
	errors    chan error
}

func readFrame(conn net.Conn) ([]byte, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	length := binary.BigEndian.Uint32(header)
	if length < 4 || length > 1024*1024 {
		return nil, fmt.Errorf("invalid TCP frame length %d", length)
	}
	frame := make([]byte, int(length))
	copy(frame, header)
	_, err := io.ReadFull(conn, frame[4:])
	return frame, err
}

func exchangeAuth(conn net.Conn, message accountauth.Message) (accountauth.Message, error) {
	frame, err := accountauth.Marshal(message)
	if err != nil {
		return accountauth.Message{}, err
	}
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err = conn.Write(frame); err != nil {
		return accountauth.Message{}, err
	}
	frame, err = readFrame(conn)
	if err != nil {
		return accountauth.Message{}, err
	}
	return accountauth.Unmarshal(frame)
}

func connect(address string, uin uint32, verifier accountauth.Verifier) (*peer, error) {
	conn, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	registration, err := exchangeAuth(conn, accountauth.Message{Type: accountauth.MessageRegister, UIN: uin,
		LauncherVersion: launchercompat.CurrentVersion, Iterations: verifier.Iterations, Salt: verifier.Salt, StoredKey: verifier.StoredKey,
		Nickname: fmt.Sprintf("QA%d", uin), Gender: 1})
	if err != nil || !registration.Accepted {
		return nil, fmt.Errorf("register fixture UIN %d: accepted=%v reason=%s: %w", uin, registration.Accepted, registration.Reason, err)
	}
	challenge, err := exchangeAuth(conn, accountauth.Message{Type: accountauth.MessageHello, UIN: uin, LauncherVersion: launchercompat.CurrentVersion})
	if err != nil || challenge.Type != accountauth.MessageChallenge {
		return nil, fmt.Errorf("fixture challenge %d: %w", uin, err)
	}
	proof, err := accountauth.ClientProof([]byte(accountauth.DefaultPassword), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
	if err != nil {
		return nil, err
	}
	auth, err := exchangeAuth(conn, accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof})
	clear(proof)
	if err != nil || !auth.Accepted {
		return nil, fmt.Errorf("fixture proof %d: accepted=%v reason=%s: %w", uin, auth.Accepted, auth.Reason, err)
	}
	conn.SetDeadline(time.Time{})
	client := &peer{conn: conn, uin: uin, responses: make(chan game.LocalPacketInspection, 256), errors: make(chan error, 1)}
	go func() {
		for {
			frame, err := readFrame(conn)
			if err != nil {
				client.errors <- err
				return
			}
			packet, err := game.InspectLocalPacket(frame)
			if err != nil {
				client.errors <- err
				return
			}
			// Server pushes do not complete the request/response operation.
			if packet.InnerSequence != 0 {
				client.responses <- packet
			}
		}
	}()
	login := make([]byte, 53)
	binary.BigEndian.PutUint32(login[:4], uin)
	copy(login[8:28], []byte(fmt.Sprintf("QA%d", uin)))
	login[28] = 1
	binary.BigEndian.PutUint16(login[32:34], 1)
	login[38] = game.DefaultPlayerProfile().GameInfo.RoleID
	response, err := client.request(game.LoginCommand, 2, 1, login)
	if err != nil {
		return nil, err
	}
	profile, err := game.ParseLoginResponseNetwork(response.Payload)
	if err != nil || profile.NumOfRoom != 400 || profile.MinRoomID != 1 {
		return nil, fmt.Errorf("fixture login UIN %d advertised rooms %d/%d: %w", uin, profile.MinRoomID, profile.NumOfRoom, err)
	}
	ok = true
	return client, nil
}

func (client *peer) request(command, route, section uint16, body []byte) (game.LocalPacketInspection, error) {
	client.sequence++
	plain := make([]byte, 14, 14+len(body))
	binary.BigEndian.PutUint16(plain[0:2], command)
	binary.BigEndian.PutUint16(plain[6:8], client.sequence)
	binary.BigEndian.PutUint16(plain[8:10], route)
	binary.BigEndian.PutUint16(plain[10:12], 0xffff)
	binary.BigEndian.PutUint16(plain[12:14], section)
	plain = append(plain, body...)
	cipher, err := qqtea.Encrypt(plain, directory.LocalKey)
	if err != nil {
		return game.LocalPacketInspection{}, err
	}
	frame := make([]byte, 50, 50+len(cipher))
	frame = append(frame, cipher...)
	binary.BigEndian.PutUint32(frame[:4], uint32(len(frame)))
	binary.BigEndian.PutUint32(frame[4:8], uint32(client.sequence))
	binary.BigEndian.PutUint16(frame[8:10], client.sequence)
	binary.BigEndian.PutUint16(frame[10:12], 0xffff)
	binary.BigEndian.PutUint32(frame[12:16], client.uin)
	frame[16], frame[17] = 1, 32
	copy(frame[18:50], directory.LocalST)
	client.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err = client.conn.Write(frame); err != nil {
		return game.LocalPacketInspection{}, err
	}
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case response := <-client.responses:
			if response.Command == command && response.InnerSequence == client.sequence {
				return response, nil
			}
		case err := <-client.errors:
			return game.LocalPacketInspection{}, err
		case <-deadline.C:
			return game.LocalPacketInspection{}, fmt.Errorf("UIN %d command 0x%04x timed out", client.uin, command)
		}
	}
}

func accountBody(uin uint32, size int) []byte {
	body := make([]byte, size)
	binary.BigEndian.PutUint32(body[:4], uin)
	binary.BigEndian.PutUint32(body[4:8], uint32(time.Now().Unix()))
	return body
}

func roomIDs(payload []byte) ([]uint16, error) {
	if len(payload) < 8 || binary.BigEndian.Uint16(payload[:2]) != 0 {
		return nil, fmt.Errorf("invalid room list")
	}
	count, offset := int(binary.BigEndian.Uint16(payload[3:5])), 5
	var ids []uint16
	for i := 0; i < count; i++ {
		if offset >= len(payload) {
			return nil, io.ErrUnexpectedEOF
		}
		nameLength := int(payload[offset])
		offset++
		if offset+nameLength+11 > len(payload) {
			return nil, io.ErrUnexpectedEOF
		}
		offset += nameLength
		ids = append(ids, binary.BigEndian.Uint16(payload[offset:offset+2]))
		offset += 11
	}
	if offset+3 != len(payload) {
		return nil, fmt.Errorf("room list trailing bytes")
	}
	return ids, nil
}

func run() error {
	address := flag.String("address", "", "isolated fixture game TCP address")
	isolated := flag.Bool("isolated-fixture", false, "confirm the target is a new disposable fixture")
	count := flag.Int("rooms", 400, "number of simultaneously created rooms, 2..400")
	output := flag.String("out", "", "private fixture report file")
	holdUI := flag.Bool("hold-for-ui-fixture", false, "retain the first rooms until stdin closes, leaving the last room free for the isolated native UI test")
	flag.Parse()
	host, port, err := net.SplitHostPort(*address)
	if err != nil || !*isolated || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() || port == "18000" || *count < 2 || *count > 400 || *output == "" {
		return fmt.Errorf("require a random loopback port, -isolated-fixture, -rooms 2..400 and -out")
	}
	if _, err := strconv.Atoi(port); err != nil {
		return err
	}
	verifier, err := accountauth.NewVerifier(accountauth.DefaultPassword)
	if err != nil {
		return err
	}
	var clients []*peer
	defer func() {
		for _, client := range clients {
			client.conn.Close()
		}
	}()
	report := map[string]any{"status": "running", "address": *address, "requested_rooms": *count, "transport": "real TCP; account proof; original QQTEA envelope", "client_gui_executed": false}
	var samples []map[string]any
	for index := 1; index <= *count+1; index++ {
		client, err := connect(*address, uint32(3_000_000+index), verifier)
		if err != nil {
			return fmt.Errorf("client %d: %w", index, err)
		}
		clients = append(clients, client)
		if index > *count {
			break
		}
		body := accountBody(client.uin, 50)
		copy(body[8:28], []byte(fmt.Sprintf("QA room %03d", index)))
		body[28], body[45] = 2, 2
		binary.BigEndian.PutUint32(body[46:50], 1)
		response, err := client.request(game.CreateRoomCommand, 2, 1, body)
		if err != nil {
			return fmt.Errorf("create room %d: %w", index, err)
		}
		if len(response.Payload) != 4 || binary.BigEndian.Uint16(response.Payload[:2]) != 0 || binary.BigEndian.Uint16(response.Payload[2:4]) != uint16(index) {
			return fmt.Errorf("create room %d returned %x", index, response.Payload)
		}
		if index <= 2 || index == 100 || index == 101 || index == 399 || index == 400 {
			samples = append(samples, map[string]any{"room_id": index, "response_payload_hex": hex.EncodeToString(response.Payload), "inner_header_hex": hex.EncodeToString(response.Plaintext[:14])})
		}
		if index <= 2 || index%25 == 0 {
			fmt.Printf("created=%d room_id=%03d\n", index, index)
		}
	}
	viewer := clients[len(clients)-1]
	var pages [][]uint16
	for first := 1; first <= *count; first += 8 {
		body := accountBody(viewer.uin, 15)
		body[8], body[14] = 2, 2
		binary.BigEndian.PutUint16(body[9:11], uint16(first))
		binary.BigEndian.PutUint16(body[11:13], 8)
		response, err := viewer.request(game.RoomListCommand, 2, 1, body)
		if err != nil {
			return err
		}
		ids, err := roomIDs(response.Payload)
		if err != nil {
			return err
		}
		want := min(8, *count-first+1)
		if len(ids) != want {
			return fmt.Errorf("page %d returned %v", first, ids)
		}
		for index, id := range ids {
			if int(id) != first+index {
				return fmt.Errorf("page %d returned %v", first, ids)
			}
		}
		pages = append(pages, ids)
	}
	var entered []uint16
	for _, room := range []uint16{2, uint16(*count)} {
		body := accountBody(viewer.uin, 27)
		binary.BigEndian.PutUint16(body[8:10], room)
		body[10] = game.DefaultPlayerProfile().GameInfo.RoleID
		response, err := viewer.request(game.EnterRoomCommand, 3, room, body)
		if err != nil {
			return err
		}
		if len(response.Payload) < 4 || binary.BigEndian.Uint16(response.Payload[:2]) != 0 || binary.BigEndian.Uint16(response.Payload[2:4]) != room {
			return fmt.Errorf("enter %d returned %x", room, response.Payload)
		}
		entered = append(entered, room)
		if _, err := viewer.request(game.LeaveRoomCommand, 3, room, accountBody(viewer.uin, 8)); err != nil {
			return err
		}
	}
	report["status"], report["created_rooms"], report["samples"], report["pages"], report["entered_rooms"] = "passed", *count, samples, pages, entered
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*output, append(data, '\n'), 0600); err != nil {
		return err
	}
	fmt.Printf("PASS: created %d rooms, verified %d pages, entered %v\n", *count, len(pages), entered)
	if *holdUI {
		// Keep the first count-1 rooms occupied. The native viewer can create
		// the last room through the original client using its registered UIN.
		clients[*count-1].conn.Close()
		viewer.conn.Close()
		time.Sleep(time.Second)
		if err := os.WriteFile(*output+".ready", []byte("isolated native UI bootstrap; last room released\n"), 0600); err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
