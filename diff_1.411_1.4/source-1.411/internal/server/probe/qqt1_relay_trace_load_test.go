package probe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Opt-in fixture driven by run-qqt1-relay-trace-load.py. The separate Python
// process owns all client sockets: its send/receive/verification CPU must not
// be reported as server CPU. Rooms and TCP sessions are synthetic/in-memory;
// UDP ingress, bounded queue, sender checks and relay writes are real.
// No database, game installation or external network endpoint is used.
type qqt1TraceConfig struct {
	ClientPorts []int  `json:"client_ports"`
	Steps       int    `json:"steps"`
	DurationMS  int    `json:"duration_ms"`
	FullRoutes  bool   `json:"full_routes"`
	TracePath   string `json:"trace_path"`
	OutputDir   string `json:"output_dir"`
}

type qqt1TraceEntry struct {
	Source   int    `json:"source"`
	Step     int    `json:"step"`
	OffsetUS int64  `json:"offset_us"`
	Kind     string `json:"kind"`
	Data     []byte `json:"data"`
}

type qqt1Trace struct {
	Version      int              `json:"version"`
	Participants int              `json:"participants"`
	Steps        int              `json:"steps"`
	DurationMS   int              `json:"duration_ms"`
	Entries      []qqt1TraceEntry `json:"entries"`
}

func qqt1TraceWriteJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func qqt1TraceLoad(config qqt1TraceConfig) (qqt1Trace, []byte, error) {
	if data, err := os.ReadFile(config.TracePath); err == nil {
		var trace qqt1Trace
		err = json.Unmarshal(data, &trace)
		if err == nil && (trace.Version != 1 || trace.Participants != len(config.ClientPorts) ||
			trace.Steps != config.Steps || trace.DurationMS != config.DurationMS || len(trace.Entries) != trace.Participants*trace.Steps) {
			err = fmt.Errorf("frozen trace parameters differ; choose another trace filename")
		}
		if err == nil {
			for i, entry := range trace.Entries {
				if entry.Source != i%trace.Participants || entry.Step != i/trace.Participants ||
					entry.OffsetUS != int64(i)*int64(trace.DurationMS)*1000/int64(len(trace.Entries)) {
					err = fmt.Errorf("frozen trace index/offset %d differs", i)
					break
				}
				packet, decodeErr := game.DecodeLegacyUDPControlPacket(entry.Data)
				if decodeErr != nil || packet.Multicast == nil || len(packet.Multicast.Targets) != 7 ||
					packet.Header.UIN != uint32(2_000_000+entry.Source) || packet.Header.PlayerID != uint16(entry.Source%8+1) {
					err = fmt.Errorf("frozen trace packet %d is invalid: %v", i, decodeErr)
					break
				}
			}
		}
		return trace, data, err
	} else if !os.IsNotExist(err) {
		return qqt1Trace{}, nil, err
	}
	trace := qqt1Trace{Version: 1, Participants: len(config.ClientPorts), Steps: config.Steps, DurationMS: config.DurationMS}
	templates := make([][8][]byte, trace.Participants)
	for source := range trace.Participants {
		playerID := uint16(source%8 + 1)
		move, err := (game.PlayerMove{PlayerID: playerID, Entries: []game.PlayerMoveEntry{{PlayerID: playerID,
			Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100, CurrentPosX: 120, CurrentPosY: 180,
				EndPosX: 150, EndPosY: 180, WalkAndDirection: 0x10, Speed: 5}}}}).MarshalNetworkBinary()
		if err != nil {
			return trace, nil, err
		}
		for kind := range 8 {
			if kind == 2 { // Native count=0 ACK: deliberately opaque to the gameplay parser.
				body, err := qqtea.Encrypt([]byte{0, 77, 0, 1, 0, 3, 5}, []byte("qqt is the best!"))
				if err != nil {
					return trace, nil, err
				}
				templates[source][kind] = body
				continue
			}
			messages := []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: move}}
			if kind == 1 || kind == 3 || kind == 7 {
				bombs, items := 1, 2
				if kind == 3 {
					bombs, items = 32, 32
				} else if kind == 7 {
					bombs, items = 8, 16
				}
				dispatch := game.DispatchBombData{PlayerID: playerID, Time: 100}
				for i := range bombs {
					dispatch.Bombs = append(dispatch.Bombs, game.DispatchBomb{SceneID: uint32(i + 1), Prop: 1, Row: byte(i % 13), Col: byte(i % 15)})
				}
				for i := range items {
					dispatch.Items = append(dispatch.Items, game.DispatchBombItem{ItemID: uint32(800 + i), Row: byte(i % 13), Col: byte(i % 15)})
				}
				body, err := dispatch.MarshalNetworkBinary()
				if err != nil {
					return trace, nil, err
				}
				messages = append(messages, game.BattleMessageData{Time: 100, DataID: uint32(game.NotifyDispatchBomb), Sequence: 2, GameTime: 100, Data: body})
			} else if kind == 4 {
				messages = append(messages, game.BattleMessageData{Time: 100, DataID: 0x7FFE, Sequence: 2, GameTime: 100, Data: bytes.Repeat([]byte{0x41, 0x7B}, 128)})
			}
			indexes := make([]uint32, len(messages))
			for i := range indexes {
				indexes[i] = uint32(i + 1)
			}
			body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, AckFirstIndex: 1, AckLastIndex: 3, AckMask: 5,
				Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: playerID, GameID: 77,
					Time: 100, MessageIndexes: indexes, Messages: messages}}}})
			if err != nil {
				return trace, nil, err
			}
			templates[source][kind] = body
		}
	}
	kinds := [8]string{"movement", "mixed_bomb_items", "ack_only", "large_bomb_items", "opaque_nonmovement", "movement", "native_retransmission", "medium_bomb_items"}
	last := make([][]byte, trace.Participants)
	for step := range trace.Steps {
		for source := range trace.Participants {
			kind := step % 8
			var data []byte
			if kind == 6 {
				data = append([]byte(nil), last[source]...) // Every native retry remains a separate physical input.
			} else {
				packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType,
					UIN: uint32(2_000_000 + source), PlayerID: uint16(source%8 + 1), PacketNumber: uint32(100 + step)},
					Multicast: &game.LegacyUDPMulticastPayload{Data: templates[source][kind]}}
				for target := source / 8 * 8; target < source/8*8+8; target++ {
					if target != source {
						packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: uint16(target%8 + 1), UIN: uint32(2_000_000 + target)})
					}
				}
				var err error
				data, err = packet.Encode()
				if err != nil {
					return trace, nil, err
				}
			}
			last[source] = data
			trace.Entries = append(trace.Entries, qqt1TraceEntry{Source: source, Step: step,
				OffsetUS: int64(len(trace.Entries)) * int64(trace.DurationMS) * 1000 / int64(trace.Participants*trace.Steps), Kind: kinds[kind], Data: data})
		}
	}
	data, err := json.Marshal(trace)
	if err != nil {
		return trace, nil, err
	}
	// QQ-TEA uses random padding: freeze serialized ciphertext once, then replay
	// these exact bytes in every mode/repetition, rather than re-encoding it.
	file, err := os.OpenFile(config.TracePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return trace, nil, err
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	return trace, data, err
}

