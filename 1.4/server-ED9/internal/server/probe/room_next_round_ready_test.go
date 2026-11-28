package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type nextRoundGameOverObserver struct {
	net.Conn
	room   *roomstate.State
	mu     sync.Mutex
	phases []roomstate.Phase
	onEnd  func(roomstate.Phase)
}

func (observer *nextRoundGameOverObserver) Write(packet []byte) (int, error) {
	n, err := observer.Conn.Write(packet)
	if err == nil && n == len(packet) && competitiveGameOverNotification(packet) {
		phase := observer.room.Snapshot().Phase
		observer.mu.Lock()
		observer.phases = append(observer.phases, phase)
		observer.mu.Unlock()
		if observer.onEnd != nil {
			observer.onEnd(phase)
		}
	}
	return n, err
}

func observeNextRoundGameOver(server *Server, session *connectionSession, room *roomstate.State) *nextRoundGameOverObserver {
	observer := &nextRoundGameOverObserver{Conn: session.connection, room: room}
	server.liveMu.Lock()
	delete(server.liveSessions, session.connection)
	session.connection = observer
	server.liveSessions[observer] = session
	server.liveMu.Unlock()
	return observer
}

// Exercise the actual dispatch and ordered delivery. The one transport gate
// runs after the ordinary completion fan-out and a FIFO peer write barrier:
// that client has received GAME_OVER, returns to the room and sends READY.
// No room/session phase, game identity or Ready bit is assigned by the test.
func TestRoomNextRoundReadyAfterVisibleGameOver(t *testing.T) {
	if os.Getenv("QQT_TEST_CLIENT_ROOT") == "" {
		t.Fatal("explicit pinned QQT_TEST_CLIENT_ROOT required")
	}
	forward, _, written := newRoundDispatchUDPFixture(t)
	server, owner, peer := forward.server, forward.actor, forward.peer
	room, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := room.Snapshot().Settings
	settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1210), 6
	if _, err := room.UpdateMatchSettings(owner.routingPlayerID(), settings); err != nil {
		t.Fatal(err)
	}
	ownerWire := observeNextRoundGameOver(server, owner, room)
	peerWire := observeNextRoundGameOver(server, peer, room)
	config := ListenerConfig{Name: "next-round-ready", Response: ResponseConfig{
		QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true, QQTGameEventRelay: true,
	}}
	ready := func(round uint32) {
		body := binary.BigEndian.AppendUint32(nil, peer.UIN)
		body = binary.BigEndian.AppendUint32(body, round)
		roundDispatchTCP(t, server, peer, config, testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, peer.UIN, body))
	}
	ready(1)
	body := binary.BigEndian.AppendUint32(nil, owner.UIN)
	body = binary.BigEndian.AppendUint32(body, 1)
	roundDispatchTCP(t, server, owner, config, testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 7, owner.UIN, body))
	gameID := room.Snapshot().ActiveGameID
	if gameID == 0 {
		t.Fatal("actual Start did not begin a match")
	}
	for piece := 0; piece < 4; piece++ {
		for _, pickup := range []bool{true, false} {
			schema, sequence := uint16(game.NotifyPlayerPutBun), uint32(piece*2+2)
			if pickup {
				schema, sequence = game.NotifyPlayerGetBun, sequence-1
			}
			body, err := qqt4HeroAction(owner.routingPlayerID(), piece, pickup).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := game.MarshalGameEventPayload(owner.UIN, sequence, schema, body)
			if err != nil {
				t.Fatal(err)
			}
			request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.routingPlayerID(), owner.UIN, payload)
			if piece != 3 || pickup {
				roundDispatchTCP(t, server, owner, config, request)
				continue
			}
			// This is the same authoritative dispatch boundary used by
			// handleTCPMessage; only its already-formed delivery callback is
			// gated below to make the cross-connection ordering deterministic.
			outcome, err := callRoomActor(server, uint16(7), "tcp-room-message", func() (tcpDispatchOutcome, error) {
				owner.mu.Lock()
				defer owner.mu.Unlock()
				server.applyPendingSessionProfile(owner)
				owner.applyPendingProjections()
				owner.notePacket(request)
				out := server.dispatchTCPMessage(config, owner, owner.connectionID, "local", owner.remoteAddress, request)
				if out.competitiveRoomSettlement != nil {
					copy := *out.competitiveRoomSettlement
					copy.RoomID = 7
					out.competitiveRoomSettlement = &copy
				}
				return out, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !outcome.completeCompetitiveAfterSend || (!competitiveGameOverNotification(outcome.followUp) && !competitiveGameOverNotification(outcome.startFollowUp)) {
				t.Fatalf("actual terminal dispatch did not produce ordinary GAME_OVER delivery: result=%q follow=%q start=%q complete=%t after=%t followBytes=%d startBytes=%d", outcome.result, outcome.followUpResult, outcome.startFollowUpResult, outcome.completeCompetitiveAfterSend, outcome.afterFollowUp != nil, len(outcome.followUp), len(outcome.startFollowUp))
			}
			after := outcome.afterFollowUp
			afterStart := outcome.afterStartFollowUp
			observedPreparing := false
			gateRuns := 0
			gate := func() {
				gateRuns++
				if !server.writeTCP(peer.connection, peer.connectionID, "local", peer.remoteAddress, nil, "test_game_over_barrier") {
					t.Fatal("peer FIFO barrier failed")
				}
				roundDispatchWaitTCP(t, written[1], gameID, 1, 1)
				observedPreparing = room.Snapshot().Phase == roomstate.PhasePreparing
				t.Logf("GAME_OVER_VISIBLE game=%d phase=%d; client sends its next-round Ready once", gameID, room.Snapshot().Phase)
				ready(2)
			}
			delivery := tcpSequenceDelivery{connection: owner.connection, config: config, session: owner, connectionID: owner.connectionID,
				local: "local", remote: owner.remoteAddress, request: request,
				response: outcome.response, result: outcome.result, followUp: outcome.followUp, followUpResult: outcome.followUpResult,
				competitiveRoomSettlement: outcome.competitiveRoomSettlement, completeCompetitive: outcome.completeCompetitiveAfterSend,
				postResponse:  outcome.postResponse,
				startFollowUp: outcome.startFollowUp, startFollowUpResult: outcome.startFollowUpResult, startFollowUpDelay: outcome.startFollowUpDelay,
				afterFollowUp: func() {
					if after != nil {
						after()
					}
					// Empty data is an in-queue ordering barrier, not a fake
					// game packet: all earlier GAME_OVER bytes have been written.
					if competitiveGameOverNotification(outcome.followUp) {
						gate()
					}
				},
				afterStartFollowUp: func(packet []byte) {
					if afterStart != nil {
						afterStart(packet)
					}
					if competitiveGameOverNotification(packet) {
						gate()
					}
				},
			}
			if !server.deliverTCPSequence(delivery) {
				t.Fatal("terminal delivery unexpectedly closed connection")
			}
			// The fixed delivery consumes the old terminal callbacks rather
			// than letting one broadcast/finish again. The actual writer still
			// records the authority phase at GAME_OVER visibility.
			if gateRuns == 0 {
				gate()
			}
			if !observedPreparing {
				t.Error("GAME_OVER reached client before room transitioned to Preparing")
			}
		}
	}
	state := room.Snapshot()
	if state.Phase != roomstate.PhasePreparing {
		t.Fatalf("match failed to finish: %+v", state)
	}
	for _, member := range state.Members {
		if member.PlayerID == peer.routingPlayerID() && !member.Ready {
			t.Errorf("one actual next-round Ready after visible GAME_OVER was rejected/reset: game=%d revision=%d", gameID, state.Revision)
		}
	}
	if err := room.ValidateStart(owner.routingPlayerID()); err != nil {
		t.Errorf("owner cannot start next round despite peer's actual Ready: %v", err)
	}
	for _, wire := range []*nextRoundGameOverObserver{ownerWire, peerWire} {
		wire.mu.Lock()
		phases := append([]roomstate.Phase(nil), wire.phases...)
		wire.mu.Unlock()
		if len(phases) != 1 || phases[0] != roomstate.PhasePreparing {
			t.Errorf("actual GAME_OVER write authority phases=%v", phases)
		}
	}
}

