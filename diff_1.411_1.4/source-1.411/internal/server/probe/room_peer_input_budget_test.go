package probe

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestRoomPeerInputBudgetCalendarQuota(t *testing.T) {
	var b roomPeerInputMinuteBudget
	now := time.Unix(6000, 0)
	for i := uint64(1); i <= 4; i++ {
		count, ok, full := b.record(101, 3, now.Add(59*time.Second))
		if count != i || ok != (i <= 3) || full {
			t.Fatalf("packet %d: count=%d allowed=%v full=%v", i, count, ok, full)
		}
	}
	if _, ok, _ := b.record(202, 3, now); !ok {
		t.Fatal("another account sharing the address inherited the quota")
	}
	if count, ok, _ := b.record(101, 3, now.Add(time.Minute)); count != 1 || !ok {
		t.Fatal("next complete calendar minute did not restore quota")
	}
	for range 2 {
		b.record(101, 3, now.Add(time.Minute))
	}
	if _, ok, _ := b.record(101, 3, now); ok {
		t.Fatal("clock rollback restored an already spent quota")
	}
}

func TestRoomPeerInputBudgetConcurrentAccount(t *testing.T) {
	var b roomPeerInputMinuteBudget
	var accepted atomic.Int64
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 50 {
				if _, ok, _ := b.record(123, 37, time.Unix(6000, 0)); ok {
					accepted.Add(1)
				}
			}
		})
	}
	wg.Wait()
	if accepted.Load() != 37 || b.counts[123] != 1000 {
		t.Fatalf("concurrent quota: accepted=%d count=%d", accepted.Load(), b.counts[123])
	}
}

func TestRoomPeerInputBudgetBoundedAndDisabled(t *testing.T) {
	var b roomPeerInputMinuteBudget
	now := time.Unix(6000, 0)
	if _, ok, _ := b.record(1, 0, now); !ok || b.counts != nil || b.initialized {
		t.Fatal("disabled limiter allocated or changed delivery")
	}
	if _, ok, _ := b.record(0, 1, now); ok || b.counts != nil {
		t.Fatal("zero identity allocated an entry")
	}
	for i := 1; i <= roomPeerInputBudgetMaxAccounts; i++ {
		if _, ok, full := b.record(uint32(i), 2, now); !ok || full {
			t.Fatalf("table rejected authorized entry %d", i)
		}
	}
	if _, ok, full := b.record(roomPeerInputBudgetMaxAccounts+1, 2, now); ok || !full || len(b.counts) != roomPeerInputBudgetMaxAccounts {
		t.Fatal("account table grew without a bound")
	}
	if _, ok, full := b.record(1, 2, now); !ok || full {
		t.Fatal("full table evicted or rejected an existing account below quota")
	}
	if _, ok, _ := b.record(1, 2, now); ok {
		t.Fatal("full table granted fresh quota to an existing account")
	}
	if _, ok, full := b.record(roomPeerInputBudgetMaxAccounts+1, 2, now.Add(time.Minute)); !ok || full || len(b.counts) != 1 {
		t.Fatal("expired minute retained stale accounts")
	}
	b.counts[1] = ^uint64(0)
	if n, ok, _ := b.record(1, 10, now.Add(time.Minute)); ok || n != ^uint64(0) {
		t.Fatal("counter overflow restored quota")
	}
}

func TestRoomPeerInputLimitConfig(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		limit        uint64
		observe, bad bool
	}{
		{"legacy", "", 0, false, false},
		{"enforce", `"room_peer_input_packets_per_minute":12000,`, 12000, false, false},
		{"observe", `"room_peer_input_packets_per_minute":12000,"room_peer_input_limit_observe_only":true,`, 12000, true, false},
		{"negative", `"room_peer_input_packets_per_minute":-1,`, 0, false, true},
		{"fraction", `"room_peer_input_packets_per_minute":1.5,`, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(`{`+tc.fields+`"listeners":[{"name":"udp","network":"udp","address":"127.0.0.1:0","response":{}}]}`), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadConfig(path)
			if (err != nil) != tc.bad || (!tc.bad && (cfg.RoomPeerInputPacketsPerMinute != tc.limit || cfg.RoomPeerInputLimitObserveOnly != tc.observe)) {
				t.Fatalf("config limit=%d observe=%v err=%v", cfg.RoomPeerInputPacketsPerMinute, cfg.RoomPeerInputLimitObserveOnly, err)
			}
		})
	}
}

