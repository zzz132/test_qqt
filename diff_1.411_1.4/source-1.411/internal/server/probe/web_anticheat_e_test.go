package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Synthetic ordinary-transport fixtures; all sockets are loopback only.
// Rejected malformed input does not prove a real native-client crash.
func webAnticheatEKick(actor uint16) game.BattleMessageData {
	body := bytes.Repeat([]byte{0xff}, 13)
	binary.BigEndian.PutUint16(body[9:11], actor)
	// These large scalar values preserve the existing parser's acceptance set;
	// they do not establish that every scalar is valid native gameplay.
	return game.BattleMessageData{DataID: game.PlayerThrowBomb, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}
}

func webAnticheatERoom(t *testing.T) (*Server, *connectionSession, *connectionSession) {
	t.Helper()
	server, host, peer := newRoomPeerUDPTestServer(t)
	state, ok := server.worldState().Room(7)
	if !ok {
		t.Fatal("fixture room missing")
	}
	if _, err := state.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{77: battle}
	host.CurrentGameID, peer.CurrentGameID = 77, 77
	server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, 88, 1602, nil)
	return server, host, peer
}

func webAnticheatEBatch(t *testing.T, messages ...game.BattleMessageData) []byte {
	t.Helper()
	packet := adventurePickupTestPackage(2, 88, messages...)
	wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 88, Entries: []game.GameplayBatchEntry{{Index: 5, Package: packet}}})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func webAnticheatEUDP(t *testing.T, server *Server, host, peer *connectionSession) (func([]byte, uint32), *net.UDPConn) {
	t.Helper()
	listener, source, destination := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	for _, socket := range []*net.UDPConn{listener, source, destination} {
		t.Cleanup(func() { socket.Close() })
	}
	for _, setup := range []struct {
		session *connectionSession
		socket  *net.UDPConn
	}{{peer, source}, {host, destination}} {
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.session.UIN, PlayerID: setup.session.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "web-e-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
	}
	send := func(payload []byte, sequence uint32) {
		t.Helper()
		wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: peer.UIN, PlayerID: peer.routingPlayerID(), PacketNumber: sequence}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: host.UIN, PlayerID: host.routingPlayerID()}}, Data: payload}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "web-e-data", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
	}
	return send, destination
}

func webAnticheatEReceive(t *testing.T, socket *net.UDPConn, want []byte, rejectMarker string) {
	t.Helper()
	wait := time.Second
	if want == nil {
		wait = 30 * time.Millisecond
	}
	if err := socket.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, _, err := socket.ReadFromUDP(buffer)
	if want == nil {
		if err == nil {
			t.Fatalf("%s unexpected UDP datagram (%d bytes)", rejectMarker, n)
		}
		if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
			t.Fatalf("fixture UDP read failed: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("fixture expected a valid UDP delivery: %v", err)
	}
	packet, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
	if err != nil || packet.Multicast == nil || !bytes.Equal(packet.Multicast.Data, want) {
		t.Fatalf("accepted batch bytes/order changed: %v", err)
	}
}

func TestWebAnticheatEKickShapeBoundaries(t *testing.T) {
	adventure, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	valid := webAnticheatEKick(2)
	cases := map[string][]byte{}
	for n := 0; n < 13; n++ {
		cases[fmt.Sprintf("short_%02d", n)] = bytes.Clone(valid.Data[:n])
	}
	cases["trailing_14"] = append(bytes.Clone(valid.Data), 0)
	cases["trailing_32"] = append(bytes.Clone(valid.Data), make([]byte, 19)...)
	zero := bytes.Clone(valid.Data)
	binary.BigEndian.PutUint16(zero[9:11], 0)
	cases["zero_actor"] = zero
	projection, err := (game.PassiveFunctionProjection{Rule: game.PassiveFunctionRuleKickBomb, PlayerID: 0x1234, Effects: game.PassiveEffectLightning | game.PassiveEffectSwordArc | game.PassiveEffectKickImpact, Reset: true}).MarshalNetworkBinary()
	if err != nil || len(projection) != 12 {
		t.Fatalf("server projection fixture: len=%d err=%v", len(projection), err)
	}
	cases["server_projection_12"] = projection
	for name, body := range cases {
		for _, mode := range []string{"adventure", "competitive"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				message := valid
				message.Data = bytes.Clone(body)
				packet := adventurePickupTestPackage(2, 88, message)
				var err error
				if mode == "adventure" {
					err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 2, 88, nil, adventure)
				} else {
					packet.GameID = 8
					err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 2, 8, newRoomFastBossBattle(t), nil)
				}
				if err == nil {
					t.Fatalf("WEB_E_EXPECT_REJECT exact 0x00001159 body %s reached gameplay validation", name)
				}
			})
		}
	}
}

