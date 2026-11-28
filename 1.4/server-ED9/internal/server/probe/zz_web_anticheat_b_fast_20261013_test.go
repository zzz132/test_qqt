package probe

import (
	"bytes"
	"fmt"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// Run the real wrapper so every request acquires the existing room actor and
// session lock. This is a hang deadline, not a latency benchmark.
func webAntiCheatBFastBurst(t *testing.T, server *Server, sender *connectionSession, wire []byte, count int, freezeSummaryWindow bool) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		for index := 0; index < count; index++ {
			if !server.handleRoomFastPacket(sender, "web-anticheat-b-fast", wire) {
				done <- fmt.Errorf("fast request %d closed its connection", index)
				return
			}
			if index == 0 && freezeSummaryWindow {
				// A variable index plus the length guard keeps this test compiling
				// on the old fixed-slot array. The old dispatcher then fails the
				// observable log budget below, rather than failing to compile.
				slot := 3
				diagnostics := &server.matchInputRejections
				diagnostics.mu.Lock()
				if slot < len(diagnostics.buckets) {
					diagnostics.buckets[slot].last = time.Now().Add(time.Hour)
				}
				diagnostics.mu.Unlock()
			}
		}
		done <- nil
	}()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("serialized fast dispatch did not complete within the hang deadline")
	}
}

func webAntiCheatBFastLogEventCount(data []byte, event string) int {
	count := 0
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if bytes.Contains(line, []byte(event)) {
			count++
		}
	}
	return count
}

func TestWebAnticheatBFastGameplayRejectionLogBounded(t *testing.T) {
	for _, hostSender := range []bool{false, true} {
		name := "secondary"
		if hostSender {
			name = "host"
		}
		t.Run(name, func(t *testing.T) {
			server, host, peer, _ := newAdventureKillTransitionFixture(t)
			sender, target := peer, host
			if hostSender {
				sender, target = host, peer
			}
			message := game.BattleMessageData{DataID: game.NotifyBombExplode, Sequence: 1, Time: 1000, GameTime: 1000, Data: []byte{0, 2}}
			packet := adventurePickupTestPackage(sender.Profile.PlayerID, sender.gameplayGameID(), message)
			wire := encodeAdventurePickupFastTest(t, sender.UIN, target.Profile.PlayerID, packet)
			inspection, err := game.InspectRoomFastPacket(wire)
			if err != nil || inspection.PayloadKind != game.RoomFastPayloadGameplay {
				t.Fatalf("fixture must reach gameplay validation, not envelope rejection: kind=%v err=%v", inspection.PayloadKind, err)
			}
			before := append([]byte(nil), wire...)
			var log bytes.Buffer
			server.config.LogLevel = "warn"
			server.logWriter = &log
			webAntiCheatBFastBurst(t, server, sender, wire, 1000, true)
			if records := bytes.Count(log.Bytes(), []byte{'\n'}); records != 1 {
				t.Fatalf("1000 rejected real fast dispatches wrote %d records, want exactly 1 summary", records)
			}
			if webAntiCheatBFastLogEventCount(log.Bytes(), "match_input_rejected_summary") != 1 ||
				!bytes.Contains(log.Bytes(), []byte("kind_3_rejections_1")) ||
				!bytes.Contains(log.Bytes(), []byte("NOTIFY_BOMB_EXPLODE")) {
				t.Fatalf("bounded record lost its fast slot or existing parser error: %s", log.Bytes())
			}
			if webAntiCheatBFastLogEventCount(log.Bytes(), "room_fast_packet_rejected") != 0 ||
				webAntiCheatBFastLogEventCount(log.Bytes(), "room_fast_gameplay_accounted") != 0 {
				t.Fatalf("malformed gameplay reached accounting or the unbounded fallback: %s", log.Bytes())
			}
			slot := 3
			diagnostics := &server.matchInputRejections
			diagnostics.mu.Lock()
			available := slot < len(diagnostics.buckets)
			var pending uint64
			if available {
				pending = diagnostics.buckets[slot].count
			}
			diagnostics.mu.Unlock()
			if !available || pending != 999 {
				t.Fatalf("suppressed rejects were lost: slot available=%v pending=%d, want 999", available, pending)
			}
			if !bytes.Equal(wire, before) {
				t.Fatal("reject logging changed input bytes")
			}
		})
	}
}