func TestRoomPeerInputLimitAuthenticatedIngress(t *testing.T) {
	for _, mode := range []string{"enforce", "observe", "disabled"} {
		t.Run(mode, func(t *testing.T) {
			s, actor, peer := newRoomPeerUDPTestServer(t)
			s.config.RoomPeerInputPacketsPerMinute = 3
			s.config.RoomPeerInputLimitObserveOnly = mode == "observe"
			if mode == "disabled" {
				s.config.RoomPeerInputPacketsPerMinute = 0
			}
			// Prevent a real wall-clock minute tick from making this quota test
			// flaky. Production never moves this clock; rollback is clamped.
			s.roomPeerInputBudget.initialized = true
			s.roomPeerInputBudget.minute = time.Now().Unix()/60 + 1
			var logs bytes.Buffer
			s.logWriter = &logs
			serverSocket, actorSocket, peerSocket, spoofSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
			defer serverSocket.Close()
			defer actorSocket.Close()
			defer peerSocket.Close()
			defer spoofSocket.Close()
			register := func(session *connectionSession, socket *net.UDPConn) {
				p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: session.routingPlayerID(), UIN: session.UIN, Type: game.LegacyUDPPresenceType},
					Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}
				wire, err := p.Encode()
				if err != nil {
					t.Fatal(err)
				}
				s.handleLegacyUDPControl(serverSocket, "udp", "presence", serverSocket.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), wire)
				expectLegacyUDPPresenceObserved(t, socket, serverSocket, p)
			}
			register(actor, actorSocket)
			register(peer, peerSocket)
			p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: actor.routingPlayerID(), UIN: actor.UIN, Type: game.LegacyUDPMulticastType, PacketNumber: 7},
				Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{PlayerID: peer.routingPlayerID(), UIN: peer.UIN}}, Data: []byte{1, 2, 3, 4}}}
			wire, err := p.Encode()
			if err != nil {
				t.Fatal(err)
			}
			send := func(socket *net.UDPConn) {
				s.handleLegacyUDPControl(serverSocket, "udp", "physical-upload", serverSocket.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), wire)
			}
			// Same IP and a claimed valid UIN must not spend somebody's budget
			// before the exact registered UDP port has passed authorization.
			for range 10 {
				send(spoofSocket)
			}
			if len(s.roomPeerInputBudget.counts) != 0 {
				t.Fatal("unauthorized port consumed a current account quota")
			}
			for i := 0; i < 5; i++ {
				send(actorSocket)
				if i < 3 || mode != "enforce" {
					peerSocket.SetReadDeadline(time.Now().Add(time.Second))
					got := make([]byte, 1024)
					n, _, readErr := peerSocket.ReadFromUDP(got)
					if readErr != nil || !bytes.Equal(got[:n], wire) {
						t.Fatalf("packet %d was not delivered byte-exact: %v", i, readErr)
					}
				}
			}
			peerSocket.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			if _, _, err := peerSocket.ReadFromUDP(make([]byte, 1024)); err == nil {
				t.Fatal("extra copy or over-budget datagram reached the peer")
			}
			if mode == "disabled" {
				if len(s.roomPeerInputBudget.counts) != 0 {
					t.Fatal("disabled path counted uploads")
				}
			} else if s.roomPeerInputBudget.counts[actor.UIN] != 5 {
				t.Fatal("repeated outer sequence was not counted as another physical upload")
			}
			if mode == "enforce" {
				for range 1000 {
					send(actorSocket)
				}
				s.flushRoomPeerUDPRejections()
				if n := strings.Count(logs.String(), `"event":"room_peer_udp_input_limit_`); n != 2 {
					t.Fatalf("1002 excess uploads emitted %d rate logs, want first+summary", n)
				}
			}
			// Presence refresh still receives its control response after quota.
			register(actor, actorSocket)
			if mode != "disabled" && s.roomPeerInputBudget.counts[actor.UIN] < 5 {
				t.Fatal("presence refresh reset quota")
			}
			if actor.moderationKicked.Load() || peer.moderationKicked.Load() {
				t.Fatal("rate limiting turned into a moderation action")
			}
		})
	}
}

func TestRoomPeerInputLimitSharedAcrossRooms(t *testing.T) {
	s := &Server{config: Config{RoomPeerInputPacketsPerMinute: 1}, logWriter: io.Discard}
	now := time.Unix(6000, 0)
	if !s.allowRoomPeerInputPacket(123, 7, 100, now) || s.allowRoomPeerInputPacket(123, 8, 100, now) {
		t.Fatal("same account gained new quota by moving rooms")
	}
	if !s.allowRoomPeerInputPacket(456, 7, 100, now) {
		t.Fatal("another account was charged for the first account")
	}
	if !s.allowRoomPeerInputPacket(123, 8, 100, now.Add(time.Minute)) {
		t.Fatal("account did not resume next minute")
	}
}

