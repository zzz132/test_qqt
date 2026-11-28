package probe

import (
	"encoding/binary"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// The only gates are test I/O and the in-memory auth mutex. No projection,
// current game, battle, sequence, profile or member state is seeded manually.
type busyStartLogGate struct {
	once    sync.Once
	arrived chan struct{}
	release chan struct{}
}

func (gate *busyStartLogGate) Write(data []byte) (int, error) {
	var event logEvent
	if json.Unmarshal(data, &event) == nil && event.Event == "competitive_match_participants" {
		gate.once.Do(func() {
			close(gate.arrived)
			<-gate.release
		})
	}
	return len(data), nil
}

type busyStartReadyWriteGate struct {
	net.Conn
	once    sync.Once
	arrived chan struct{}
	release chan struct{}
}

func (gate *busyStartReadyWriteGate) Write(data []byte) (int, error) {
	n, err := gate.Conn.Write(data)
	if err == nil && n == len(data) {
		if packet, parseErr := game.InspectLocalPacket(data); parseErr == nil && packet.Command == game.ReadyCommand {
			gate.once.Do(func() {
				close(gate.arrived)
				<-gate.release
			})
		}
	}
	return n, err
}

func busyStartAwait(t *testing.T, name string, arrived <-chan struct{}) {
	t.Helper()
	select {
	case <-arrived:
	case <-time.After(2 * time.Second):
		t.Fatalf("FIXTURE_INCOMPLETE: %s gate did not arrive", name)
	}
}

func busyStartTCPResult(t *testing.T, name string, completed <-chan bool) {
	t.Helper()
	select {
	case keep := <-completed:
		if !keep {
			t.Fatalf("FIXTURE_ERROR: %s request closed its retained synthetic session", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("FIXTURE_INCOMPLETE: %s handler did not complete", name)
	}
}

func TestQQT2BusyPeerStartMailboxSettlesAndCannotRevive(t *testing.T) {
	for _, busy := range []bool{false, true} {
		name := "idle_control"
		if busy {
			name = "actual_ready_defer_holds_peer_while_start_projects"
		}
		t.Run(name, func(t *testing.T) {
			forward, _, written := newRoundDispatchUDPFixture(t)
			server, owner, peer := forward.server, forward.actor, forward.peer
			// In-memory authentication leases enable the real handler's deferred
			// rememberAuthenticatedSession. No account/player database is opened.
			server.authenticationState = newAuthenticationState()
			room, err := server.sessionRoom(owner)
			if err != nil {
				t.Fatal("FIXTURE_ERROR: room:", err)
			}
			settings := room.Snapshot().Settings
			settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1210), 6
			if _, err = room.UpdateMatchSettings(owner.routingPlayerID(), settings); err != nil {
				t.Fatal("FIXTURE_ERROR: settings:", err)
			}
			config := ListenerConfig{Name: "busy-start-mailbox", Response: ResponseConfig{
				QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true,
			}}
			logGate := &busyStartLogGate{arrived: make(chan struct{}), release: make(chan struct{})}
			server.logMu.Lock()
			server.logWriter = logGate
			server.logMu.Unlock()
			writeGate := &busyStartReadyWriteGate{Conn: peer.connection, arrived: make(chan struct{}), release: make(chan struct{})}
			previous := peer.connection
			delete(server.liveSessions, previous)
			peer.connection = writeGate
			server.liveSessions[peer.connection] = peer
			var logOnce, writeOnce sync.Once
			releaseLog := func() { logOnce.Do(func() { close(logGate.release) }) }
			releaseWrite := func() { writeOnce.Do(func() { close(writeGate.release) }) }
			var handlers sync.WaitGroup
			defer handlers.Wait()
			defer releaseLog()
			defer releaseWrite()
			readyBody := binary.BigEndian.AppendUint32(nil, peer.UIN)
			readyBody = binary.BigEndian.AppendUint32(readyBody, 1)
			ready := testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, peer.UIN, readyBody)
			readyDone := make(chan bool, 1)
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				readyDone <- server.handleTCPMessage(peer.connection, config, peer, peer.connectionID, "local", peer.remoteAddress, ready)
			}()
			busyStartAwait(t, "ready-success-actual-write", writeGate.arrived)
			if !busy {
				releaseLog()
				releaseWrite()
				busyStartTCPResult(t, "ready", readyDone)
			}
			startBody := binary.BigEndian.AppendUint32(nil, owner.UIN)
			startBody = binary.BigEndian.AppendUint32(startBody, 1)
			start := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 7, owner.UIN, startBody)
			startDone := make(chan bool, 1)
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				startDone <- server.handleTCPMessage(owner.connection, config, owner, owner.connectionID, "local", owner.remoteAddress, start)
			}()
			if busy {
				busyStartAwait(t, "start-after-participant-profile", logGate.arrived)
				server.authMu.Lock()
				authHeld := true
				defer func() {
					if authHeld {
						server.authMu.Unlock()
					}
				}()
				releaseWrite()
				deadline := time.Now().Add(2 * time.Second)
				for peer.mu.TryLock() {
					peer.mu.Unlock()
					if time.Now().After(deadline) {
						t.Fatal("FIXTURE_INCOMPLETE: actual Ready deferred lease did not hold peer mutex")
					}
					time.Sleep(time.Millisecond)
				}
				releaseLog()
				deadline = time.Now().Add(2 * time.Second)
				for room.Snapshot().ActiveGameID == 0 {
					if time.Now().After(deadline) {
						t.Fatal("FIXTURE_INCOMPLETE: start did not publish a live game")
					}
					time.Sleep(time.Millisecond)
				}
				gameID := room.Snapshot().ActiveGameID
				for _, connection := range written {
					roundDispatchWaitTCP(t, connection, gameID, 1, 0)
				}
				peer.projectionMu.Lock()
				pending := append([]sessionProjection(nil), peer.projections...)
				peer.projectionMu.Unlock()
				if len(pending) != 1 || pending[0].kind != sessionProjectionStartMatch || pending[0].gameID != gameID {
					t.Fatalf("FIXTURE_INCOMPLETE: real start did not enqueue its one projection: %+v", pending)
				}
				server.authMu.Unlock()
				authHeld = false
				busyStartTCPResult(t, "ready", readyDone)
				t.Logf("REAL_BUSY_INTERLEAVING game=%d ready_written=true profile_loaded_before_busy=true queued_start=%d", gameID, len(pending))
			}
			busyStartTCPResult(t, "start", startDone)
			gameID := room.Snapshot().ActiveGameID
			if gameID == 0 || room.Snapshot().Phase != roomstate.PhaseInMatch {
				t.Fatal("FIXTURE_ERROR: actual start failed")
			}
			if !busy {
				// A real player can produce the following hero actions only after
				// receiving GAME_BEGIN. Match publication alone does not prove the
				// asynchronous TCP writer has delivered that boundary yet.
				for _, connection := range written {
					roundDispatchWaitTCP(t, connection, gameID, 1, 0)
				}
			}
			peer.mu.Lock()
			beforeLosses := peer.Profile.GameInfo.LossNum
			projectedBeforeSettlement := peer.CurrentGameID
			peer.mu.Unlock()
			if busy && projectedBeforeSettlement != 0 {
				t.Fatalf("FIXTURE_INCOMPLETE: another dispatcher consumed pending start: %d", projectedBeforeSettlement)
			}
			sequence := uint32(0)
			for piece := 0; piece < 4; piece++ {
				for _, pickup := range []bool{true, false} {
					sequence++
					packet := encodeAdventurePickupFastTest(t, owner.UIN, peer.routingPlayerID(),
						qqt4HeroPackage(t, owner.routingPlayerID(), gameID, sequence, qqt4HeroAction(1, piece, pickup), pickup))
					roundDispatchTCP(t, server, owner, config, packet)
				}
			}
			if room.Snapshot().Phase != roomstate.PhasePreparing {
				t.Fatalf("BUSINESS_FAIL: room did not finish: %+v", room.Snapshot())
			}
			peer.projectionMu.Lock()
			pendingAfter := len(peer.projections)
			peer.projectionMu.Unlock()
			peer.mu.Lock()
			lossesAfter := peer.Profile.GameInfo.LossNum
			peer.mu.Unlock()
			if pendingAfter != 0 {
				t.Errorf("BUSINESS_FAIL: concluded real battle left %d pending peer start projections", pendingAfter)
			}
			if lossesAfter != beforeLosses+1 {
				t.Errorf("BUSINESS_FAIL: concluded participant missed settlement: losses=%d before=%d", lossesAfter, beforeLosses)
			}
			cancel := testLocalRoutedPacketWithPayload(t, game.CancelReadyCommand, 3, 0xffff, 7, peer.UIN, readyBody)
			roundDispatchTCP(t, server, peer, config, cancel)
			peer.mu.Lock()
			current, stage, mapID := peer.CurrentGameID, peer.CurrentStageGameID, peer.CurrentMapID
			peer.mu.Unlock()
			if current != 0 || stage != 0 || mapID != 0 {
				t.Errorf("BUSINESS_FAIL: next real TCP request revived concluded peer projection: game=%d stage=%d map=%d old=%d", current, stage, mapID, gameID)
			}
			if !t.Failed() {
				for _, connection := range written {
					roundDispatchWaitTCP(t, connection, gameID, 1, 1)
				}
			}
			t.Logf("BUSY_START_OBSERVED busy=%t game=%d pending_after_settlement=%d peer_loss_delta=%d peer_game_after_next_TCP=%d", busy, gameID, pendingAfter, lossesAfter-beforeLosses, current)
		})
	}
}