func TestRoomTwelveRoundsReadyOnGameOverWire(t *testing.T) {
	if os.Getenv("QQT_TEST_CLIENT_ROOT") == "" {
		t.Fatal("explicit pinned QQT_TEST_CLIENT_ROOT required")
	}
	forward, _, written := newRoundDispatchUDPFixture(t)
	server, owner, peer := forward.server, forward.actor, forward.peer
	room, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := room.Snapshot().Settings
	settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1210), 6
	if _, err = room.UpdateMatchSettings(owner.routingPlayerID(), settings); err != nil {
		t.Fatal(err)
	}
	config := ListenerConfig{Name: "twelve-round-ready", Response: ResponseConfig{QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true, QQTGameEventRelay: true}}
	peerWire := observeNextRoundGameOver(server, peer, room)
	type observed struct {
		phase roomstate.Phase
		keep  bool
	}
	readyDone := make(chan observed, 24)
	request := func(session *connectionSession, command uint16, clock uint32) []byte {
		body := binary.BigEndian.AppendUint32(nil, session.UIN)
		body = binary.BigEndian.AppendUint32(body, clock)
		return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 7, session.UIN, body)
	}
	peerReady := request(peer, game.ReadyCommand, 1)
	// A separate synthetic client immediately sends its one Ready after the
	// GAME_OVER bytes have been delivered; it does not wait for the producer's
	// handleTCPMessage to return or sleep until settlement happens to finish.
	peerWire.onEnd = func(phase roomstate.Phase) {
		go func() {
			readyDone <- observed{phase, server.handleTCPMessage(peer.connection, config, peer, peer.connectionID, "local", peer.remoteAddress, peerReady)}
		}()
	}
	roundDispatchTCP(t, server, peer, config, peerReady)
	seen := map[uint32]bool{}
	var oldDelivery *tcpSequenceDelivery
	var oldNotification []byte
	for round := 1; round <= 12; round++ {
		roundDispatchTCP(t, server, owner, config, request(owner, game.StartGameCommand, uint32(round)))
		gameID := room.Snapshot().ActiveGameID
		if gameID == 0 || seen[gameID] {
			t.Fatalf("round %d did not start a fresh game: %+v", round, room.Snapshot())
		}
		seen[gameID] = true
		if oldDelivery != nil {
			before := room.Snapshot()
			if handled, ok := server.deliverCompletedRoomGameOver(*oldDelivery, oldNotification, "old_completion_retry"); !handled || !ok {
				t.Fatal("old completion was not safely consumed")
			}
			after := room.Snapshot()
			if after.Revision != before.Revision || after.ActiveGameID != gameID || after.Phase != roomstate.PhaseInMatch {
				t.Fatal("old completion reset the next round", before, after)
			}
		}
		battle, err := server.competitiveBattle(gameID)
		if err != nil {
			t.Fatal(err)
		}
		for piece := 0; piece < 4; piece++ {
			for _, pickup := range []bool{true, false} {
				schema, sequence := uint16(game.NotifyPlayerPutBun), uint32(piece*2+2)
				if pickup {
					schema, sequence = game.NotifyPlayerGetBun, sequence-1
				}
				body, err := qqt4HeroAction(owner.routingPlayerID(), piece, pickup).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				payload, err := game.MarshalGameEventPayload(owner.UIN, sequence, schema, body)
				if err != nil {
					t.Fatal(err)
				}
				roundDispatchTCP(t, server, owner, config, testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.routingPlayerID(), owner.UIN, payload))
			}
		}
		select {
		case got := <-readyDone:
			if !got.keep || got.phase != roomstate.PhasePreparing {
				t.Fatalf("round %d: GAME_OVER phase=%d next Ready keep=%t", round, got.phase, got.keep)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("round %d no immediate-client Ready completed", round)
		}
		state := room.Snapshot()
		if state.Phase != roomstate.PhasePreparing || state.ActiveGameID != 0 {
			t.Fatalf("round %d retained old game: %+v", round, state)
		}
		if err := room.ValidateStart(owner.routingPlayerID()); err != nil {
			t.Fatalf("round %d Ready lost after actual GAME_OVER: %v", round, err)
		}
		for _, wire := range written {
			roundDispatchWaitTCP(t, wire, gameID, round, round)
		}
		for index, wire := range written {
			session := []*connectionSession{owner, peer}[index]
			if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "test_ready_projection_barrier") {
				t.Fatal("Ready projection barrier failed")
			}
			assertLastReadyWire(t, wire, peer.routingPlayerID(), true)
		}
		resolution, concluded := battle.ConcludedResolution()
		if !concluded {
			t.Fatal("actual battle did not conclude")
		}
		goData := competitiveGameOverData(battle.ElapsedMilliseconds(), resolution)
		oldNotification, err = game.BuildLocalGameOverPushForRecipient(owner.packetTemplate(), 7, 1, goData)
		if err != nil {
			t.Fatal(err)
		}
		oldDelivery = &tcpSequenceDelivery{completionRoomID: 7, completionGameID: gameID, completeCompetitive: true,
			competitiveRoomSettlement: &competitiveRoomSettlementCommit{RoomID: 7, Battle: battle, GameOver: goData}}
		t.Logf("ROUND_READY_CONTINUITY round=%d game=%d phase=preparing one_client_READY=true subsequent_start_valid=true", round, gameID)
	}
}