func TestWebAnticheatEKickNormalContracts(t *testing.T) {
	adventure, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                  string
		sender, author, actor uint16
	}{
		{"self", 2, 2, 2}, {"host_self", 1, 1, 1},
		{"host_player_proxy", 1, 2, 2}, {"host_npc_namespace", 1, 30001, 30001},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message := webAnticheatEKick(tc.actor)
			before := bytes.Clone(message.Data)
			packet := adventurePickupTestPackage(tc.author, 88, message)
			if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 88, nil, adventure); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, message.Data) {
				t.Fatal("validation modified accepted input")
			}
		})
	}
	t.Run("registered_boss_proxy", func(t *testing.T) {
		packet := adventurePickupTestPackage(30001, 8, webAnticheatEKick(30001))
		if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 1, 8, newRoomFastBossBattle(t), nil); err != nil {
			t.Fatal(err)
		}
	})
	for _, id := range []uint32{0x00011159, 0x01001159} {
		t.Run(fmt.Sprintf("full_dword_%08x", id), func(t *testing.T) {
			packet := adventurePickupTestPackage(2, 88, game.BattleMessageData{DataID: id, Data: []byte{0xff}})
			if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 2, 88, nil, adventure); err != nil {
				t.Fatalf("unknown full DWORD became a truncated alias: %v", err)
			}
		})
	}
	t.Run("adjacent_schema_shared_check_only", func(t *testing.T) {
		body, err := (game.ProduceItem{RowAndCol: 0x3a, ItemID: 0x01020304}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		// This only proves exact-key selection of the shared shape helper;
		// it does not authorize clients to inject this server-produced message.
		if err := validateNativePeerEventSafety(game.BattleMessageData{DataID: game.NotifyProduceItem, Data: body}, 2, nil, adventure); err != nil {
			t.Fatalf("adjacent 0x115a misclassified as kick: %v", err)
		}
	})
	t.Run("thirteen_byte_prefix_remains_original_contract", func(t *testing.T) {
		message := webAnticheatEKick(2)
		copy(message.Data, []byte{0xfe, 0x51, 0x46})
		if err := validateNativePeerEventSafety(message, 2, nil, adventure); err != nil {
			t.Fatalf("candidate added an unsupported prefix blacklist: %v", err)
		}
	})
}

func TestWebAnticheatEFastBatchBeforeAccounting(t *testing.T) {
	server, host, peer := webAnticheatERoom(t)
	var output bytes.Buffer
	server.logWriter, server.config.LogLevel = &output, "debug"
	good, bad := webAnticheatEKick(2), webAnticheatEKick(2)
	bad.Data = bad.Data[:12]
	packet := adventurePickupTestPackage(2, 88, good, bad)
	if !server.handleRoomFastPacket(peer, "web-e-mixed", encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, packet)) {
		t.Fatal("candidate changed keep-connection contract")
	}
	if bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) || !bytes.Contains(output.Bytes(), []byte("match_input_rejected_summary")) {
		t.Fatalf("WEB_E_EXPECT_REJECT mixed kick batch reached fast accounting: %s", output.String())
	}
	output.Reset()
	packet.Messages[1] = good
	packet.Messages[1].Sequence++
	if !server.handleRoomFastPacket(peer, "web-e-valid", encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, packet)) || !bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) {
		t.Fatal("valid same-content distinct messages lost their original accounting path")
	}
}