func TestWebAnticheatBFastGameplaySuccessAndRetransmitUnchanged(t *testing.T) {
	server, host, peer, _ := newAdventureKillTransitionFixture(t)
	listener, hostUDP, peerUDP := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	defer listener.Close()
	defer hostUDP.Close()
	defer peerUDP.Close()
	// Install real synthetic peer routes before capturing fast-path logs. A
	// mistaken second Type-2 scene delivery will then be observable below.
	for _, setup := range []struct {
		session *connectionSession
		socket  *net.UDPConn
	}{{host, hostUDP}, {peer, peerUDP}} {
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.session.UIN, PlayerID: setup.session.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "web-anticheat-b-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
	}
	placement := func(owner uint16, schema uint32, sequence uint32, column byte) game.BattleMessageData {
		body, err := (game.PlayerUseBombEvent{PlayerID: owner, ClientTime: 1000, BombID: 1, Row: 3, Column: column, Power: 2}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		return game.BattleMessageData{DataID: schema, Sequence: sequence, Time: 1000, GameTime: 1000, Data: body}
	}
	explosion := func(owner uint16, bombs []game.ExplodedBomb) game.BattleMessageData {
		body, err := (game.BombExplodeEvent{PlayerID: owner, ClientTime: 1100, Bombs: bombs}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		// Require the latest main's existing strict parser to accept every
		// positive fixture; do not reuse the withdrawn shape-only semantics.
		if _, err := game.ParseBombExplodeEvent(game.GameEvent{Schema: game.NotifyBombExplode, Body: body}); err != nil {
			t.Fatal(err)
		}
		return game.BattleMessageData{DataID: game.NotifyBombExplode, Sequence: 1, Time: 1100, GameTime: 1100, Data: body}
	}
	first := game.ExplodedBomb{PlayerID: peer.Profile.PlayerID, ClientTime: 1000, BombID: 1, Row: 3, Column: 4, RowMin: 2, RowMax: 4, ColumnMin: 3, ColumnMax: 5}
	second := first
	second.Column = 5
	hostBomb := first
	hostBomb.PlayerID = host.Profile.PlayerID
	for _, tc := range []struct {
		name     string
		sender   *connectionSession
		author   uint16
		messages []game.BattleMessageData
	}{
		{name: "secondary_same_owner_time_style_multi_bubble", sender: peer, author: peer.Profile.PlayerID, messages: []game.BattleMessageData{placement(peer.Profile.PlayerID, game.PlayerUseBomb, 1, 4), placement(peer.Profile.PlayerID, game.PlayerUseBomb, 2, 5)}},
		{name: "host_self", sender: host, author: host.Profile.PlayerID, messages: []game.BattleMessageData{placement(host.Profile.PlayerID, game.PlayerUseBomb, 1, 4)}},
		{name: "host_player_proxy_notify_alias", sender: host, author: peer.Profile.PlayerID, messages: []game.BattleMessageData{placement(peer.Profile.PlayerID, game.NotifyPlayerUseBomb, 1, 4)}},
		{name: "host_native_npc_proxy", sender: host, author: 30001, messages: []game.BattleMessageData{placement(30001, game.PlayerUseBomb, 1, 4)}},
		{name: "secondary_strict_valid_multi_explosion", sender: peer, author: peer.Profile.PlayerID, messages: []game.BattleMessageData{explosion(peer.Profile.PlayerID, []game.ExplodedBomb{first, second})}},
		{name: "host_strict_valid_chain_explosion", sender: host, author: host.Profile.PlayerID, messages: []game.BattleMessageData{explosion(host.Profile.PlayerID, []game.ExplodedBomb{hostBomb, first})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, targetUDP := host, hostUDP
			if tc.sender == host {
				target, targetUDP = peer, peerUDP
			}
			packet := adventurePickupTestPackage(tc.author, tc.sender.gameplayGameID(), tc.messages...)
			wire := encodeAdventurePickupFastTest(t, tc.sender.UIN, target.Profile.PlayerID, packet)
			before := append([]byte(nil), wire...)
			var log bytes.Buffer
			server.config.LogLevel = "debug"
			server.logWriter = &log
			webAntiCheatBFastBurst(t, server, tc.sender, wire, 3, false)
			if accounted := webAntiCheatBFastLogEventCount(log.Bytes(), "room_fast_gameplay_accounted"); accounted != 3 {
				t.Fatalf("three identical valid fast mirrors produced %d accounting records, want 3: %s", accounted, log.Bytes())
			}
			if webAntiCheatBFastLogEventCount(log.Bytes(), "match_input_rejected_summary") != 0 ||
				webAntiCheatBFastLogEventCount(log.Bytes(), "room_fast_packet_rejected") != 0 {
				t.Fatalf("valid native author/proxy/retransmission was rejected: %s", log.Bytes())
			}
			if !bytes.Equal(wire, before) {
				t.Fatal("valid fast mirror was rewritten")
			}
			if err := targetUDP.SetReadDeadline(time.Now().Add(40 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
			if _, _, err := targetUDP.ReadFromUDP(buffer); err == nil {
				t.Fatal("accounting-only 0x0065 produced a duplicate Type-2 scene delivery")
			} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
				t.Fatal(err)
			}
		})
	}
}