func TestRoomPeerInputLimitCountsBeforeFanoutAndSurvivesReconnect(t *testing.T) {
	s, actor, peer := newRoomPeerUDPTestServer(t)
	s.config.EnableRoomPeerInputObservation = true
	var diagnostics bytes.Buffer
	s.logWriter = &diagnostics
	s.config.RoomPeerInputPacketsPerMinute = 1
	s.config.DisableRoomPeerRouteCompaction = true
	s.roomPeerInputBudget.initialized = true
	s.roomPeerInputBudget.minute = time.Now().Unix()/60 + 1
	thirdConnection, thirdClient := net.Pipe()
	defer thirdConnection.Close()
	defer thirdClient.Close()
	go io.Copy(io.Discard, thirdClient)
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 3
	third := &connectionSession{UIN: 1_000_003, Profile: profile, connection: thirdConnection, remoteAddress: "127.0.0.1:41003"}
	third.setUIN(third.UIN)
	third.setRoomID(7)
	third.worldUIN = third.UIN
	s.liveSessions[thirdConnection] = third
	if err := s.worldState().EnterLobby(third.UIN, profile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.worldState().JoinRoom(third.UIN, profile, 7, profile.GameInfo.RoleID, 2); err != nil {
		t.Fatal(err)
	}
	serverSocket, actorSocket, peerSocket, thirdSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	defer serverSocket.Close()
	defer actorSocket.Close()
	defer peerSocket.Close()
	defer thirdSocket.Close()
	for session, socket := range map[*connectionSession]*net.UDPConn{actor: actorSocket, peer: peerSocket, third: thirdSocket} {
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: session.routingPlayerID(), UIN: session.UIN, Type: game.LegacyUDPPresenceType},
			Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		s.handleLegacyUDPControl(serverSocket, "udp", "presence", serverSocket.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, socket, serverSocket, presence)
	}
	p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: actor.routingPlayerID(), UIN: actor.UIN, Type: game.LegacyUDPMulticastType, PacketNumber: 7},
		Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{PlayerID: peer.routingPlayerID(), UIN: peer.UIN}, {PlayerID: third.routingPlayerID(), UIN: third.UIN}}, Data: []byte{1, 2, 3, 4}}}
	wire, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, targets, _, err := s.resolveLegacyUDPMulticastTargets(p, actorSocket.LocalAddr().(*net.UDPAddr)); err != nil || len(targets) != 2 {
		t.Fatalf("fixture current membership: targets=%+v err=%v", targets, err)
	}
	send := func() {
		s.handleLegacyUDPControl(serverSocket, "udp", "multi-target", serverSocket.LocalAddr().String(), actorSocket.LocalAddr().(*net.UDPAddr), wire)
	}
	send()
	for _, socket := range []*net.UDPConn{peerSocket, thirdSocket} {
		socket.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 1024)
		n, _, err := socket.ReadFromUDP(buf)
		if err != nil || !bytes.Equal(buf[:n], wire) {
			t.Fatalf("one upload did not fan out to both recipients: %v; counts=%v log=%s", err, s.roomPeerInputBudget.counts, diagnostics.String())
		}
	}
	if s.roomPeerInputBudget.counts[actor.UIN] != 1 {
		t.Fatal("outbound copies multiplied the upload quota")
	}
	// Replace the current transport owner without changing the account. The
	// quota belongs to UIN, not a session pointer, listener or packet number.
	replacement := &connectionSession{UIN: actor.UIN, Profile: actor.Profile, connection: actor.connection, remoteAddress: actor.remoteAddress}
	replacement.setUIN(actor.UIN)
	replacement.setRoomID(7)
	replacement.worldUIN = actor.UIN
	actor.liveUIN.Store(0)
	s.liveSessions[actor.connection] = replacement
	presence := s.roomPeerUDPPresence[actor.UIN]
	presence.Session = replacement
	s.roomPeerUDPPresence[actor.UIN] = presence
	send()
	for _, socket := range []*net.UDPConn{peerSocket, thirdSocket} {
		socket.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		if _, _, err := socket.ReadFromUDP(make([]byte, 1024)); err == nil {
			t.Fatal("a reconnected session evaded the spent per-account quota")
		}
	}
	if s.roomPeerInputBudget.counts[actor.UIN] != 2 {
		t.Fatal("new session did not charge the existing account")
	}
	report, ok := s.roomPeerInputObservation.take(time.Now().Add(2 * time.Minute))
	if !ok || report.Totals.Packets != 2 || report.TrackedAccounts != 1 || report.Totals.RelayAttempts != 1 || report.Totals.BudgetRejected != 1 {
		t.Fatalf("reconnect/fanout changed observation identity or packet counts: %+v", report)
	}
}