func assertLastReadyWire(t *testing.T, wire *roundDispatchWrittenConn, playerID uint16, want bool) {
	t.Helper()
	stream, _ := wire.snapshot()
	found := false
	ready := false
	for len(stream) > 0 {
		if len(stream) < 4 {
			t.Fatal("truncated actual wire prefix")
		}
		n := int(binary.BigEndian.Uint32(stream[:4]))
		if n < 4 || n > len(stream) {
			t.Fatal("truncated actual wire frame")
		}
		packet, err := game.InspectLocalPacket(stream[:n])
		if err != nil {
			t.Fatal(err)
		}
		if packet.Command == game.ReadyStateNotifyCommand && len(packet.Payload) == 7 && binary.BigEndian.Uint16(packet.Payload[4:6]) == playerID {
			found = true
			ready = packet.Payload[6] != 0
		}
		stream = stream[n:]
	}
	if !found || ready != want {
		t.Fatalf("actual Ready notification player=%d found=%t ready=%t want=%t", playerID, found, ready, want)
	}
}

func TestAdventureNextReadyAfterActualTerminalKillDelivery(t *testing.T) {
	server, owner, peer, _ := newAdventureKillTransitionFixture(t)
	t.Cleanup(server.roomActors.close)
	room, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	peerWire := observeNextRoundGameOver(server, peer, room)
	ownerWire := observeNextRoundGameOver(server, owner, room)
	config := ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true, QQTRoomList: true}}
	done := make(chan bool, 1)
	peerWire.onEnd = func(phase roomstate.Phase) {
		if phase != roomstate.PhasePreparing {
			t.Errorf("adventure GAME_OVER visible before Preparing: %d", phase)
		}
		go func() {
			body := binary.BigEndian.AppendUint32(nil, peer.UIN)
			body = binary.BigEndian.AppendUint32(body, 2000)
			done <- server.handleTCPMessage(peer.connection, config, peer, peer.connectionID, "local", peer.remoteAddress,
				testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, peer.RoomID, peer.UIN, body))
		}()
	}
	for index, victim := range []*connectionSession{peer, owner} {
		body := adventureTransitionKilledBody(t, 30001, victim.routingPlayerID(), uint32(1000+index))
		payload, err := game.MarshalGameEventPayload(owner.UIN, uint32(index+1), game.NotifyPlayerKilled, body)
		if err != nil {
			t.Fatal(err)
		}
		roundDispatchTCP(t, server, owner, config, testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.RoomID, owner.UIN, payload))
	}
	select {
	case keep := <-done:
		if !keep {
			t.Fatal("next adventure Ready closed connection")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no adventure terminal/Ready")
	}
	if err := room.ValidateStart(owner.routingPlayerID()); err != nil {
		t.Fatal("adventure Ready was reset", err)
	}
	ownerWire.mu.Lock()
	phases := append([]roomstate.Phase(nil), ownerWire.phases...)
	ownerWire.mu.Unlock()
	if len(phases) != 1 || phases[0] != roomstate.PhasePreparing {
		t.Fatal("adventure owner actual terminal phases", phases)
	}
}