func TestWebAnticheatEType2BeforeRelayAndOrder(t *testing.T) {
	for _, malformed := range []string{"short_12", "zero_actor"} {
		t.Run(malformed, func(t *testing.T) {
			server, host, peer := webAnticheatERoom(t)
			send, destination := webAnticheatEUDP(t, server, host, peer)
			first, second := webAnticheatEKick(2), webAnticheatEKick(2)
			second.Sequence++
			valid := webAnticheatEBatch(t, first, second)
			send(valid, 10)
			webAnticheatEReceive(t, destination, valid, "")
			server.roomPeerUDPMu.Lock()
			before := server.roomPeerUDPSequences[peer.UIN].OutputHighWater
			server.roomPeerUDPMu.Unlock()
			bad := webAnticheatEKick(2)
			if malformed == "short_12" {
				bad.Data = bad.Data[:12]
			} else {
				binary.BigEndian.PutUint16(bad.Data[9:11], 0)
			}
			// Three distinct batch entries prevent an implementation from passing
			// by validating only the first entry, or forwarding an earlier prefix.
			mixed, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 88, Entries: []game.GameplayBatchEntry{
				{Index: 5, Package: adventurePickupTestPackage(2, 88, first)},
				{Index: 6, Package: adventurePickupTestPackage(2, 88, bad)},
				{Index: 7, Package: adventurePickupTestPackage(2, 88, second)},
			}})
			if err != nil {
				t.Fatal(err)
			}
			send(mixed, 11)
			webAnticheatEReceive(t, destination, nil, "WEB_E_EXPECT_REJECT")
			server.roomPeerUDPMu.Lock()
			after := server.roomPeerUDPSequences[peer.UIN].OutputHighWater
			server.roomPeerUDPMu.Unlock()
			if after != before {
				t.Fatalf("WEB_E_EXPECT_REJECT rejected batch consumed output sequence %d -> %d", before, after)
			}
			// Reuse the rejected sequence, then repeat the same accepted datagram.
			for range 2 {
				send(valid, 11)
				webAnticheatEReceive(t, destination, valid, "")
			}
			decoded, err := game.DecodeQQTPPPGameplayBatch(valid)
			if err != nil || len(decoded.Entries) != 1 || len(decoded.Entries[0].Package.Messages) != 2 {
				t.Fatalf("valid two-event fixture: %v", err)
			}
			messages := decoded.Entries[0].Package.Messages
			if messages[0].Sequence != first.Sequence || messages[1].Sequence != second.Sequence || !bytes.Equal(messages[0].Data, messages[1].Data) {
				t.Fatal("distinct same-content messages lost identity/order")
			}
			unknown := webAnticheatEBatch(t, game.BattleMessageData{DataID: 0x01001159, Data: []byte{0xff}})
			send(unknown, 12)
			webAnticheatEReceive(t, destination, unknown, "")
			// Existing opaque ACK-style fixture, not proof of a decoded real ACK.
			ack := []byte{1, 2, 3}
			send(ack, 13)
			webAnticheatEReceive(t, destination, ack, "")
		})
	}
}

