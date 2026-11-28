//go:build windows

package probe

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Opt-in, real-clock transport fixture. This exercises the normal resolver and
// relay with an InMatch room, not the gameplay handler or a world NPC simulation.
type pacedRelayReady struct {
	Address  string
	Keys     [][]byte
	Contexts []game.RelayCompressionControl
}
type pacedRelayResult struct {
	Mode                                               string
	FixtureSHA256                                      string
	CPUSeconds                                         float64
	MeasuredSeconds                                    float64
	SendSeconds                                        float64
	MaxTickLatenessMS                                  float64
	InputPackets, InputBytes                           uint64
	ControlInputPackets, ControlInputBytes             uint64
	ControlOutputPackets, ControlOutputBytes           uint64
	CodecInputPackets, CodecInputBytes                 uint64
	CodecOutputPackets, CodecOutputBytes               uint64
	ReceivedPackets, ReceivedBytes, ReceivedCompressed uint64
	OutputIncludingControl                             uint64
	Counters                                           roomPeerBandwidthReport
}

func pacedRelayWriteJSON(t *testing.T, path string, value any) {
	t.Helper()
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}

func pacedRelayCPU(t *testing.T) float64 {
	t.Helper()
	k := syscall.NewLazyDLL("kernel32.dll")
	process, _, _ := k.NewProc("GetCurrentProcess").Call()
	var created, exited, kernel, user syscall.Filetime
	ok, _, err := k.NewProc("GetProcessTimes").Call(process, uintptr(unsafe.Pointer(&created)), uintptr(unsafe.Pointer(&exited)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if ok == 0 {
		t.Fatal(err)
	}
	ticks := (uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)) + (uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime))
	return float64(ticks) / 1e7
}

func TestRelayCompressionPacedWorker(t *testing.T) {
	dir := os.Getenv("QQT_RELAY_LOAD_WORKER")
	if dir == "" {
		t.Skip("isolated paced load worker")
	}
	f := compressionTestFixture(t, 8)
	mode := os.Getenv("QQT_RELAY_LOAD_MODE")
	f.server.config.DisableRoomPeerCompression = mode == "raw"
	ready := pacedRelayReady{Address: f.listener.LocalAddr().String(), Keys: f.keys}
	for i, p := range f.players {
		f.server.clearRoomPeerUDPIdentity(p.UIN)
		ready.Contexts = append(ready.Contexts, compressionTestContext(f, i, 1))
	}
	state, _ := f.server.worldState().Room(7)
	if state.Snapshot().Phase != roomstate.PhaseInMatch {
		t.Fatal("fixture must be in match")
	}
	b, _ := json.Marshal(ready)
	fmt.Printf("LOAD_READY %s\n", b)
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || input.Text() != "START" {
		t.Fatal("missing START")
	}
	result := pacedRelayResult{Mode: mode}
	cpuStart, measuredStart := pacedRelayCPU(t), time.Now()
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 2048)
		capabilitiesReady := false
		for {
			n, remote, err := f.listener.ReadFromUDP(buf)
			if err != nil {
				if errorsClosedLoad(err) {
					done <- nil
				} else {
					done <- err
				}
				return
			}
			wire := buf[:n]
			packet, decodeErr := game.DecodeLegacyUDPControlPacket(wire)
			if decodeErr == nil && packet.Header.Type == 2 {
				roomID, sender, targets, _, err := f.server.resolveLegacyUDPMulticastTargets(packet, remote)
				if err != nil || sender == nil || len(targets) != 7 {
					done <- fmt.Errorf("resolve: targets=%d err=%v", len(targets), err)
					return
				}
				result.InputPackets++
				result.InputBytes += uint64(n)
				delivered := f.server.relayLegacyUDPMulticastPayload(f.listener, "paced", ready.Address, packet.Header.UIN, roomID, wire, targets, "current")
				if len(delivered) != 7 {
					done <- fmt.Errorf("delivered %d", len(delivered))
					return
				}
			} else {
				result.ControlInputPackets++
				result.ControlInputBytes += uint64(n)
				f.server.handleLegacyUDPControl(f.listener, "paced", "paced", ready.Address, remote, wire)
				if mode == "compressed" && !capabilitiesReady && f.server.roomPeerCompression.count.Load() == 8 {
					// Harness-only readiness fence, not an extra wire ACK. It
					// prevents cross-socket delivery order from racing the final
					// Confirm with the first measured multicast.
					capabilitiesReady = true
					fmt.Println("LOAD_CAPABILITIES_READY")
				}
			}
		}
	}()
	fmt.Println("LOAD_STARTED")
	if !input.Scan() || input.Text() != "STOP" {
		t.Fatal("missing STOP")
	}
	f.listener.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	result.CPUSeconds = pacedRelayCPU(t) - cpuStart
	result.MeasuredSeconds = time.Since(measuredStart).Seconds()
	result.Counters = f.server.roomPeerBandwidth.totals
	r := &f.server.roomPeerCompression
	result.CodecInputPackets, result.CodecInputBytes = r.controlInput, r.controlInputBytes
	result.CodecOutputPackets, result.CodecOutputBytes = r.controlOutput, r.controlOutputBytes
	if state.Snapshot().Phase != roomstate.PhaseInMatch {
		t.Fatal("fixture changed match phase")
	}
	pacedRelayWriteJSON(t, filepath.Join(dir, "child.json"), result)
}

