package probe

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// QQ堂1 owns this ordinary transport load fixture. It runs the unchanged
// resolver/relay in a separate process. It deliberately does not call the
// gameplay consumer, NPC simulation, settlement or any persistent account path.
// The Go client process validates every native byte and injected retry; neither
// its decompression CPU nor synthetic login/room setup is server replay CPU.
type qqt1CodecLoadConfig struct {
	Participants int    `json:"participants"`
	Steps        int    `json:"steps"`
	DurationMS   int    `json:"duration_ms"`
	Mode         string `json:"mode"`
	TracePath    string `json:"trace_path"`
	OutputDir    string `json:"output_dir"`
	CPUProfile   bool   `json:"cpu_profile"`
}

type qqt1CodecLoadReady struct {
	Address  string
	TraceSHA string
	Keys     [][]byte
	Contexts []game.RelayCompressionControl
}

func TestQQT1RelayCodecLoadWorker(t *testing.T) {
	path := os.Getenv("QQT1_CODEC_LOAD_WORKER")
	if path == "" {
		t.Skip("isolated opt-in codec capacity worker")
	}
	var cfg qqt1CodecLoadConfig
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &cfg) != nil || cfg.Participants < 8 || cfg.Participants > 1200 || cfg.Participants%8 != 0 ||
		cfg.Steps < 8 || cfg.Steps > 1024 || cfg.DurationMS < 1000 || cfg.DurationMS > 22000 ||
		(cfg.Mode != "raw" && cfg.Mode != "compressed") {
		t.Fatal("invalid isolated codec load config", err)
	}
	traceConfig := qqt1TraceConfig{ClientPorts: make([]int, cfg.Participants), Steps: cfg.Steps,
		DurationMS: cfg.DurationMS, TracePath: cfg.TracePath}
	_, frozen, err := qqt1TraceLoad(traceConfig)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(cfg.OutputDir, "server.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession), logWriter: log,
		config: Config{LogLevel: "info", MaxPacketSize: 64 * 1024, DisableRoomPeerCompression: cfg.Mode == "raw"}}
	listener := listenRoomPeerUDPTest(t)
	defer listener.Close()
	if err := listener.SetReadBuffer(8 << 20); err != nil {
		t.Fatal(err)
	}
	ready := qqt1CodecLoadReady{Address: listener.LocalAddr().String(), TraceSHA: fmt.Sprintf("%x", sha256.Sum256(frozen))}
	for index := 0; index < cfg.Participants; index++ {
		connection, client := net.Pipe()
		t.Cleanup(func() { connection.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(index%8 + 1)
		uin := uint32(2_000_000 + index)
		owner := &connectionSession{UIN: uin, Profile: profile, connection: connection, remoteAddress: "127.0.0.1:41000"}
		roomID := uint16(index/8 + 21)
		if index%8 == 0 {
			err = server.createSessionRoom(owner, roomID, byte(roomstate.GameTypeAdventure))
		} else {
			err = server.worldState().EnterLobby(uin, profile)
			if err == nil {
				_, err = server.worldState().JoinRoom(uin, profile, roomID, profile.GameInfo.RoleID, 1)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		owner.setRoomID(roomID)
		owner.setUIN(uin)
		owner.worldUIN = uin
		owner.CurrentGameID, owner.CurrentStageGameID = 77, 77
		server.liveSessions[connection] = owner
		// Public deterministic TEST identities, never login credentials from a DB.
		key := sha256.Sum256([]byte(fmt.Sprintf("qqt1 synthetic key %d", uin)))
		id := sha256.Sum256([]byte(fmt.Sprintf("qqt1 synthetic identity %d", uin)))
		var identity, nonce [16]byte
		copy(identity[:], id[:16])
		binary.BigEndian.PutUint32(nonce[:4], uin)
		nonce[15] = 1
		replay, err := game.NewSecureNextMapSession(key[:], identity)
		if err != nil {
			t.Fatal(err)
		}
		owner.adventureSecurity.Store(&adventureLoginSecurity{replay: replay, identity: identity})
		ready.Keys = append(ready.Keys, append([]byte(nil), key[:]...))
		ready.Contexts = append(ready.Contexts, game.RelayCompressionControl{Kind: game.RelayCompressionHello,
			Identity: identity, UIN: uin, PlayerID: profile.PlayerID, GameID: 77, Counter: 1, Nonce: nonce})
	}
	for room := 0; room < cfg.Participants/8; room++ {
		state, exists := server.worldState().Room(uint16(room + 21))
		if !exists {
			t.Fatal("missing synthetic room")
		}
		if _, err := state.StartMatch(77); err != nil {
			t.Fatal(err)
		}
	}
	b, err = json.Marshal(ready)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("QQT1_CODEC_READY %s\n", b)
	waitFence := func(name string) {
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(cfg.OutputDir, name)); err == nil {
				return
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("missing measurement fence %s", name)
	}
	var inputPackets, inputBytes, controlPackets, controlBytes uint64
	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 2048)
		announced := false
		for {
			n, remote, err := listener.ReadFromUDP(buffer)
			if err != nil {
				if strings.Contains(err.Error(), "closed network connection") {
					done <- nil
				} else {
					done <- err
				}
				return
			}
			data := buffer[:n]
			packet, decodeErr := game.DecodeLegacyUDPControlPacket(data)
			if decodeErr == nil && packet.Header.Type == game.LegacyUDPMulticastType {
				roomID, sender, targets, _, err := server.resolveLegacyUDPMulticastTargets(packet, remote)
				if err != nil || sender == nil || len(targets) != 7 {
					done <- fmt.Errorf("ordinary resolver: targets=%d err=%v", len(targets), err)
					return
				}
				inputPackets++
				inputBytes += uint64(n)
				if targets := server.relayLegacyUDPMulticastPayload(listener, "qqt1-codec-load", ready.Address, packet.Header.UIN, roomID, data, targets, "current"); len(targets) != 7 {
					done <- fmt.Errorf("ordinary relay delivered %d targets", len(targets))
					return
				}
				server.flushRoomPeerBandwidth(time.Now())
			} else {
				controlPackets++
				controlBytes += uint64(n)
				server.handleLegacyUDPControl(listener, "qqt1-codec-load", "control", ready.Address, remote, data)
				if cfg.Mode == "compressed" && !announced && server.roomPeerCompression.count.Load() == int32(cfg.Participants) {
					announced = true
					fmt.Println("QQT1_CODEC_CAPABILITIES_READY")
				}
			}
		}
	}()
	waitFence("measure")
	var initialMemory runtime.MemStats
	runtime.ReadMemStats(&initialMemory)
	if cfg.CPUProfile {
		f, err := os.OpenFile(filepath.Join(cfg.OutputDir, "server-cpu.pprof"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			t.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}
	cpuStart, start := pacedRelayCPU(t), time.Now()
	fmt.Println("QQT1_CODEC_REPLAY_READY")
	waitFence("finish")
	listener.Close()
	workerErr := <-done
	seconds, cpu := time.Since(start).Seconds(), pacedRelayCPU(t)-cpuStart
	if cfg.CPUProfile {
		pprof.StopCPUProfile()
	}
	server.roomPeerBandwidth.mu.Lock()
	tail := server.roomPeerBandwidth.totals
	server.roomPeerBandwidth.mu.Unlock()
	server.transportTraffic.mu.Lock()
	lane := server.transportTraffic.totals[trafficAdventureUDP]
	bins, complete := server.transportTraffic.outputSecondBins()
	server.transportTraffic.mu.Unlock()
	server.roomPeerUDPMu.Lock()
	var diagnosticPackets, diagnosticBytes uint64
	for _, stat := range server.roomPeerRelayStats {
		diagnosticPackets += stat.Packets
		diagnosticBytes += stat.Bytes
	}
	server.roomPeerUDPMu.Unlock()
	var finalMemory runtime.MemStats
	runtime.ReadMemStats(&finalMemory)
	stillInMatch := 0
	for room := 0; room < cfg.Participants/8; room++ {
		state, _ := server.worldState().Room(uint16(room + 21))
		if s := state.Snapshot(); s.Phase == roomstate.PhaseInMatch && s.ActiveGameID == 77 {
			stillInMatch++
		}
	}
	if err := log.Sync(); err != nil {
		t.Fatal(err)
	}
	result := map[string]any{"input_packets": inputPackets, "input_bytes": inputBytes,
		"control_input_packets": controlPackets, "control_input_bytes": controlBytes,
		"server_replay_cpu_seconds": cpu, "server_replay_wall_seconds": seconds,
		"room_peer_counter_tail": tail, "adventure_lane_tail": lane,
		"output_utc_second_bins": bins, "output_utc_second_bins_complete": complete,
		"legacy_diagnostic_unreported_tail_packets": diagnosticPackets, "legacy_diagnostic_unreported_tail_bytes": diagnosticBytes,
		"initial_heap_alloc_bytes": initialMemory.HeapAlloc, "final_heap_alloc_bytes": finalMemory.HeapAlloc,
		"world_rooms_still_in_match": stillInMatch, "direct_enabled": false, "probe_enabled": false,
		"queue_exercised": false, "gameplay_consumer_exercised": false, "database_used": false, "cpu_profile_enabled": cfg.CPUProfile}
	if workerErr != nil {
		result["worker_error"] = workerErr.Error()
	}
	if err := qqt1TraceWriteJSON(filepath.Join(cfg.OutputDir, "server-result.json"), result); err != nil {
		t.Fatal(err)
	}
	if workerErr != nil {
		t.Fatal(workerErr)
	}
}

type qqt1CodecReceiveResult struct {
	Packets, Bytes, Compressed uint64
	NativeBytes                uint64
	RestoredNativeBytes        uint64
	StreamDigests              [8][32]byte
	FirstErrors                []string
	LatenciesNS                []int64
}

func qqt1CodecReceive(socket *net.UDPConn, receiver, participants, steps int, duration time.Duration,
	trace qqt1Trace, context game.RelayCompressionControl, key []byte, endpoint *net.UDPAddr,
	clock time.Time, sentAt []atomic.Int64) qqt1CodecReceiveResult {
	var r qqt1CodecReceiveResult
	bad := func(err error) {
		if len(r.FirstErrors) < 10 {
			r.FirstErrors = append(r.FirstErrors, err.Error())
		}
	}
	var cursors [8]int
	digests := [8]hash.Hash{}
	for i := range digests {
		digests[i] = sha256.New()
	}
	socket.SetReadDeadline(time.Now().Add(duration + 20*time.Second))
	buffer := make([]byte, 2048)
	for r.Packets < uint64(steps*7) {
		n, from, err := socket.ReadFromUDP(buffer)
		receivedAt := time.Since(clock).Nanoseconds()
		if err != nil {
			bad(err)
			break
		}
		r.Packets++
		r.Bytes += uint64(n)
		if !from.IP.Equal(endpoint.IP) || from.Port != endpoint.Port {
			bad(fmt.Errorf("unexpected UDP sender"))
			continue
		}
		raw := buffer[:n]
		if game.IsRelayCompressedData(raw) {
			r.Compressed++
			encoded, originalSize, err := game.OpenRelayCompressedData(context, key, raw)
			if err != nil {
				bad(err)
				continue
			}
			raw, err = game.DecodeRelayCodec(encoded, originalSize)
			if err != nil {
				bad(err)
				continue
			}
		}
		packet, err := game.DecodeLegacyUDPControlPacket(raw)
		if err != nil || packet.Multicast == nil {
			bad(fmt.Errorf("restored native header: %v", err))
			continue
		}
		source := int(packet.Header.UIN) - 2_000_000
		if source < 0 || source >= participants || source == receiver || source/8 != receiver/8 || packet.Header.PlayerID != uint16(source%8+1) {
			bad(fmt.Errorf("invalid room/sender/recipient"))
			continue
		}
		if len(packet.Multicast.Targets) != 1 || packet.Multicast.Targets[0].PlayerID != uint16(receiver%8+1) ||
			packet.Multicast.Targets[0].UIN != uint32(2_000_000+receiver) {
			bad(fmt.Errorf("restored native recipient identity differs"))
			continue
		}
		r.RestoredNativeBytes += uint64(len(raw))
		cursor := cursors[source%8]
		if cursor >= steps {
			bad(fmt.Errorf("unexpected additional native copy"))
			continue
		}
		original := trace.Entries[cursor*participants+source].Data
		expected := game.CompactLegacyUDPMulticastForTarget(make([]byte, len(original)), original, uint16(receiver%8+1))
		if !bytes.Equal(raw, expected) {
			bad(fmt.Errorf("next strict native copy differs receiver=%d source=%d step=%d; prior loss/reorder is possible, not standalone corruption proof", receiver, source, cursor))
			continue
		}
		cursors[source%8]++
		r.NativeBytes += uint64(len(raw))
		digests[source%8].Write(raw)
		stamp := sentAt[cursor*participants+source].Load()
		if stamp <= 0 || receivedAt < stamp {
			bad(fmt.Errorf("missing/nonmonotonic send timestamp"))
		} else {
			r.LatenciesNS = append(r.LatenciesNS, receivedAt-stamp)
		}
	}
	for source := receiver / 8 * 8; source < receiver/8*8+8; source++ {
		if source != receiver && cursors[source%8] != steps {
			bad(fmt.Errorf("missing native copies source=%d got=%d expected=%d", source, cursors[source%8], steps))
		}
	}
	for source, digest := range digests {
		copy(r.StreamDigests[source][:], digest.Sum(nil))
	}
	return r
}

func qqt1CodecCapacityCase(t *testing.T, cfg qqt1CodecLoadConfig) map[string]any {
	t.Helper()
	if err := os.Mkdir(cfg.OutputDir, 0700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(cfg.OutputDir, "worker-config.json")
	if err := qqt1TraceWriteJSON(configPath, cfg); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestQQT1RelayCodecLoadWorker$", "-test.v", "-test.timeout=120s")
	cmd.Env = append(os.Environ(), "QQT1_CODEC_LOAD_WORKER="+configPath)
	stdout, _ := cmd.StdoutPipe()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var transcript bytes.Buffer
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill() // Only this synthetic fixture child.
			cmd.Wait()
		}
		os.WriteFile(filepath.Join(cfg.OutputDir, "child.log"), append(transcript.Bytes(), stderr.Bytes()...), 0600)
	}()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), 2<<20)
	next := func(prefix string) string {
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintln(&transcript, line)
			if strings.HasPrefix(line, prefix) {
				return strings.TrimPrefix(line, prefix)
			}
		}
		t.Fatalf("worker missing %s: %s %s", prefix, transcript.String(), stderr.String())
		return ""
	}
	var ready qqt1CodecLoadReady
	if err := json.Unmarshal([]byte(next("QQT1_CODEC_READY ")), &ready); err != nil {
		t.Fatal(err)
	}
	endpoint, err := net.ResolveUDPAddr("udp4", ready.Address)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(cfg.TracePath)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != ready.TraceSHA {
		t.Fatal("frozen trace changed", err)
	}
	var trace qqt1Trace
	if err := json.Unmarshal(b, &trace); err != nil {
		t.Fatal(err)
	}
	sockets := make([]*net.UDPConn, cfg.Participants)
	var controlInputPackets, controlInputBytes, controlOutputPackets, controlOutputBytes uint64
	for i := range sockets {
		socket := listenRoomPeerUDPTest(t)
		defer socket.Close()
		sockets[i] = socket
		if err := socket.SetReadBuffer(1 << 20); err != nil {
			t.Fatal(err)
		}
		p := ready.Contexts[i]
		presence, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.PlayerID},
			Presence: &game.LegacyUDPEndpoint{Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := socket.WriteToUDP(presence, endpoint); err != nil {
			t.Fatal(err)
		}
		ack := recoveryTestRead(t, socket)
		decoded, err := game.DecodeLegacyUDPControlPacket(ack)
		if err != nil || decoded.Header.Type != 1 {
			t.Fatal("missing actual presence ACK", err)
		}
		controlInputPackets++
		controlInputBytes += uint64(len(presence))
		controlOutputPackets++
		controlOutputBytes += uint64(len(ack))
		if cfg.Mode == "compressed" {
			hello, err := game.SealRelayCompressionControl(p, ready.Keys[i])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := socket.WriteToUDP(hello, endpoint); err != nil {
				t.Fatal(err)
			}
			ack = recoveryTestRead(t, socket)
			opened, err := game.OpenRelayCompressionControl(ack, ready.Keys[i])
			want := p
			want.Kind, want.Nonce = game.RelayCompressionAck, opened.Nonce
			if err != nil || opened != want || opened.Nonce == ([16]byte{}) || opened.Nonce == p.Nonce {
				t.Fatal("invalid authenticated capability ACK", err)
			}
			opened.Kind = game.RelayCompressionConfirm
			confirm, err := game.SealRelayCompressionControl(opened, ready.Keys[i])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := socket.WriteToUDP(confirm, endpoint); err != nil {
				t.Fatal(err)
			}
			controlInputPackets += 2
			controlInputBytes += uint64(len(hello) + len(confirm))
			controlOutputPackets++
			controlOutputBytes += uint64(len(ack))
		}
	}
	if cfg.Mode == "compressed" {
		next("QQT1_CODEC_CAPABILITIES_READY")
	}
	duration := time.Duration(cfg.DurationMS) * time.Millisecond
	clock := time.Now()
	sentAt := make([]atomic.Int64, len(trace.Entries))
	results := make([]qqt1CodecReceiveResult, cfg.Participants)
	received := make(chan int, cfg.Participants)
	for i, socket := range sockets {
		go func(i int, socket *net.UDPConn) {
			results[i] = qqt1CodecReceive(socket, i, cfg.Participants, cfg.Steps, duration, trace, ready.Contexts[i], ready.Keys[i], endpoint, clock, sentAt)
			received <- i
		}(i, socket)
	}
	// Match the UTC-second phase between modes for comparable calendar bins.
	now := time.Now()
	time.Sleep(time.Until(time.Unix(now.Unix()+1, 125_000_000)))
	if err := os.WriteFile(filepath.Join(cfg.OutputDir, "measure"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	next("QQT1_CODEC_REPLAY_READY")
	start := time.Now()
	maxLate := time.Duration(0)
	var sentPackets, sentBytes uint64
	for step := 0; step < cfg.Steps; step++ {
		target := start.Add(time.Duration(step) * duration / time.Duration(cfg.Steps))
		time.Sleep(time.Until(target))
		if late := time.Since(target); late > maxLate {
			maxLate = late
		}
		for source, socket := range sockets {
			wire := trace.Entries[step*cfg.Participants+source].Data
			sentAt[step*cfg.Participants+source].Store(time.Since(clock).Nanoseconds())
			if n, err := socket.WriteToUDP(wire, endpoint); err != nil || n != len(wire) {
				t.Fatalf("actual source UDP write n=%d expected=%d err=%v", n, len(wire), err)
			}
			sentPackets++
			sentBytes += uint64(len(wire))
		}
	}
	time.Sleep(time.Until(start.Add(duration)))
	sendSeconds := time.Since(start).Seconds()
	for range sockets {
		<-received
	}
	receiveSeconds := time.Since(start).Seconds()
	if err := os.WriteFile(filepath.Join(cfg.OutputDir, "finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for scanner.Scan() {
		fmt.Fprintln(&transcript, scanner.Text())
	}
	exitErr := cmd.Wait()
	var packets, wireBytes, nativeBytes, restoredBytes, compressed uint64
	var errors []string
	var latencies []int64
	streamHash := sha256.New()
	expectedStreamHash := sha256.New()
	allStreamDigestsMatch := true
	for receiver, r := range results {
		packets += r.Packets
		wireBytes += r.Bytes
		nativeBytes += r.NativeBytes
		restoredBytes += r.RestoredNativeBytes
		compressed += r.Compressed
		latencies = append(latencies, r.LatenciesNS...)
		for _, err := range r.FirstErrors {
			if len(errors) < 20 {
				errors = append(errors, fmt.Sprintf("receiver=%d %s", receiver, err))
			}
		}
		for source := receiver / 8 * 8; source < receiver/8*8+8; source++ {
			if source != receiver {
				streamHash.Write(r.StreamDigests[source%8][:])
				expected := sha256.New()
				for step := 0; step < cfg.Steps; step++ {
					original := trace.Entries[step*cfg.Participants+source].Data
					native := game.CompactLegacyUDPMulticastForTarget(make([]byte, len(original)), original, uint16(receiver%8+1))
					expected.Write(native)
				}
				digest := expected.Sum(nil)
				expectedStreamHash.Write(digest)
				allStreamDigestsMatch = allStreamDigestsMatch && bytes.Equal(digest, r.StreamDigests[source%8][:])
			}
		}
	}
	var server map[string]any
	b, err = os.ReadFile(filepath.Join(cfg.OutputDir, "server-result.json"))
	if err != nil || json.Unmarshal(b, &server) != nil {
		t.Fatal("missing actual server result", err)
	}
	expectedNative := uint64(0)
	for _, e := range trace.Entries {
		expectedNative += uint64((len(e.Data) - 36) * 7)
	}
	if exitErr != nil {
		errors = append(errors, exitErr.Error())
	}
	checks := map[string]bool{
		"all_physical_copies_received":                        packets == sentPackets*7,
		"every_native_byte_order_and_injected_retry_verified": len(errors) == 0 && nativeBytes == expectedNative,
		"all_input_packets_reached_server":                    uint64(server["input_packets"].(float64)) == sentPackets && uint64(server["input_bytes"].(float64)) == sentBytes,
		"actual_control_input_counts_match":                   uint64(server["control_input_packets"].(float64)) == controlInputPackets && uint64(server["control_input_bytes"].(float64)) == controlInputBytes,
		"rooms_remain_in_match":                               int(server["world_rooms_still_in_match"].(float64)) == cfg.Participants/8,
		"mode_selected":                                       (cfg.Mode == "compressed" && compressed > 0) || (cfg.Mode == "raw" && compressed == 0),
		"worker_exit_success":                                 exitErr == nil,
		"actual_stream_digests_equal_frozen_expected":         allStreamDigestsMatch,
	}
	passed := true
	for _, ok := range checks {
		passed = passed && ok
	}
	result := map[string]any{"participants": cfg.Participants, "rooms": cfg.Participants / 8, "steps": cfg.Steps, "duration_ms": cfg.DurationMS,
		"mode": cfg.Mode, "trace_sha256": ready.TraceSHA, "source_packets": sentPackets, "source_payload_bytes": sentBytes,
		"received_packets": packets, "received_payload_bytes": wireBytes, "received_compressed_packets": compressed,
		"restored_native_payload_bytes": restoredBytes,
		"verified_native_payload_bytes": nativeBytes, "native_streams_sha256": fmt.Sprintf("%x", streamHash.Sum(nil)),
		"expected_native_streams_sha256": fmt.Sprintf("%x", expectedStreamHash.Sum(nil)),
		"control_input_packets":          controlInputPackets, "control_input_bytes": controlInputBytes,
		"control_output_packets": controlOutputPackets, "control_output_bytes": controlOutputBytes,
		"outbound_payload_including_control_bytes":      wireBytes + controlOutputBytes,
		"bidirectional_payload_including_control_bytes": wireBytes + sentBytes + controlOutputBytes + controlInputBytes,
		"replay_send_seconds":                           sendSeconds, "replay_receive_complete_seconds": receiveSeconds, "max_batch_lateness_ms": float64(maxLate) / float64(time.Millisecond),
		"nominal_packets_per_source_per_second": float64(cfg.Steps) / duration.Seconds(),
		"observed_output_payload_average_mbps":  float64(wireBytes) * 8 / receiveSeconds / 1e6,
		"cpu_profile_enabled":                   cfg.CPUProfile,
		"all_offered_load_sustained":            passed && receiveSeconds <= duration.Seconds()+0.1 && maxLate <= 100*time.Millisecond,
		"server":                                server, "checks": checks, "passed": passed, "first_errors": errors,
		"scope": "loopback ordinary resolver/relay, synthetic in-memory rooms; separate Go native-byte receiver process; no gameplay consumer/queue/NIC/public capacity validation"}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) > 0 {
		// Preserve the actual sorted samples so percentiles can be recomputed
		// without trusting the receipt or repeating a performance measurement.
		sampleName := "copy-latencies.ns64"
		f, err := os.OpenFile(filepath.Join(cfg.OutputDir, sampleName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		sampleHash := sha256.New()
		writer := bufio.NewWriter(io.MultiWriter(f, sampleHash))
		writeErr := binary.Write(writer, binary.LittleEndian, latencies)
		flushErr := writer.Flush()
		closeErr := f.Close()
		if writeErr != nil || flushErr != nil || closeErr != nil {
			t.Fatal("saving actual latency samples", writeErr, flushErr, closeErr)
		}
		percentileMS := func(percent int) float64 {
			index := (len(latencies)*percent+99)/100 - 1
			return float64(latencies[index]) / float64(time.Millisecond)
		}
		result["observed_copy_latency"] = map[string]any{"samples": len(latencies), "complete": passed,
			"p50_ms": percentileMS(50), "p95_ms": percentileMS(95), "p99_ms": percentileMS(99),
			"samples_file": sampleName, "samples_sha256": fmt.Sprintf("%x", sampleHash.Sum(nil)),
			"samples_format": "sorted ascending signed int64 nanoseconds; little endian; no header",
			"scope":          "monotonic sender-before-write to receiver-after-read; includes local receiver scheduling; not queue processing/native scene/public RTT; incomplete samples are not comparable"}
	}
	if err := qqt1TraceWriteJSON(filepath.Join(cfg.OutputDir, "measurement.json"), result); err != nil {
		t.Fatal(err)
	}
	t.Logf("participants=%d mode=%s received=%d bytes=%d compressed=%d server_cpu_seconds=%.6f send_seconds=%.6f receive_seconds=%.6f max_late_ms=%.3f passed=%v",
		cfg.Participants, cfg.Mode, packets, wireBytes, compressed, server["server_replay_cpu_seconds"], sendSeconds, receiveSeconds, result["max_batch_lateness_ms"], passed)
	if !passed {
		t.Errorf("actual codec capacity case failed: %v", errors)
	}
	return result
}

func TestQQT1RelayCodecCapacity(t *testing.T) {
	dir := os.Getenv("QQT1_CODEC_LOAD_DIR")
	if dir == "" {
		t.Skip("opt-in separate-process frozen codec comparison")
	}
	participants := strings.Split(os.Getenv("QQT1_CODEC_LOAD_PARTICIPANTS"), ",")
	steps, e1 := strconv.Atoi(os.Getenv("QQT1_CODEC_LOAD_STEPS"))
	duration, e2 := strconv.Atoi(os.Getenv("QQT1_CODEC_LOAD_DURATION_MS"))
	repeat, e3 := strconv.Atoi(os.Getenv("QQT1_CODEC_LOAD_REPEAT"))
	if e1 != nil || e2 != nil || e3 != nil || repeat < 1 || repeat > 10 || !filepath.IsAbs(dir) {
		t.Fatal("invalid codec suite parameters")
	}
	var results []map[string]any
	label := os.Getenv("QQT1_CODEC_LOAD_LABEL")
	if strings.ContainsAny(label, "/\\:") || len(label) > 64 {
		t.Fatal("invalid codec run label")
	}
	prefix, suffix := "", ""
	if label != "" {
		prefix, suffix = label+"-", "-"+label
	}
	for _, value := range participants {
		count, err := strconv.Atoi(value)
		if err != nil || count < 8 || count > 1200 || count%8 != 0 {
			t.Fatal("invalid bounded participants")
		}
		for r := 1; r <= repeat; r++ {
			modes := []string{"raw", "compressed"}
			if r%2 == 0 {
				modes[0], modes[1] = modes[1], modes[0]
			}
			for _, mode := range modes {
				cfg := qqt1CodecLoadConfig{Participants: count, Steps: steps, DurationMS: duration, Mode: mode,
					TracePath: filepath.Join(dir, fmt.Sprintf("frozen-%d-%d-%d.json", count, steps, duration)),
					OutputDir: filepath.Join(dir, fmt.Sprintf("%s%d-%s-r%d", prefix, count, mode, r))}
				cfg.CPUProfile = os.Getenv("QQT1_CODEC_LOAD_PROFILE") == "1"
				results = append(results, qqt1CodecCapacityCase(t, cfg))
				if err := qqt1TraceWriteJSON(filepath.Join(dir, "measurements"+suffix+".json"), results); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
