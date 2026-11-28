package probe

import (
	"context"
	"database/sql"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func c29ProbeMarriageFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c29.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	first := newChatSession(1_000_001, 1, 1, 0, nil, nil)
	second := newChatSession(1_000_002, 2, 1, 0, nil, nil)
	for index, session := range []*connectionSession{first, second} {
		session.Profile.Nickname = "C29"
		session.Profile.Gender = byte(index)
		session.Profile.Inventory = nil
		session.remoteAddress = "203.0.113.9:50000"
		if index == 0 {
			session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateMarriageProposal(t.Context(), first.UIN, second.UIN, "C29"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(t.Context(), second.UIN, first.UIN, true); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	server.done = make(chan struct{})
	if _, err := server.players(); err != nil {
		t.Fatal(err)
	}
	return server, first, second, path
}

func c29ProbeFinal(session *connectionSession, gameID uint32) application.AdventureSettlementRequest {
	return application.AdventureSettlementRequest{UIN: session.UIN, Settlement: application.AdventureSettlement{
		Result: game.GameResultWin, AdventurePoints: 100,
		PetRound: application.PetRoundSettlement{GameID: gameID},
		Reward:   &persistence.AdventureReward{UIN: session.UIN, GameID: gameID, Final: true, WholeElapsedMS: 40000, ShortestStageMS: 11000},
	}}
}

func TestC29AdventureDeliveredLevelUpPreservesIntimacyWithoutExperienceBonus(t *testing.T) {
	server, first, second, _ := c29ProbeMarriageFixture(t)
	if _, _, err := server.playerStore.SetMarriageLoyalty(t.Context(), first.UIN, 347); err != nil {
		t.Fatal(err)
	}
	members := []*connectionSession{first, second}
	before := server.marriageExperienceBonuses(members)
	if before[first.UIN] != 0 || before[second.UIN] != 0 {
		t.Fatalf("pre-final experience bonus = %+v, want none", before)
	}
	if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(first, 77), c29ProbeFinal(second, 77)}); err != nil {
		t.Fatal(err)
	}
	if pending := server.marriageExperienceBonuses(members); pending[first.UIN] != 0 || pending[second.UIN] != 0 {
		t.Fatalf("undelivered reward changed bonus early: %+v", pending)
	}
	if err := server.drainAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Actual loyalty and level rewards still advance, while neither the old
	// session level nor the newly committed level supplies experience bonuses.
	after := server.marriageExperienceBonuses(members)
	if after[first.UIN] != 0 || after[second.UIN] != 0 {
		t.Fatalf("next match retained stale pre-award marriage level: %+v", after)
	}
	for _, session := range members {
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != 350 || marriage.Level != 2 {
			t.Fatalf("delivered marriage level = %+v, %v", marriage, err)
		}
		item, found, err := server.playerStore.InventoryItem(t.Context(), session.UIN, persistence.MarriageHeartFireworkItemID)
		if err != nil || !found || item.NumOfItem != 5 {
			t.Fatalf("level-2 award missing for UIN %d: %+v, %v", session.UIN, item, err)
		}
	}
	if err := server.drainAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, session := range members {
		item, _, err := server.playerStore.InventoryItem(t.Context(), session.UIN, persistence.MarriageHeartFireworkItemID)
		if err != nil || item.NumOfItem != 5 {
			t.Fatalf("second drain repeated level prize for UIN %d: %+v, %v", session.UIN, item, err)
		}
	}
}

func TestC29AdventureRoomFinalizationSurvivesMarriageDeliveryFailure(t *testing.T) {
	server, first, second, path := c29ProbeMarriageFixture(t)
	firstConn, firstPeer := net.Pipe()
	secondConn, secondPeer := net.Pipe()
	for _, connection := range []net.Conn{firstConn, firstPeer, secondConn, secondPeer} {
		t.Cleanup(func() { _ = connection.Close() })
	}
	first.connection, second.connection = firstConn, secondConn
	server.liveSessions = map[net.Conn]*connectionSession{firstConn: first, secondConn: second}
	cleanupTestTCPSenders(t, server)
	t.Cleanup(func() { server.roomActors.close() })
	if err := server.createSessionRoom(first, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	if err := server.worldState().EnterLobby(second.UIN, second.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(second.UIN, second.Profile, 1, second.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	second.setRoomID(1)
	second.worldUIN = second.UIN
	if _, err := server.worldState().SetReady(second.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().StartMatchWithID(first.UIN, 77); err != nil {
		t.Fatal(err)
	}
	// World.StartMatch is driven directly here, so reproduce the gate normally
	// reserved/activated by the production start handler before settling.
	if err := server.ensureRoomSettlementGate(77); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewAdventureBattleWithStage(77, 1649, 1, 1, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.ConfigureTimeLimit(40 * time.Second); err != nil {
		t.Fatal(err)
	}
	if resolution, err := battle.ConcludeTimeout(battle.Deadline()); err != nil || !resolution.NewlyConcluded {
		t.Fatalf("final battle timeout = %+v, %v", resolution, err)
	}
	server.battles = map[uint32]*match.AdventureBattle{77: battle}
	for _, session := range []*connectionSession{first, second} {
		session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 77, 77, 1649
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `CREATE TRIGGER c29_reject_intimacy BEFORE UPDATE OF loyalty ON marriage_members WHEN NEW.loyalty>OLD.loyalty BEGIN SELECT RAISE(ABORT,'C29 intimacy-only failure'); END`); err != nil {
		t.Fatal(err)
	}
	commit := adventureRoomSettlementCommit{Battle: battle, GameOver: game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{
		{PlayerID: first.Profile.PlayerID, Result: game.GameResultLoss},
		{PlayerID: second.Profile.PlayerID, Result: game.GameResultLoss},
	}}}
	if err := server.completeAdventureRoomMatch(first, "c29", commit); err != nil {
		t.Fatalf("intimacy-only failure stranded room finalization: %v", err)
	}
	state, active := server.worldState().Room(1)
	if !active || state.Snapshot().Phase != roomstate.PhasePreparing || state.Snapshot().ActiveGameID != 0 {
		t.Fatalf("room did not return to preparing: active=%t state=%+v", active, state)
	}
	if first.CurrentGameID != 0 || second.CurrentGameID != 0 {
		t.Fatal("successful final retained a live session game")
	}
	if _, err := server.adventureBattle(77); err == nil {
		t.Fatal("successful final retained battle")
	}
	count, err := server.playerService.ProcessAdventureMarriageRewards(t.Context(), time.Now().Add(time.Minute), 32)
	if err == nil || count != 1 {
		t.Fatalf("injected delivery error = count %d, %v", count, err)
	}
	if state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatal("asynchronous delivery failure changed completed room phase")
	}
	pending, err := server.playerStore.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(time.Hour), 32)
	if err != nil || len(pending) != 1 || pending[0].Attempts != 1 || pending[0].Delta != 1 {
		t.Fatalf("failed delivery lost durable retry: %+v, %v", pending, err)
	}
	if _, err := db.ExecContext(t.Context(), `DROP TRIGGER c29_reject_intimacy`); err != nil {
		t.Fatal(err)
	}
	if err := server.drainAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, session := range []*connectionSession{first, second} {
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != 1 {
			t.Fatalf("recovered final intimacy = %+v, %v", marriage, err)
		}
	}
}

func TestC29AdventureMarriageWorkerStopsOnServerDone(t *testing.T) {
	server, _, _, _ := c29ProbeMarriageFixture(t)
	server.wg.Add(1)
	go server.runAdventureMarriageRewards(context.Background())
	close(server.done)
	stopped := make(chan struct{})
	go func() {
		server.wg.Wait()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("marriage worker did not stop on server shutdown")
	}
	if _, err := server.playerStore.LoadMarriage(t.Context(), 1_000_001); err != nil {
		t.Fatalf("worker shutdown closed persistence before final drain: %v", err)
	}
}

func TestC29AdventureShutdownDrainContinuesPastFailedBatch(t *testing.T) {
	server, first, second, path := c29ProbeMarriageFixture(t)
	third := newChatSession(1_000_003, 3, 1, 0, nil, nil)
	fourth := newChatSession(1_000_004, 4, 1, 0, nil, nil)
	for index, session := range []*connectionSession{third, fourth} {
		session.Profile.Nickname = "C29 healthy pair"
		session.Profile.Gender = byte(index)
		session.Profile.Inventory = nil
		if index == 0 {
			session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.playerStore.CreateMarriageProposal(t.Context(), third.UIN, fourth.UIN, "C29"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.AnswerMarriageProposal(t.Context(), fourth.UIN, third.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(first, 1), c29ProbeFinal(second, 1)}); err != nil {
		t.Fatal(err)
	}
	// More than one worker batch is important: a failure in the first batch
	// must not skip a healthy couple whose jobs were not selected yet.
	for gameID := uint32(100); gameID < 133; gameID++ {
		if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(third, gameID), c29ProbeFinal(fourth, gameID)}); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `CREATE TRIGGER c29_reject_one_couple BEFORE UPDATE OF loyalty ON marriage_members WHEN NEW.uin=1000001 AND NEW.loyalty>OLD.loyalty BEGIN SELECT RAISE(ABORT,'C29 one couple failure'); END`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	err = server.drainAdventureMarriageRewards(ctx)
	cancel()
	if err == nil {
		t.Fatal("shutdown drain discarded the permanent delivery failure")
	}
	var done, failed, attempts int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM adventure_marriage_rewards WHERE state='done'`).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*), MAX(attempts) FROM adventure_marriage_rewards WHERE state='failed'`).Scan(&failed, &attempts); err != nil {
		t.Fatal(err)
	}
	if done != 33 || failed != 1 || attempts != persistence.AdventureMarriageMaxAttempts {
		t.Fatalf("shutdown stopped early or retried without bound: done=%d failed=%d attempts=%d", done, failed, attempts)
	}
	for _, session := range []*connectionSession{third, fourth} {
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != 99 {
			t.Fatalf("healthy couple's later batch was skipped: %+v, %v", marriage, err)
		}
	}
	if _, err := db.ExecContext(t.Context(), `DROP TRIGGER c29_reject_one_couple`); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := server.drainAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, session := range []*connectionSession{first, second, third, fourth} {
		want := uint32(3)
		if session == third || session == fourth {
			want = 99
		}
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != want {
			t.Fatalf("restart recovery lost failed reward or repeated a completed one: %+v, %v; want %d", marriage, err, want)
		}
	}
}

func TestC29AdventureWorkerDefersBusyCoupleWithoutStarvingOthers(t *testing.T) {
	server, first, second, _ := c29ProbeMarriageFixture(t)
	third := newChatSession(1_000_003, 3, 1, 0, nil, nil)
	fourth := newChatSession(1_000_004, 4, 1, 0, nil, nil)
	for index, session := range []*connectionSession{third, fourth} {
		session.Profile.Nickname = "C29 other couple"
		session.Profile.Gender = byte(index)
		session.Profile.Inventory = nil
		if index == 0 {
			session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.playerStore.CreateMarriageProposal(t.Context(), third.UIN, fourth.UIN, "C29"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.AnswerMarriageProposal(t.Context(), fourth.UIN, third.UIN, true); err != nil {
		t.Fatal(err)
	}
	for index, pair := range [][2]*connectionSession{{first, second}, {third, fourth}} {
		if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(pair[0], uint32(index+1)), c29ProbeFinal(pair[1], uint32(index+1))}); err != nil {
			t.Fatal(err)
		}
	}
	// UpdateStoredProfile holds the same public service account lock used by
	// real profile edits. Its callback is suspended outside a DB transaction;
	// this is account contention, never an injected SQLite writer conflict.
	locked := make(chan struct{})
	release := make(chan struct{})
	updaterDone := make(chan error, 1)
	go func() {
		updaterDone <- server.playerService.UpdateStoredProfile(t.Context(), second.UIN, func(*game.PlayerProfile) error {
			close(locked)
			<-release
			return nil
		})
	}()
	workerCtx, cancelWorker := context.WithCancel(t.Context())
	workerStopped := make(chan struct{})
	released := false
	t.Cleanup(func() {
		cancelWorker()
		if !released {
			close(release)
		}
		select {
		case <-updaterDone:
		case <-time.After(2 * time.Second):
			t.Error("profile lock holder did not stop")
		}
		select {
		case <-workerStopped:
		case <-time.After(2 * time.Second):
			t.Error("marriage worker did not stop")
		}
	})
	select {
	case <-locked:
	case <-time.After(time.Second):
		t.Fatal("fixture did not acquire second spouse's account lock")
	}
	started := time.Now()
	server.wg.Add(1)
	go server.runAdventureMarriageRewards(workerCtx)
	go func() {
		server.wg.Wait()
		close(workerStopped)
	}()
	waitLoyalty := func(uin, want uint32, timeout time.Duration) {
		t.Helper()
		deadline := time.NewTimer(timeout)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			marriage, err := server.playerStore.LoadMarriage(t.Context(), uin)
			if err != nil {
				t.Fatal(err)
			}
			if marriage.Loyalty == want {
				return
			}
			select {
			case <-deadline.C:
				t.Fatalf("UIN %d marriage loyalty remained %d, want %d", uin, marriage.Loyalty, want)
			case <-workerStopped:
				t.Fatal("worker permanently exited while a couple was only busy")
			case <-tick.C:
			}
		}
	}
	waitLoyalty(third.UIN, 3, 2*time.Second)
	if remaining := 8200*time.Millisecond - time.Since(started); remaining > 0 {
		timer := time.NewTimer(remaining)
		select {
		case <-timer.C:
		case <-workerStopped:
			timer.Stop()
			t.Fatal("worker exited after repeated account contention")
		}
	}
	pending, err := server.playerStore.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(time.Minute), 32)
	if err != nil || len(pending) != 1 || pending[0].UIN != first.UIN || pending[0].Attempts != 0 || pending[0].State != "pending" {
		t.Fatalf("8-second contention consumed retry budget or lost job: %+v, %v", pending, err)
	}
	marriage, err := server.playerStore.LoadMarriage(t.Context(), first.UIN)
	if err != nil || marriage.Loyalty != 0 {
		t.Fatalf("busy couple was credited without its account locks: %+v, %v", marriage, err)
	}
	close(release)
	released = true
	// Keep the same running worker. No recovery call, restart, or direct drain
	// may be needed when an ordinary account edit releases its lock.
	waitLoyalty(first.UIN, 3, 5*time.Second)
	for _, session := range []*connectionSession{second, third, fourth} {
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != 3 {
			t.Fatalf("worker lost or repeated a couple's award: %+v, %v", marriage, err)
		}
	}
}

func TestC29AdventureShutdownDrainSkipsBusyAccountAcrossBatches(t *testing.T) {
	server, first, second, _ := c29ProbeMarriageFixture(t)
	third := newChatSession(1_000_003, 3, 1, 0, nil, nil)
	fourth := newChatSession(1_000_004, 4, 1, 0, nil, nil)
	for index, session := range []*connectionSession{third, fourth} {
		session.Profile.Nickname = "C29 shutdown couple"
		session.Profile.Gender = byte(index)
		session.Profile.Inventory = nil
		if index == 0 {
			session.Profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(persistence.MarriageProposalItemID, 1)}
		}
		if err := server.playerStore.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := server.playerStore.CreateMarriageProposal(t.Context(), third.UIN, fourth.UIN, "C29"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerStore.AnswerMarriageProposal(t.Context(), fourth.UIN, third.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(first, 1), c29ProbeFinal(second, 1)}); err != nil {
		t.Fatal(err)
	}
	for gameID := uint32(100); gameID < 133; gameID++ {
		if _, err := server.playerService.ApplyAdventureSettlements(t.Context(), []application.AdventureSettlementRequest{c29ProbeFinal(third, gameID), c29ProbeFinal(fourth, gameID)}); err != nil {
			t.Fatal(err)
		}
	}
	locked, release := make(chan struct{}), make(chan struct{})
	updaterDone := make(chan error, 1)
	go func() {
		updaterDone <- server.playerService.UpdateStoredProfile(t.Context(), second.UIN, func(*game.PlayerProfile) error {
			close(locked)
			<-release
			return nil
		})
	}()
	released, joined := false, false
	t.Cleanup(func() {
		if !released {
			close(release)
		}
		if !joined {
			select {
			case <-updaterDone:
			case <-time.After(2 * time.Second):
				t.Error("shutdown fixture account operation did not stop")
			}
		}
	})
	select {
	case <-locked:
	case <-time.After(time.Second):
		t.Fatal("fixture did not hold second spouse lock")
	}
	// Exercise the shutdown-only drain rather than the normal worker API.
	server.closed = true
	close(server.done)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	started := time.Now()
	err := server.drainAdventureMarriageRewards(ctx)
	cancel()
	if err == nil || time.Since(started) >= 2*time.Second {
		t.Fatalf("shutdown drain spun on one busy account: elapsed=%v, err=%v", time.Since(started), err)
	}
	pending, err := server.playerStore.PendingAdventureMarriageRewards(t.Context(), time.Now().Add(48*time.Hour), 32)
	if err != nil || len(pending) != 1 || pending[0].UIN != first.UIN || pending[0].State != "pending" || pending[0].Attempts != 0 {
		t.Fatalf("shutdown contention spent failure budget or stranded healthy batches: %+v, %v", pending, err)
	}
	for _, session := range []*connectionSession{third, fourth} {
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != 99 {
			t.Fatalf("busy first row starved later shutdown batch: %+v, %v", marriage, err)
		}
	}
	close(release)
	released = true
	select {
	case err := <-updaterDone:
		joined = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("held profile edit did not release")
	}
	// Simulate startup's fresh service and durable recovery. Neither the old
	// process nonce nor its shutdown cutoff may prevent this pending payout.
	restarted, err := application.NewPlayerService(server.playerStore, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.RecoverAdventureMarriageRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if count, err := restarted.ProcessAdventureMarriageRewards(t.Context(), time.Now(), 32); err != nil || count != 1 {
		t.Fatalf("startup failed to recover shutdown-deferred account: count=%d, err=%v", count, err)
	}
	for _, session := range []*connectionSession{first, second, third, fourth} {
		want := uint32(3)
		if session == third || session == fourth {
			want = 99
		}
		marriage, err := server.playerStore.LoadMarriage(t.Context(), session.UIN)
		if err != nil || marriage.Loyalty != want {
			t.Fatalf("startup repeated or lost shutdown award: %+v, %v; want %d", marriage, err, want)
		}
	}
}
