package probe

import (
	"bytes"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestRoomPeerInputObservationCountsPhysicalAndLogicalSeparately(t *testing.T) {
	var observer roomPeerInputObservation
	now := time.Unix(6000, 0)
	sample := roomPeerInputSample{uin: 12, size: 150, relayAttempted: true}
	sample.decoded(game.GameplayBatch{Entries: []game.GameplayBatchEntry{{Package: game.GameplayDataPackage{
		Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema)}, {DataID: 0xdead}, {DataID: uint32(game.PlayerMoveSchema)}},
	}}}}, true)
	observer.record(sample, now)
	sample.outerRepeated = true
	observer.record(sample, now)
	observer.record(roomPeerInputSample{uin: 12, size: 28, class: roomPeerInputOpaque, relayAttempted: true}, now)
	observer.record(roomPeerInputSample{uin: 12, size: 28, budgetRejected: true}, now)
	observer.record(roomPeerInputSample{uin: 13, size: 100, class: roomPeerInputDecoded}, now)
	if _, ok := observer.take(now.Add(59 * time.Second)); ok {
		t.Fatal("reported more frequently than once per minute")
	}
	report, ok := observer.take(now.Add(time.Minute))
	c := report.Totals
	if !ok || c.Packets != 5 || c.Bytes != 456 || c.DecodedPackets != 3 || c.OpaquePackets != 1 || c.UninspectedPackets != 1 ||
		c.DecodedMessages != 6 || c.MoveTags != 4 || c.OtherTags != 2 || c.OuterRepeats != 1 ||
		c.RelayAttempts != 3 || c.BudgetRejected != 1 || c.ValidationRejected != 1 {
		t.Fatalf("wrong physical/logical accounting: %+v", report)
	}
	if c.DecodedBytes+c.OpaqueBytes+c.UninspectedBytes != c.Bytes || c.SizeBuckets != [6]uint64{2, 1, 2, 0, 0, 0} {
		t.Fatalf("classification lost bytes or counted fanout: %+v", c)
	}
	if len(report.TopAccounts) != 2 || report.TopAccounts[0].UIN != 12 || report.TopAccounts[0].Packets != 4 {
		t.Fatal("account totals/rank do not match uploads")
	}
	if _, ok := observer.take(now.Add(2 * time.Minute)); ok {
		t.Fatal("idle period repeated the previous totals")
	}
}

func TestRoomPeerInputObservationTableBoundAndRanking(t *testing.T) {
	var observer roomPeerInputObservation
	now := time.Unix(6000, 0)
	for i := roomPeerInputObservationAccounts; i >= 1; i-- {
		observer.record(roomPeerInputSample{uin: uint32(i), size: 10, class: roomPeerInputOpaque, relayAttempted: true}, now)
	}
	observer.record(roomPeerInputSample{uin: roomPeerInputObservationAccounts + 1, size: 20}, now)
	observer.record(roomPeerInputSample{uin: 5, size: 30}, now)
	if len(observer.accounts) != roomPeerInputObservationAccounts {
		t.Fatal("observation table exceeded fixed memory bound")
	}
	report, ok := observer.take(now.Add(time.Minute))
	if !ok || report.UnattributedPackets != 1 || report.Totals.Packets != roomPeerInputObservationAccounts+2 || len(report.TopAccounts) != 20 {
		t.Fatalf("overflow was hidden or totals/log size unbounded: %+v", report)
	}
	if report.TopAccounts[0].UIN != 5 || report.TopAccounts[1].UIN != 1 || report.TopAccounts[2].UIN != 2 {
		t.Fatal("top 20 is not descending, with stable UIN ties")
	}
	observer.record(roomPeerInputSample{uin: roomPeerInputObservationAccounts + 1, size: 20}, now.Add(time.Minute))
	report, ok = observer.take(now.Add(2 * time.Minute))
	if !ok || report.TrackedAccounts != 1 || report.UnattributedPackets != 0 || report.Totals.Packets != 1 {
		t.Fatal("new observation window did not reclaim the bounded table")
	}
}