func TestWebAnticheatETCPMirrorNoDuplicate(t *testing.T) {
	server, host, peer := webAnticheatERoom(t)
	send, destination := webAnticheatEUDP(t, server, host, peer)
	message := webAnticheatEKick(2)
	payload := webAnticheatEBatch(t, message)
	send(payload, 10)
	webAnticheatEReceive(t, destination, payload, "")
	server.roomPeerUDPMu.Lock()
	before := server.roomPeerUDPSequences[peer.UIN].OutputHighWater
	server.roomPeerUDPMu.Unlock()
	var output bytes.Buffer
	server.logWriter, server.config.LogLevel = &output, "debug"
	packet := adventurePickupTestPackage(2, 88, message)
	if !server.handleRoomFastPacket(peer, "web-e-tcp-mirror", encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, packet)) || !bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) {
		t.Fatal("valid authenticated TCP gameplay mirror rejected")
	}
	webAnticheatEReceive(t, destination, nil, "TCP mirror added a duplicate Type-2 delivery")
	server.roomPeerUDPMu.Lock()
	after := server.roomPeerUDPSequences[peer.UIN].OutputHighWater
	server.roomPeerUDPMu.Unlock()
	if after != before {
		t.Fatal("TCP mirror advanced Type-2 sequence")
	}
}

func TestWebAnticheatEBoundedDiagnostics(t *testing.T) {
	server, host, peer := webAnticheatERoom(t)
	server.roomPeerUDPMu.Lock()
	sequenceRowsBefore := len(server.roomPeerUDPSequences)
	server.roomPeerUDPMu.Unlock()
	var output bytes.Buffer
	server.logWriter, server.config.LogLevel = &output, "debug"
	bad := webAnticheatEKick(2)
	bad.Data = bad.Data[:12]
	wire := encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, adventurePickupTestPackage(2, 88, bad))
	for i := 0; i < 1000; i++ {
		if !server.handleRoomFastPacket(peer, fmt.Sprintf("web-e-reject-%d", i), wire) {
			t.Fatal("malformed event closed otherwise authenticated connection")
		}
		if i == 0 {
			if bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) || !bytes.Contains(output.Bytes(), []byte("match_input_rejected_summary")) {
				t.Fatal("WEB_E_EXPECT_REJECT malformed input did not enter bounded gameplay rejection")
			}
			// Freeze suppression independently of machine speed and race overhead.
			// Existing tests separately cover the real ten-second boundary/rollback.
			server.matchInputRejections.mu.Lock()
			server.matchInputRejections.buckets[qqt2FastGameplayInput].last = time.Now().Add(24 * time.Hour)
			server.matchInputRejections.mu.Unlock()
		}
	}
	lines := bytes.Split(bytes.TrimSpace(output.Bytes()), []byte{'\n'})
	if len(lines) != 1 || output.Len() > 4096 {
		t.Fatalf("1000 rejects exceeded one summary/4 KiB retained log budget: lines=%d bytes=%d", len(lines), output.Len())
	}
	var event logEvent
	if err := json.Unmarshal(lines[0], &event); err != nil || event.Event != "match_input_rejected_summary" || event.AggregateScope != "all_senders_in_rejection_bucket" {
		t.Fatalf("rejection summary scope changed: %+v %v", event, err)
	}
	server.matchInputRejections.mu.Lock()
	tail := server.matchInputRejections.buckets[qqt2FastGameplayInput].count
	server.matchInputRejections.mu.Unlock()
	if tail != 999 {
		t.Fatalf("suppressed tail=%d, want999", tail)
	}
	// This is an explicit retained-state budget, not a whole-process heap/RSS
	// measurement or an exact allocation assertion under race instrumentation.
	if size := reflect.TypeOf(&server.matchInputRejections).Elem().Size(); size > 1024 {
		t.Fatalf("fixed rejection state=%d bytes, exceeds1KiB", size)
	}
	server.roomPeerUDPMu.Lock()
	sequences := len(server.roomPeerUDPSequences)
	server.roomPeerUDPMu.Unlock()
	if sequences != sequenceRowsBefore || peer.CurrentGameID != 77 || peer.gameplayGameID() != 88 {
		t.Fatal("rejected fast traffic retained relay sequences or changed match identity")
	}
}
