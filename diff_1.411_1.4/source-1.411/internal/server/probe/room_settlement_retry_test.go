package probe

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func retrySettlementDatabase(t *testing.T, server *Server, sessions []*connectionSession) *sql.DB {
	t.Helper()
	if server.playerStore != nil {
		if err := server.playerStore.Close(); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "retry.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	server.playerStore, server.playerService = store, nil
	for _, session := range sessions {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// The fault-control connection races real reward writes when removing
	// the injected trigger. Give its DDL the same bounded lock wait as the
	// production connection, rather than failing the harness at zero timeout.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	return db
}

func rejectRetrySettlement(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec("CREATE TRIGGER reject_retry_settlement BEFORE UPDATE ON local_players WHEN NEW.uin=1000002 BEGIN SELECT RAISE(ABORT,'transient test failure'); END"); err != nil {
		t.Fatal(err)
	}
}

func releaseRetrySettlement(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec("DROP TRIGGER reject_retry_settlement"); err != nil {
		t.Fatal(err)
	}
}

func waitRetryState(t *testing.T, server *Server, roomID uint16, phase roomstate.Phase) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		state, exists := server.worldState().Room(roomID)
		if exists && state.Snapshot().Phase == phase {
			if phase == roomstate.PhasePreparing {
				// FinishSettlement prepares the room before that same actor
				// enqueues its terminal frames. Actual next READY waits for the
				// actor; a test writer barrier alone must not overtake that turn.
				if err := runRoomActor(server, roomID, "retry-preparing-turn-drain", func() error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	state, _ := server.worldState().Room(roomID)
	t.Fatalf("room did not reach phase %d: %+v", phase, state.Snapshot())
}

func retryCompetitiveFixture(t *testing.T) (*Server, []*connectionSession, *match.CompetitiveBattle, *sql.DB, tcpSequenceDelivery, []byte) {
	t.Helper()
	return retryCompetitiveFixtureWithRule(t, match.CompetitiveRuleConfig{}, 2)
}

func retryCompetitiveFixtureWithRule(t *testing.T, rule match.CompetitiveRuleConfig, count int) (*Server, []*connectionSession, *match.CompetitiveBattle, *sql.DB, tcpSequenceDelivery, []byte) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.serverLifecycle = newServerLifecycle()
	sessions := []*connectionSession{owner, peer}
	for i := len(sessions); i < count; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID, profile.GameInfo.RoleID = uint16(i+1), byte(7+i%2)
		conn, client := net.Pipe()
		t.Cleanup(func() { conn.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		p := &connectionSession{Profile: profile, connection: conn, remoteAddress: fmt.Sprintf("127.0.0.1:%d", 41001+i)}
		p.setUIN(1_000_001 + uint32(i))
		if err := server.worldState().EnterLobby(p.UIN, p.Profile); err != nil {
			t.Fatal(err)
		}
		if _, err := server.worldState().JoinRoom(p.UIN, p.Profile, owner.RoomID, profile.GameInfo.RoleID, byte(1+i%2)); err != nil {
			t.Fatal(err)
		}
		p.setRoomID(owner.RoomID)
		p.worldUIN = p.UIN
		server.liveSessions[conn] = p
		sessions = append(sessions, p)
	}
	for _, p := range sessions {
		p.Profile.Identity, p.Profile.Inventory = 0, nil
		p.Profile.GameInfo.Point = application.CompetitiveProgressionBonusLimit
		p.Profile.GameInfo, _ = game.ApplyCompetitiveExperience(p.Profile.GameInfo, 0)
		previous := p.connection
		qqt2ObserveHeroRecipient(t, server, p)
		previous.Close()
	}
	db := retrySettlementDatabase(t, server, sessions)
	t.Cleanup(func() { server.Close() })
	for _, p := range sessions[1:] {
		if _, err := server.worldState().SetReady(p.UIN, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.worldState().StartMatchWithID(owner.UIN, 77); err != nil {
		t.Fatal(err)
	}
	// The production start path creates this game's settlement gate; the
	// fixture performs the same authoritative start directly.
	if err := server.ensureRoomSettlementGate(77); err != nil {
		t.Fatal(err)
	}
	var participants []match.CompetitiveParticipant
	for i, p := range sessions {
		participants = append(participants, match.CompetitiveParticipant{UIN: p.UIN, PlayerID: p.Profile.PlayerID, RoleID: p.Profile.GameInfo.RoleID, TeamID: byte(1 + i%2)})
	}
	battle := startWorkbookXPFixtureBattle(t, server, workbookTestTime(8), 77, 11, 1, participants, rule)
	server.projectRoomMatch(owner.RoomID, 77, 11)
	for _, p := range sessions {
		p.mu.Lock()
		p.applyPendingProjections()
		p.mu.Unlock()
	}
	var resolution match.CompetitiveResolution
	var err error
	for i := 1; i < len(sessions); i += 2 {
		if resolution, err = battle.RecordDeath(sessions[i].Profile.PlayerID); err != nil {
			t.Fatal(err)
		}
	}
	if err != nil || !resolution.NewlyConcluded {
		t.Fatalf("real death did not conclude: %+v %v", resolution, err)
	}
	data := competitiveGameOverData(90000, resolution)
	display := server.competitiveDisplay(data, battle, owner.RoomID)
	packet, err := game.BuildLocalGameOverPushForRecipient(owner.packetTemplate(), owner.RoomID, 1, display)
	if err != nil {
		t.Fatal(err)
	}
	commit := &competitiveRoomSettlementCommit{RoomID: owner.RoomID, Battle: battle, GameOver: data}
	delivery := tcpSequenceDelivery{connection: owner.connection, session: owner, connectionID: owner.connectionID,
		completionRoomID: owner.RoomID, completionGameID: 77, completeCompetitive: true,
		competitiveRoomSettlement: commit, followUp: packet, followUpResult: "retry-test-final"}
	return server, sessions, battle, db, delivery, packet
}

func TestRoomSettlementRetryCompetitiveSQLiteFailureRetainsGame(t *testing.T) {
	server, sessions, battle, db, delivery, packet := retryCompetitiveFixture(t)
	rejectRetrySettlement(t, db)
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "injected-db-failure"); !handled || ok {
		t.Fatalf("failed commit was delivered: %t/%t", handled, ok)
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if snap := state.Snapshot(); snap.Phase != roomstate.PhaseSettling || snap.ActiveGameID != 77 {
		t.Fatalf("failed commit discarded the original game: %+v", snap)
	}
	if current, err := server.competitiveBattle(77); err != nil || current != battle {
		t.Fatal("failed commit discarded original battle", err)
	}
	for _, p := range sessions {
		stored, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || stored.GameInfo.Point != application.CompetitiveProgressionBonusLimit || p.CurrentGameID != 77 || len(p.connection.(*qqt2HeroGatedWrite).results()) != 0 {
			t.Fatal("partial commit or premature terminal", stored.GameInfo, err)
		}
	}
	releaseRetrySettlement(t, db)
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "legal-original-game-retry"); !handled || !ok {
		t.Fatalf("same-game retry rejected: %t/%t", handled, ok)
	}
}

func TestRoomSettlementRetryOrderedCompetitiveRecoversWithoutClientResend(t *testing.T) {
	server, sessions, _, db, delivery, _ := retryCompetitiveFixture(t)
	rejectRetrySettlement(t, db)
	if !server.deliverTCPSequence(delivery) {
		t.Fatal("transient persistence failure closed the original TCP")
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if state.Snapshot().Phase != roomstate.PhaseSettling {
		t.Fatal("failed original game was not retained")
	}
	for _, p := range sessions {
		if len(p.connection.(*qqt2HeroGatedWrite).results()) != 0 {
			t.Fatal("uncommitted GAME_OVER escaped")
		}
	}
	releaseRetrySettlement(t, db)
	// No dispatcher call or direct completion follows: only production retry.
	waitRetryState(t, server, sessions[0].RoomID, roomstate.PhasePreparing)
	for i, p := range sessions {
		if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "retry-barrier") {
			t.Fatal("original connection unusable after retry")
		}
		stored, err := server.playerStore.Load(t.Context(), p.UIN)
		want := []uint32{100, 60}[i] // Thursday x2, two real humans x1; no low-balance multiplier.
		if err != nil || stored.GameInfo.Point-application.CompetitiveProgressionBonusLimit != want || len(p.connection.(*qqt2HeroGatedWrite).results()) != 1 {
			t.Fatalf("retry credit/terminal not exactly once: %+v %v", stored.GameInfo, err)
		}
	}
}

func TestRoomSettlementRetryDamageAutomaticRecoveryAndNewGameIsolation(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Fatal("explicit static map catalog required")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, stale := range []bool{false, true} {
		name := "recover"
		if stale {
			name = "new_game"
		}
		t.Run(name, func(t *testing.T) {
			server, sessions, battle, written := newDamageProbeFixture(t)
			db := retrySettlementDatabase(t, server, sessions)
			server.mapCatalog = catalog
			damageFeature(t, server, sessions[0], "ready 1")
			hit := probeDamageOriginals(t, server, sessions, false)
			probeDamageUpload(t, server, sessions[0], probeDamageToken, hit)
			if _, err := battle.RecordNPCDeath(1000); err != nil {
				t.Fatal(err)
			}
			rejectRetrySettlement(t, db)
			body := make([]byte, 14)
			binary.BigEndian.PutUint16(body[0:2], 1)
			binary.BigEndian.PutUint32(body[2:6], 90000)
			binary.BigEndian.PutUint32(body[6:10], game.NoRemoteContinueFileIDWire)
			terminal := sendAdventureTransitionEvent(t, server, sessions[0], 5, game.RequestGameNextMap, body)
			if terminal.afterResponse == nil {
				t.Fatal("actual terminal did not defer audit")
			}
			value, _ := server.adventureDamageCompletions.Load(uint32(77))
			pending := value.(*adventureDamageCompletion)
			terminal.afterResponse()
			damageFeature(t, server, sessions[0], "Z|"+probeDamageToken+"|1|0|0")
			waitRetryState(t, server, sessions[0].RoomID, roomstate.PhaseSettling)
			if err := runRoomActor(server, sessions[0].RoomID, "retry-test-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			if pending.done.Load() {
				t.Fatal("failed audit settlement retired its only recovery continuation")
			}
			for _, p := range sessions {
				stored, err := server.playerStore.Load(t.Context(), p.UIN)
				if err != nil || stored.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit {
					t.Fatal("failed room transaction partially committed", stored.GameInfo, err)
				}
			}
			if stale {
				if _, err := server.worldState().FinishSettlement(sessions[0].UIN, 77); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().StartMatchWithID(sessions[0].UIN, 99); err != nil {
					t.Fatal(err)
				}
				server.projectRoomMatch(sessions[0].RoomID, 99, 1804)
			}
			releaseRetrySettlement(t, db)
			deadline := time.Now().Add(4 * time.Second)
			for !pending.done.Load() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !pending.done.Load() {
				t.Fatal("automatic recovery never terminated")
			}
			if err := runRoomActor(server, sessions[0].RoomID, "retry-completion-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			for i, p := range sessions {
				if !server.writeTCP(p.connection, p.connectionID, "local", p.remoteAddress, nil, "damage-retry-barrier") {
					t.Fatal("damage retry writer failed")
				}
				stored, err := server.playerStore.Load(t.Context(), p.UIN)
				if err != nil {
					t.Fatal(err)
				}
				stream, _ := written[i].snapshot()
				finals := retryGameOvers(t, stream)
				if stale {
					if stored.GameInfo.ExtPoint != application.AdventureProgressionBonusLimit || len(finals) != 0 {
						t.Fatal("old retry committed or notified a new game")
					}
					continue
				}
				gain := stored.GameInfo.ExtPoint - application.AdventureProgressionBonusLimit
				if gain <= 0 || len(finals) != 1 {
					t.Fatalf("automatic retry did not credit and notify exactly once: gain=%d finals=%d", gain, len(finals))
				}
				for _, result := range finals[0].Results {
					profile, err := server.playerStore.Load(t.Context(), sessions[int(result.PlayerID)-1].UIN)
					if err != nil || int64(result.TotalFieldScore()) != profile.GameInfo.ExtPoint-application.AdventureProgressionBonusLimit {
						t.Fatal("recipient reward table differs from SQLite", err)
					}
				}
			}
		})
	}
}

func retryGameOvers(t *testing.T, stream []byte) []game.GameOverData {
	t.Helper()
	var finals []game.GameOverData
	for _, packet := range frameLocalPackets(stream) {
		inspection, err := game.InspectLocalPacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		if inspection.Command != game.GameEventNotifyCommand {
			continue
		}
		event, err := game.ParseNotifyGameEventPayload(inspection.Payload)
		if err != nil || event.Schema != game.NotifyGameOverEvent {
			continue
		}
		data, err := game.ParseGameOverData(event.Body)
		if err != nil {
			t.Fatal(err)
		}
		finals = append(finals, data)
	}
	return finals
}

func TestRoomSettlementRetryLimitsAndPersistenceOnly(t *testing.T) {
	for _, kind := range []string{"limit", "deadline", "socket", "stale-room"} {
		t.Run(kind, func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			retry := &roomCompletionRetry{deadline: time.Now().Add(time.Second)}
			cause := error(&roomRewardPersistenceError{errors.New("injected commit")})
			switch kind {
			case "limit":
				retry.failures.Store(roomSettlementRetryAttempts - 1)
			case "deadline":
				retry.deadline = time.Now().Add(-time.Second)
			case "socket", "stale-room":
				cause = errors.New(kind)
			}
			server.retryCompletedRoomGameOver(tcpSequenceDelivery{settlementRetry: retry}, nil, "bounds", cause)
			if retry.queued.Load() || retry.deferred.Load() != retryableRoomRewardWrite(cause) {
				t.Fatal("retry timer budget or persistence/socket distinction changed")
			}
		})
	}
}

func TestRoomSettlementRetryDamageQueuedResultRejectsSameRoomReentry(t *testing.T) {
	server, sessions, battle, _ := newDamageProbeFixture(t)
	peer := sessions[1]
	previous := peer.connection
	wire := qqt2ObserveHeroRecipient(t, server, peer)
	previous.Close()
	// Block an earlier FIFO frame, before the terminal's current() predicate.
	wire.release = make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(wire.release) })
	if !server.enqueueTCP(peer.connection, peer.connectionID, "local", peer.remoteAddress, peer.packetTemplate(), "block-before-old-result") {
		t.Fatal("could not block synthetic FIFO")
	}
	select {
	case <-wire.entered:
	case <-time.After(time.Second):
		t.Fatal("FIFO gate did not enter")
	}
	damageFeature(t, server, sessions[0], "ready 1")
	hit := probeDamageOriginals(t, server, sessions, false)
	probeDamageUpload(t, server, sessions[0], probeDamageToken, hit)
	base := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(1, 100), restoredAdventureResult(2, 100)}}
	after, deferred := server.deferAdventureDamageCompletion(sessions[0], battle, base)
	if !deferred {
		t.Fatal("audit did not create terminal continuation")
	}
	after()
	damageFeature(t, server, sessions[0], "Z|"+probeDamageToken+"|1|0|0")
	waitRetryState(t, server, sessions[0].RoomID, roomstate.PhasePreparing)
	if err := runRoomActor(server, peer.RoomID, "leave-and-reenter-before-queued-write", func() error {
		roomID := peer.RoomID
		if _, err := server.worldState().LeaveRoom(peer.UIN, roomstate.LeaveVoluntary); err != nil {
			return err
		}
		peer.setRoomID(0)
		if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, roomID, peer.selectedRoleID(), 2); err != nil {
			return err
		}
		peer.setRoomID(roomID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	release.Do(func() { close(wire.release) })
	if !server.writeTCP(peer.connection, peer.connectionID, "local", peer.remoteAddress, nil, "reentry-writer-barrier") {
		t.Fatal("connection closed after skipping obsolete terminal")
	}
	if len(wire.results()) != 0 {
		t.Fatal("old GAME_OVER reached the same account after same-room reentry")
	}
}
