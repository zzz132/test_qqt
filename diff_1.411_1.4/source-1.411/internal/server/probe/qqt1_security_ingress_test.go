package probe

import (
	"bytes"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
)

func TestQQT1AuditRealUDPRecordsWithoutChangingPayloadOrDuplicates(t *testing.T) {
	server, host, peer := newRoomPeerUDPTestServer(t)
	room, _ := server.worldState().Room(7)
	if _, err := room.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{77: battle}
	host.CurrentGameID = 77
	peer.CurrentGameID = 77
	host.connectionID = "audit-host"
	peer.connectionID = "audit-peer"
	host.livePlayerID.Store(1)
	peer.livePlayerID.Store(2)
	var observed []securityaudit.Event
	server.securityObserver = securityaudit.NewObserver([16]byte{1}, func(e securityaudit.Event) bool { observed = append(observed, e); return true })
	listener, first, second := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	defer listener.Close()
	defer first.Close()
	defer second.Close()
	for _, setup := range []struct {
		s      *connectionSession
		socket *net.UDPConn
	}{{host, first}, {peer, second}} {
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.s.UIN, PlayerID: setup.s.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "audit-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
	}
	var last []byte
	for i := range 18 {
		clientTime := uint32(i + 1)
		if i >= 16 {
			clientTime = 16
		}
		body, err := (game.PlayerUseBombEvent{PlayerID: 1, ClientTime: clientTime, BombID: 1, Row: 2, Column: 2, Power: 1}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		message := game.BattleMessageData{DataID: game.PlayerUseBomb, Sequence: clientTime, Time: clientTime, GameTime: clientTime, Data: body}
		payload, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: 1, GameID: 77, Time: 1000, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{message}}}}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 15 {
			last = append([]byte(nil), payload...)
		}
		if i >= 16 {
			payload = append([]byte(nil), last...)
		} // Reuse frozen ciphertext; QQ-TEA encoding is randomized.
		if i >= 16 && !bytes.Equal(last, payload) {
			t.Fatal("duplicate control not identical")
		}
		wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{UIN: host.UIN, PlayerID: 1, Type: game.LegacyUDPMulticastType, PacketNumber: uint32(i + 1)}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: peer.UIN, PlayerID: 2}}, Data: payload}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "audit-data", listener.LocalAddr().String(), first.LocalAddr().(*net.UDPAddr), wire)
		if err = second.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
		n, _, err := second.ReadFromUDP(buffer)
		if err != nil {
			t.Fatal(err)
		}
		got, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
		if err != nil {
			t.Fatal(err)
		}
		if got.Multicast == nil || !bytes.Equal(got.Multicast.Data, payload) {
			t.Fatal("observation changed relay payload")
		}
	}
	if len(observed) != 1 || observed[0].Kind != "bombs" || observed[0].UIN != host.UIN {
		t.Fatalf("actual UDP ingress did not produce one attributable record: %+v", observed)
	}
	// Stale scope/retired transport cannot be projected into the current stage.
	if _, ok := server.securityObservationScope(host, 7, 333, time.Now()); ok {
		t.Fatal("stale stage accepted")
	}
	host.moderationKicked.Store(true)
	if _, ok := server.securityObservationScope(host, 7, 77, time.Now()); ok {
		t.Fatal("retired transport accepted")
	}
}