func TestRoomPeerInputObservationConcurrentFlushAndRollback(t *testing.T) {
	var observer roomPeerInputObservation
	now := time.Unix(6000, 0)
	observer.record(roomPeerInputSample{uin: 1, size: 10}, now)
	if _, ok := observer.take(now.Add(-time.Hour)); ok {
		t.Fatal("clock rollback published a negative window")
	}
	var wg sync.WaitGroup
	for i := 1; i <= 10; i++ {
		uin := uint32(i)
		wg.Go(func() {
			for range 1000 {
				observer.record(roomPeerInputSample{uin: uin, size: 10, relayAttempted: true}, now)
			}
		})
	}
	wg.Wait()
	reports := make(chan roomPeerInputObservationReport, 8)
	for range 8 {
		wg.Go(func() {
			if r, ok := observer.take(now.Add(time.Minute)); ok {
				reports <- r
			}
		})
	}
	wg.Wait()
	close(reports)
	var count int
	for r := range reports {
		count++
		if r.Totals.Packets != 10001 || r.TrackedAccounts != 10 {
			t.Fatal("concurrent listeners lost inputs")
		}
	}
	if count != 1 {
		t.Fatalf("concurrent health timers emitted %d copies", count)
	}
}

func TestRoomPeerInputObservationAuthenticatedIngress(t *testing.T) {
	for _, mode := range []string{"disabled", "observe", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			s, actor, peer := newRoomPeerUDPTestServer(t)
			s.config.EnableRoomPeerInputObservation = mode != "disabled"
			s.config.RoomPeerInputPacketsPerMinute = 4
			s.config.RoomPeerInputLimitObserveOnly = mode != "enforce"
			s.roomPeerInputBudget.initialized = true
			s.roomPeerInputBudget.minute = time.Now().Unix()/60 + 1
			state, _ := s.worldState().Room(7)
			if _, err := state.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			actor.CurrentGameID, peer.CurrentGameID = 77, 77
			serverSocket, actorSocket, peerSocket, spoofSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
			defer serverSocket.Close()
			defer actorSocket.Close()
			defer peerSocket.Close()
			defer spoofSocket.Close()
			for _, setup := range []struct {
				session *connectionSession
				socket  *net.UDPConn
			}{{actor, actorSocket}, {peer, peerSocket}} {
				presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{UIN: setup.session.UIN, PlayerID: setup.session.routingPlayerID(), Type: game.LegacyUDPPresenceType}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
				wire, err := presence.Encode()
				if err != nil {
					t.Fatal(err)
				}
				s.handleLegacyUDPControl(serverSocket, "udp", "observe-register", serverSocket.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
				expectLegacyUDPPresenceObserved(t, setup.socket, serverSocket, presence)
			}
			moveBody, err := (game.PlayerMove{PlayerID: actor.routingPlayerID(), Entries: []game.PlayerMoveEntry{{PlayerID: actor.routingPlayerID(), Move: game.PlayerMoveSequence{Sequence: 1, CurrentPosX: 100, CurrentPosY: 100, Speed: 4}}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			batch := game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{GameID: 77, PlayerID: actor.routingPlayerID(), MessageIndexes: []uint32{1, 2}, Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema), Data: moveBody}, {DataID: 0xdead}}}}}}
			payload, err := game.EncodeQQTPPPGameplayBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			makeWire := func(data []byte, seq uint32) []byte {
				wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Type: game.LegacyUDPMulticastType, PacketNumber: seq}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: peer.UIN, PlayerID: peer.routingPlayerID()}}, Data: data}}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				return wire
			}
			decodedWire := makeWire(payload, 7)
			opaqueWire := makeWire([]byte{1, 2, 3, 4}, 8)
			send := func(wire []byte, source *net.UDPConn) {
				s.handleLegacyUDPControl(serverSocket, "udp", "observe-upload", serverSocket.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
			}
			for range 8 {
				send(decodedWire, spoofSocket)
			}
			var wantBytes uint64
			for i, wire := range [][]byte{decodedWire, decodedWire, opaqueWire, opaqueWire, opaqueWire} {
				send(wire, actorSocket)
				wantBytes += uint64(len(wire))
				if i == 4 && mode == "enforce" {
					continue
				}
				peerSocket.SetReadDeadline(time.Now().Add(time.Second))
				got := make([]byte, 1024)
				n, _, err := peerSocket.ReadFromUDP(got)
				if err != nil || !bytes.Equal(got[:n], wire) {
					t.Fatalf("diagnostics changed delivery/repetition %d: %v", i, err)
				}
			}
			peerSocket.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			if _, _, err := peerSocket.ReadFromUDP(make([]byte, 1024)); err == nil {
				t.Fatal("extra observation packet or rejected input forwarded")
			}
			var logs bytes.Buffer
			s.logWriter = &logs
			s.flushRoomPeerInputObservation(time.Now().Add(2 * time.Minute))
			if mode == "disabled" {
				if !s.roomPeerInputObservation.start.IsZero() || s.roomPeerInputObservation.accounts != nil || logs.Len() != 0 {
					t.Fatal("disabled observation allocated/counted/logged")
				}
				return
			}
			var event logEvent
			if logs.Len() == 0 {
				t.Fatal("authenticated ingress observation missing")
			}
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			r := event.RoomPeerInput
			if event.Event != "room_peer_input_observation" || r == nil || r.Totals.Packets != 5 || r.Totals.Bytes != wantBytes || r.TrackedAccounts != 1 || r.Totals.DecodedPackets != 2 || r.Totals.DecodedMessages != 4 || r.Totals.MoveTags != 2 {
				t.Fatalf("authenticated ingress composition not reported: %s", logs.String())
			}
			c := r.Totals
			if mode == "enforce" {
				if c.OpaquePackets != 2 || c.UninspectedPackets != 1 || c.BudgetRejected != 1 || c.OuterRepeats != 2 || c.RelayAttempts != 4 {
					t.Fatalf("enforced outcomes counted incorrectly: %+v", c)
				}
			} else if c.OpaquePackets != 3 || c.UninspectedPackets != 0 || c.BudgetRejected != 0 || c.OuterRepeats != 3 || c.RelayAttempts != 5 {
				t.Fatalf("observe mode did not preserve/classify repeats: %+v", c)
			}
		})
	}
}

func TestRoomPeerInputObservationHealthFlush(t *testing.T) {
	s := &Server{config: Config{EnableRoomPeerInputObservation: true}}
	var logs bytes.Buffer
	s.logWriter = &logs
	s.roomPeerInputObservation.record(roomPeerInputSample{uin: 1, size: 32, class: roomPeerInputOpaque}, time.Now().Add(-2*time.Minute))
	last := time.Now().Add(-11 * time.Second)
	s.reportUDPHealth("observation-test", &last)
	s.reportUDPHealth("observation-test", &last)
	if bytes.Count(logs.Bytes(), []byte(`"event":"room_peer_input_observation"`)) != 1 {
		t.Fatal("health loop omitted/duplicated observation")
	}
}

func BenchmarkRoomPeerInputObservation1000Accounts(b *testing.B) {
	var observer roomPeerInputObservation
	now := time.Now()
	for uin := uint32(1); uin <= 1000; uin++ {
		observer.record(roomPeerInputSample{uin: uin, size: 100}, now)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		observer.record(roomPeerInputSample{uin: uint32(i%1000 + 1), size: 100, class: roomPeerInputDecoded, messages: 2, moveTags: 1, relayAttempted: true}, now)
	}
}