func TestQQT1RelayFrozenTraceLoad(t *testing.T) {
	configPath := os.Getenv("QQT1_RELAY_TRACE_CONFIG")
	if configPath == "" {
		t.Skip("opt-in real UDP load fixture; use scripts/run-qqt1-relay-trace-load.py")
	}
	var config qqt1TraceConfig
	data, err := os.ReadFile(configPath)
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatal("cannot read load config", err)
	}
	participants := len(config.ClientPorts)
	if participants < 8 || participants > 1200 || participants%8 != 0 || config.Steps < 8 || config.Steps > 1024 ||
		config.DurationMS < 1000 || config.DurationMS > 600_000 || !filepath.IsAbs(config.OutputDir) || !filepath.IsAbs(config.TracePath) {
		t.Fatal("invalid bounded synthetic load parameters")
	}
	trace, frozen, err := qqt1TraceLoad(config)
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(config.OutputDir, "server.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession), logWriter: log,
		config: Config{LogLevel: "info", MaxPacketSize: 64 * 1024, DisableRoomPeerRouteCompaction: config.FullRoutes}}
	server.done = make(chan struct{})
	listener := listenRoomPeerUDPTest(t)
	if err := listener.SetReadBuffer(4 << 20); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	for source, port := range config.ClientPorts {
		if port < 1 || port > 65535 {
			t.Fatal("invalid loopback client port")
		}
		connection, client := net.Pipe()
		t.Cleanup(func() { connection.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(source%8 + 1)
		session := &connectionSession{UIN: uint32(2_000_000 + source), Profile: profile, connection: connection, remoteAddress: "127.0.0.1:41000"}
		roomID := uint16(source/8 + 21)
		if source%8 == 0 {
			if err := server.createSessionRoom(session, roomID, byte(roomstate.GameTypeAdventure)); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := server.worldState().EnterLobby(session.UIN, profile); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().JoinRoom(session.UIN, profile, roomID, profile.GameInfo.RoleID, 1); err != nil {
				t.Fatal(err)
			}
		}
		session.setRoomID(roomID)
		session.setUIN(session.UIN)
		session.worldUIN = session.UIN
		session.CurrentGameID, session.CurrentStageGameID = 77, 77
		server.liveSessions[connection] = session
		endpoint := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType,
			UIN: session.UIN, PlayerID: profile.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: uint16(port)}}
		encoded, err := presence.Encode()
		if err != nil || !server.handleLegacyUDPControl(listener, "qqt1-load", "setup", listener.LocalAddr().String(), endpoint, encoded) {
			t.Fatal("synthetic presence setup failed", err)
		}
	}
	// A session game ID alone does not put the world room into a match. Use the
	// ordinary in-memory room transition before replay so in-match notifications
	// and relay checks execute in their real room phase. This does not start NPC
	// simulation, settlement, or persistent account work.
	for roomIndex := range participants / 8 {
		roomID := uint16(roomIndex + 21)
		state, exists := server.worldState().Room(roomID)
		if !exists {
			t.Fatalf("synthetic room %d missing", roomID)
		}
		snapshot, err := state.StartMatch(77)
		if err != nil || snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID != 77 {
			t.Fatalf("synthetic room %d did not enter game 77: %v", roomID, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(config.DurationMS)*time.Millisecond+45*time.Second)
	t.Cleanup(cancel)
	queue := newUDPReceiveQueue(udpReceiveQueuePackets, udpReceiveQueueBytes)
	serveDone := make(chan struct{})
	go func() {
		defer close(serveDone)
		server.serveUDPQueued(ctx, listener, ListenerConfig{Name: "qqt1-load"}, queue)
	}()
	t.Cleanup(func() { cancel(); listener.Close(); <-serveDone })
	var initialMemory runtime.MemStats
	runtime.ReadMemStats(&initialMemory)
	ready := map[string]any{"udp_address": listener.LocalAddr().String(), "trace_sha256": fmt.Sprintf("%x", sha256.Sum256(frozen)),
		"source_datagrams": len(trace.Entries), "expected_fanout": 7, "direct_enabled": false, "probe_enabled": false,
		"queue_enabled": true, "route_compaction_enabled": !config.FullRoutes, "world_room_phase": "in_match", "world_active_game_id": 77,
		"world_rooms_in_match": participants / 8, "setup": "synthetic in-match rooms/TCP/presence; real UDP replay after ready; no NPC/gameplay simulation"}
	if err := qqt1TraceWriteJSON(filepath.Join(config.OutputDir, "ready.json"), ready); err != nil {
		t.Fatal(err)
	}
	// Only the fixture coordinator writes finish after its real receivers have
	// drained or timed out. A timeout must remain a failure, never fabricate ACKs.
	for {
		if _, err := os.Stat(filepath.Join(config.OutputDir, "finish")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("load coordinator did not finish")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// Pause the fixture's consumer before reading counters. No input is emitted
	// after finish, and the Python side already verifies every expected copy.
	cancel()
	listener.Close()
	<-serveDone
	server.roomPeerBandwidth.mu.Lock()
	tail := server.roomPeerBandwidth.totals
	tailStart := server.roomPeerBandwidth.start
	server.roomPeerBandwidth.mu.Unlock()
	server.transportTraffic.mu.Lock()
	laneTail := server.transportTraffic.totals[trafficAdventureUDP]
	secondBins, secondBinsComplete := server.transportTraffic.outputSecondBins()
	server.transportTraffic.mu.Unlock()
	server.roomPeerUDPMu.Lock()
	var diagnosticTailPackets, diagnosticTailBytes uint64
	for _, stat := range server.roomPeerRelayStats {
		diagnosticTailPackets += stat.Packets
		diagnosticTailBytes += stat.Bytes
	}
	server.roomPeerUDPMu.Unlock()
	var finalMemory runtime.MemStats
	runtime.ReadMemStats(&finalMemory)
	roomsStillInMatch := 0
	for roomIndex := range participants / 8 {
		state, exists := server.worldState().Room(uint16(roomIndex + 21))
		if exists {
			snapshot := state.Snapshot()
			if snapshot.Phase == roomstate.PhaseInMatch && snapshot.ActiveGameID == 77 {
				roomsStillInMatch++
			}
		}
	}
	if err := log.Sync(); err != nil {
		t.Fatal(err)
	}
	result := map[string]any{"room_peer_counter_tail": tail, "counter_tail_start_utc": tailStart.UTC(),
		"output_utc_second_bins": secondBins, "output_utc_second_bins_complete": secondBinsComplete,
		"adventure_lane_tail": laneTail, "legacy_diagnostic_unreported_tail_packets": diagnosticTailPackets,
		"legacy_diagnostic_unreported_tail_bytes": diagnosticTailBytes, "udp_queue_tail": queue.report,
		"initial_heap_alloc_bytes": initialMemory.HeapAlloc, "final_heap_alloc_bytes": finalMemory.HeapAlloc,
		"initial_goroutines_excluded_from_cpu_setup": participants, "post_drain_goroutines": runtime.NumGoroutine(),
		"world_rooms_still_in_match": roomsStillInMatch, "world_active_game_id": 77,
		"native_gameplay_simulated": false, "direct_enabled": false, "database_used": false}
	if err := qqt1TraceWriteJSON(filepath.Join(config.OutputDir, "server-result.json"), result); err != nil {
		t.Fatal(err)
	}
	// Keep this process alive briefly so the parent can query Windows CPU and
	// memory while its process handle still refers to the live measured fixture.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(config.OutputDir, "cpu-sampled")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("CPU measurement handshake timed out")
}