func errorsClosedLoad(err error) bool {
	return strings.Contains(err.Error(), "closed network connection")
}

// Freeze after encoding once so QQ-TEA random formatting is identical in both
// modes and every round. Payload timestamps follow the real 50 ms send cadence.
func pacedRelayPacket(t *testing.T, f peerProbeFixture, sequence uint32, npcs int) []byte {
	t.Helper()
	actor := f.players[0]
	moves := make([]game.PlayerMoveEntry, npcs)
	for i := range moves {
		moves[i] = game.PlayerMoveEntry{PlayerID: uint16(20001 + i), Move: game.PlayerMoveSequence{Sequence: uint16(sequence), TimeStamp: sequence * 50, CurrentPosX: 100, CurrentPosY: 100, EndPosX: 120, EndPosY: 100, Speed: 5}}
	}
	body, err := (game.PlayerMove{PlayerID: actor.routingPlayerID(), Entries: moves}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	pkg := game.GameplayDataPackage{PlayerID: actor.routingPlayerID(), GameID: 77, Time: sequence * 50, MessageIndexes: []uint32{sequence}, Messages: []game.BattleMessageData{{Time: sequence * 50, DataID: uint32(game.PlayerMoveSchema), Sequence: sequence, GameTime: sequence * 50, Data: body}}}
	cipher, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, AckFirstIndex: 1, AckLastIndex: 3, AckMask: 5, Entries: []game.GameplayBatchEntry{{Index: uint16(sequence), Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: sequence + 100}, Multicast: &game.LegacyUDPMulticastPayload{Data: cipher}}
	for _, p := range f.players[1:] {
		packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: p.routingPlayerID(), UIN: p.UIN})
	}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestRelayCompressionPacedEightPlayerLoad(t *testing.T) {
	dir := os.Getenv("QQT_RELAY_LOAD_DIR")
	if dir == "" {
		t.Skip("set QQT_RELAY_LOAD_DIR for six real 5-second runs")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	fixturePath := filepath.Join(dir, "frozen-datagrams.json")
	var frozen [][][]byte
	if b, err := os.ReadFile(fixturePath); err == nil {
		if err = json.Unmarshal(b, &frozen); err != nil {
			t.Fatal(err)
		}
	} else if os.IsNotExist(err) {
		f := compressionTestFixture(t, 8)
		for tick := 0; tick < 100; tick++ {
			var batch [][]byte
			for source := 0; source < 8; source++ {
				rotated := f
				rotated.players = append([]*connectionSession{}, f.players[source:]...)
				rotated.players = append(rotated.players, f.players[:source]...)
				batch = append(batch, pacedRelayPacket(t, rotated, uint32(tick+1), []int{1, 4, 16}[(tick+source)%3]))
			}
			frozen = append(frozen, batch)
		}
		pacedRelayWriteJSON(t, fixturePath, frozen)
	} else {
		t.Fatal(err)
	}
	if len(frozen) != 100 {
		t.Fatal("fixture ticks")
	}
	artifact, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(artifact))
	var results []pacedRelayResult
	for round := 1; round <= 3; round++ {
		modes := []string{"raw", "compressed"}
		if round == 2 {
			modes = []string{"compressed", "raw"}
		}
		for _, mode := range modes {
			runDir := filepath.Join(dir, fmt.Sprintf("round-%d-%s", round, mode))
			if err := os.MkdirAll(runDir, 0700); err != nil {
				t.Fatal(err)
			}
			result := pacedRelayRun(t, runDir, mode, frozen)
			result.FixtureSHA256 = hash
			pacedRelayWriteJSON(t, filepath.Join(runDir, "result.json"), result)
			results = append(results, result)
			t.Logf("round=%d mode=%s cpu_seconds=%.6f wall=%.6f data_bytes=%d control_out=%d total_out=%d packets=%d compressed=%d fixture_sha256=%s", round, mode, result.CPUSeconds, result.SendSeconds, result.ReceivedBytes, result.ControlOutputBytes, result.OutputIncludingControl, result.ReceivedPackets, result.ReceivedCompressed, hash)
		}
	}
	pacedRelayWriteJSON(t, filepath.Join(dir, "results.json"), results)
}