func TestCompletedRoomGameOverWaitsForSQLiteCommitAndCanRetry(t *testing.T) {
	server, sessions, battle, path := adventurePenaltyParty(t, 2)
	var logs bytes.Buffer
	server.logWriter = &logs
	// The account-only helper deliberately leaves session.connection unset.
	// Bind its existing synthetic key before replacing the transport, so the
	// observer does not register the same principal twice in liveSessions.
	for connection, session := range server.liveSessions {
		session.connection = connection
	}
	for _, session := range sessions {
		previous := session.connection
		qqt2ObserveHeroRecipient(t, server, session)
		previous.Close()
	}
	t.Cleanup(func() {
		for _, session := range sessions {
			server.stopTCP(session.connection)
		}
		server.roomActors.close()
		server.wg.Wait()
	})
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	final, err := battle.FinalizePendingVictory()
	if err != nil {
		t.Fatal(err)
	}
	data, err := adventureFinalGameOverData(battle, final, 1)
	if err != nil {
		t.Fatal(err)
	}
	packet, err := game.BuildLocalGameOverPushForRecipient(sessions[0].packetTemplate(), sessions[0].RoomID, 1, data)
	if err != nil {
		t.Fatal(err)
	}
	delivery := tcpSequenceDelivery{connection: sessions[0].connection, session: sessions[0], connectionID: "db-completion",
		completionRoomID: sessions[0].RoomID, completionGameID: sessions[0].CurrentGameID, completeAdventure: true,
		adventureRoomSettlement: &adventureRoomSettlementCommit{GameOver: data, Battle: battle}}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_visible_completion BEFORE UPDATE ON local_players WHEN NEW.uin=1000002 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "db-test"); !handled || ok {
		t.Fatalf("failed DB exposed successful GAME_OVER: handled=%t ok=%t", handled, ok)
	}
	for _, session := range sessions {
		wire := session.connection.(*qqt2HeroGatedWrite)
		if len(wire.results()) != 0 {
			t.Fatal("GAME_OVER delivered for rolled-back transaction")
		}
		profile, err := server.playerStore.Load(t.Context(), session.UIN)
		if err != nil {
			t.Fatal(err)
		}
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("partial settlement committed", profile.GameInfo)
		}
	}
	if _, err = db.Exec(`DROP TRIGGER reject_visible_completion`); err != nil {
		t.Fatal(err)
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "db-retry"); !handled || !ok {
		t.Fatalf("DB retry failed: handled=%t ok=%t logs=%s", handled, ok, logs.String())
	}
	for _, session := range sessions {
		if !server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "db-test-barrier") {
			t.Fatal("DB test FIFO barrier")
		}
		if len(session.connection.(*qqt2HeroGatedWrite).results()) != 1 {
			t.Fatal("missing/duplicate committed terminal")
		}
		profile, err := server.playerStore.Load(t.Context(), session.UIN)
		if err != nil {
			t.Fatal(err)
		}
		if profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 85000 {
			t.Fatal("wrong committed short-run balance", profile.GameInfo)
		}
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "db-duplicate"); !handled || !ok {
		t.Fatal("committed duplicate not consumed")
	}
	for _, session := range sessions {
		server.writeTCP(session.connection, session.connectionID, "local", session.remoteAddress, nil, "duplicate-barrier")
		if len(session.connection.(*qqt2HeroGatedWrite).results()) != 1 {
			t.Fatal("duplicate terminal published after committed retry")
		}
	}
}