func pacedRelayRun(t *testing.T, dir, mode string, frozen [][][]byte) pacedRelayResult {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run", "^TestRelayCompressionPacedWorker$", "-test.v")
	cmd.Env = append(os.Environ(), "QQT_RELAY_LOAD_WORKER="+dir, "QQT_RELAY_LOAD_MODE="+mode)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
		}
	})
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var transcript bytes.Buffer
	next := func(prefix string) string {
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintln(&transcript, line)
			if strings.HasPrefix(line, prefix) {
				return strings.TrimPrefix(line, prefix)
			}
		}
		t.Fatalf("child missing %s: %s %s", prefix, transcript.String(), stderr.String())
		return ""
	}
	var ready pacedRelayReady
	if err := json.Unmarshal([]byte(next("LOAD_READY ")), &ready); err != nil {
		t.Fatal(err)
	}
	remote, err := net.ResolveUDPAddr("udp4", ready.Address)
	if err != nil {
		t.Fatal(err)
	}
	sockets := make([]*net.UDPConn, 8)
	for i := range sockets {
		sockets[i] = listenRoomPeerUDPTest(t)
		defer sockets[i].Close()
		sockets[i].SetReadBuffer(1 << 20)
	}
	fmt.Fprintln(stdin, "START")
	next("LOAD_STARTED")
	var controlIn, controlOut, controlInN, controlOutN uint64
	for i, socket := range sockets {
		p := ready.Contexts[i]
		presence, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = socket.WriteToUDP(presence, remote); err != nil {
			t.Fatal(err)
		}
		ack := recoveryTestRead(t, socket)
		decoded, err := game.DecodeLegacyUDPControlPacket(ack)
		if err != nil || decoded.Header.Type != 1 {
			t.Fatalf("presence ACK type=%d %v", decoded.Header.Type, err)
		}
		controlIn += uint64(len(presence))
		controlOut += uint64(len(ack))
		controlInN++
		controlOutN++
		if mode == "compressed" {
			hello, err := game.SealRelayCompressionControl(p, ready.Keys[i])
			if err != nil {
				t.Fatal(err)
			}
			if _, err = socket.WriteToUDP(hello, remote); err != nil {
				t.Fatal(err)
			}
			ack = recoveryTestRead(t, socket)
			opened, err := game.OpenRelayCompressionControl(ack, ready.Keys[i])
			if err != nil || opened.Kind != game.RelayCompressionAck || opened.Counter != p.Counter || opened.Identity != p.Identity || opened.UIN != p.UIN || opened.PlayerID != p.PlayerID || opened.GameID != p.GameID || opened.Nonce == ([16]byte{}) {
				t.Fatalf("codec ACK %v", err)
			}
			controlIn += uint64(len(hello))
			controlOut += uint64(len(ack))
			controlInN++
			controlOutN++
			// ACK carries the server challenge. Confirm echoes that challenge;
			// data continues to use the original client context in p.Nonce.
			opened.Kind = game.RelayCompressionConfirm
			confirm, err := game.SealRelayCompressionControl(opened, ready.Keys[i])
			if err != nil {
				t.Fatal(err)
			}
			if _, err = socket.WriteToUDP(confirm, remote); err != nil {
				t.Fatal(err)
			}
			controlIn += uint64(len(confirm))
			controlInN++
		}
	}
	if mode == "compressed" {
		next("LOAD_CAPABILITIES_READY")
	}
	type received struct {
		packets, bytes, compressed uint64
		err                        error
	}
	receivedCh := make(chan received, 8)
	for i, socket := range sockets {
		go func(index int, socket *net.UDPConn) {
			r := received{}
			defer func() { receivedCh <- r }()
			expected := make(map[string]int, 700)
			for _, batch := range frozen {
				for source, raw := range batch {
					if source != index {
						p := game.CompactLegacyUDPMulticastForTarget(make([]byte, len(raw)), raw, ready.Contexts[index].PlayerID)
						expected[string(p)]++
					}
				}
			}
			socket.SetReadDeadline(time.Now().Add(9 * time.Second))
			buf := make([]byte, 2048)
			for r.packets < 700 {
				n, _, err := socket.ReadFromUDP(buf)
				if err != nil {
					r.err = err
					return
				}
				wire := buf[:n]
				raw := wire
				if game.IsRelayCompressedData(wire) {
					r.compressed++
					encoded, size, err := game.OpenRelayCompressedData(ready.Contexts[index], ready.Keys[index], wire)
					if err != nil {
						r.err = err
						return
					}
					raw, err = game.DecodeRelayCodec(encoded, size)
					if err != nil {
						r.err = err
						return
					}
				}
				if expected[string(raw)] == 0 {
					r.err = fmt.Errorf("unexpected/duplicate native bytes receiver=%d", index)
					return
				}
				expected[string(raw)]--
				r.packets++
				r.bytes += uint64(n)
			}
			for _, count := range expected {
				if count != 0 {
					r.err = fmt.Errorf("missing native bytes receiver=%d", index)
					return
				}
			}
		}(i, socket)
	}
	start := time.Now()
	maxLate := time.Duration(0)
	var inputBytes uint64
	for tick, batch := range frozen {
		time.Sleep(time.Until(start.Add(time.Duration(tick) * 50 * time.Millisecond)))
		if late := time.Since(start.Add(time.Duration(tick) * 50 * time.Millisecond)); late > maxLate {
			maxLate = late
		}
		if len(batch) != 8 {
			t.Fatal("fixture source count")
		}
		for source, raw := range batch {
			if _, err := sockets[source].WriteToUDP(raw, remote); err != nil {
				t.Fatal(err)
			}
			inputBytes += uint64(len(raw))
		}
	}
	time.Sleep(time.Until(start.Add(5 * time.Second)))
	sendSeconds := time.Since(start).Seconds()
	var totals received
	for range sockets {
		r := <-receivedCh
		if r.err != nil {
			t.Fatal(r.err)
		}
		totals.packets += r.packets
		totals.bytes += r.bytes
		totals.compressed += r.compressed
	}
	fmt.Fprintln(stdin, "STOP")
	stdin.Close()
	for scanner.Scan() {
		fmt.Fprintln(&transcript, scanner.Text())
	}
	err = cmd.Wait()
	// Synthetic login keys are confined to the local artifact, never real users.
	os.WriteFile(filepath.Join(dir, "child.log"), append(transcript.Bytes(), stderr.Bytes()...), 0600)
	if err != nil {
		t.Fatalf("worker failed: %v %s", err, stderr.String())
	}
	b, err := os.ReadFile(filepath.Join(dir, "child.json"))
	if err != nil {
		t.Fatal(err)
	}
	var result pacedRelayResult
	if err = json.Unmarshal(b, &result); err != nil {
		t.Fatal(err)
	}
	result.SendSeconds, result.MaxTickLatenessMS = sendSeconds, float64(maxLate)/float64(time.Millisecond)
	result.ControlOutputPackets, result.ControlOutputBytes = controlOutN, controlOut
	result.ReceivedPackets, result.ReceivedBytes, result.ReceivedCompressed = totals.packets, totals.bytes, totals.compressed
	result.OutputIncludingControl = totals.bytes + controlOut
	c := result.Counters
	if result.InputPackets != 800 || result.InputBytes != inputBytes || result.ControlInputPackets != controlInN || result.ControlInputBytes != controlIn || c.SourceDatagrams != 800 || c.Datagrams != 5600 || c.PayloadBytes != totals.bytes || c.InputBytes != inputBytes || c.CompressedDatagrams != totals.compressed || c.WriteErrors != 0 || c.PayloadBytes+c.RouteBytesSaved+c.CompressionBytesSaved != inputBytes*7 {
		t.Fatalf("socket/counter mismatch: %+v", result)
	}
	if mode == "compressed" {
		if result.CodecInputPackets != 16 || result.CodecOutputPackets != 8 || result.CodecInputBytes != 1392 || result.CodecOutputBytes != 696 || totals.compressed == 0 {
			t.Fatalf("codec control mismatch %+v", result)
		}
	} else if result.CodecInputPackets != 0 || result.CodecOutputPackets != 0 || totals.compressed != 0 {
		t.Fatalf("raw baseline mismatch %+v", result)
	}
	return result
}
