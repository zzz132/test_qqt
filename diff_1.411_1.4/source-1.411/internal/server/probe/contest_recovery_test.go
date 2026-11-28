package probe

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// contestRecoveryPreparedParty creates a real World room and a durable
// speedrun-capable session/battle, but does not commit the match. Tests choose
// whether to start it synchronously, after World departure, or concurrently
// with recovery.
func contestRecoveryPreparedParty(t *testing.T) (*Server, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "recovery.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	if err = store.Save(t.Context(), 2, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	server.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		close(server.done)
		server.mu.Unlock()
		server.wg.Wait()
		server.contestMu.Lock()
		runs := make([]*contestRuntime, 0, len(server.contestRuns))
		for _, run := range server.contestRuns {
			runs = append(runs, run)
		}
		server.contestMu.Unlock()
		for _, run := range runs {
			if run.archive != nil && run.battle != nil {
				_, _ = run.archive.Close(run.elapsed())
			}
			if run.serverData != nil && run.battle != nil {
				facts, factsErr := server.contestServerDataFacts(run)
				if factsErr == nil {
					_, _, _ = run.serverData.Close(run.recordingElapsed(), contests.ServerDataEnd{}, facts)
				}
			}
		}
	})
	owner := &connectionSession{UIN: 2, Profile: profile, localAddress: "127.0.0.1:8000", remoteAddress: "127.0.0.1:9000"}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	owner.contestReady.Store(true)
	owner.contestPlan = &contestPlan{UIN: 2, Kind: contests.Speedrun, MapID: 1649, PreparedAt: time.Now()}
	if err = server.createSessionRoom(owner, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 99
	owner.CurrentStageGameID = 99
	owner.CurrentMapID = 1649
	battle, err := match.NewAdventureBattleWithStage(99, 1649, 42, 1, 2, []match.AdventureParticipant{{UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return server, owner, battle
}

func contestRecoveryParty(t *testing.T) (*Server, *connectionSession, *match.AdventureBattle) {
	t.Helper()
	server, owner, battle := contestRecoveryPreparedParty(t)
	state, active := server.worldState().Room(63)
	if !active {
		t.Fatal("contest recovery room missing")
	}
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	if err := server.startContest(owner, battle, game.GameBeginData{GameID: 99, MapID: 1649, ItemSeed: 42}); err != nil {
		t.Fatal(err)
	}
	return server, owner, battle
}

func contestRecoveryIdleWorld(t *testing.T) (*Server, *connectionSession) {
	t.Helper()
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	owner := &connectionSession{UIN: 2, Profile: profile}
	owner.liveUIN.Store(2)
	owner.livePlayerID.Store(2)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	return server, owner
}

func contestRecoveryActiveWorld(t *testing.T) (*Server, *connectionSession) {
	t.Helper()
	server, owner := contestRecoveryIdleWorld(t)
	state, active := server.worldState().Room(63)
	if !active {
		t.Fatal("contest recovery room missing")
	}
	if _, err := state.StartMatch(98); err != nil {
		t.Fatal(err)
	}
	return server, owner
}

func contestRecoveryStatus(t *testing.T, server *Server, uin uint32) contests.Result {
	t.Helper()
	run := server.contest(99)
	if run == nil {
		t.Fatal("contest runtime missing")
	}
	result, err := server.playerStore.ContestResult(t.Context(), run.id)
	if err != nil {
		t.Fatal(err)
	}
	if result.UIN != uin {
		t.Fatalf("durable UIN %d, want %d", result.UIN, uin)
	}
	return result
}

// contestRecoveryReadyFlags snapshots every authoritative Ready flag and the
// World revision. Recovery tests compare real before/after values: a room owner
// is never Ready by design, so a fixture must not assume SetReady(owner,true)
// produced a true flag.
func contestRecoveryReadyFlags(state *roomstate.State) (map[uint16]bool, uint64) {
	snapshot := state.Snapshot()
	flags := make(map[uint16]bool, len(snapshot.Members))
	for _, member := range snapshot.Members {
		flags[member.PlayerID] = member.Ready
	}
	return flags, snapshot.Revision
}

func TestContestRecoveryKeepsAuthoritativeLiveMatch(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) == nil {
		t.Fatal("live contest runtime was finalized")
	}
	if result := contestRecoveryStatus(t, server, owner.UIN); result.Finished() || result.Status != "running" {
		t.Fatalf("live durable run changed: %+v", result)
	}
	if !server.accountContestActive(owner.UIN) {
		t.Fatal("live account guard was released")
	}
	if err := server.requirePetMutationContext(owner); !errors.Is(err, errPetMutationContext) {
		t.Fatalf("live match pet guard = %v", err)
	}
	if owner.CurrentGameID != 99 {
		t.Fatalf("live match projection cleared: %d", owner.CurrentGameID)
	}
}

func TestContestRecoveryKeepsWorldPreparingPrecreatedStart(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	// Exiting the match leaves the same room and account in Preparing with no
	// active game. A member there is not a "no world member" orphan.
	if _, err := server.worldState().CompleteMatch(owner.UIN, 99); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 0, 0, 0
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) == nil {
		t.Fatal("preparing-room runtime was treated as orphan")
	}
	if result := contestRecoveryStatus(t, server, owner.UIN); result.Finished() {
		t.Fatalf("preparing durable run changed: %+v", result)
	}

	// Clear only the cached projection in Preparing/ActiveGame0. CompleteMatch
	// already reset the Ready flag, and the room owner cannot be marked Ready:
	// room.State.setReadyLocked forces owner Ready=false because Start is the
	// explicit owner transition. Prove that fixture state instead of assuming
	// SetReady(owner,true) produced a true flag.
	state, _ := server.worldState().Room(63)
	if _, err := server.worldState().SetReady(owner.UIN, true); err != nil {
		t.Fatal(err)
	}
	readyBefore, revisionBefore := contestRecoveryReadyFlags(state)
	if readyBefore[owner.Profile.PlayerID] {
		t.Fatal("fixture owner was Ready; the owner must start explicitly")
	}
	owner.CurrentGameID = 99
	owner.CurrentStageGameID = 99
	owner.CurrentMapID = 1649
	owner.mu.Lock()
	cleared := server.reconcileContestSessionProjection(owner)
	owner.mu.Unlock()
	if !cleared || owner.CurrentGameID != 0 || owner.CurrentStageGameID != 0 || owner.CurrentMapID != 0 {
		t.Fatalf("stale preparing projection not cleared: %+v", owner)
	}
	readyAfter, revisionAfter := contestRecoveryReadyFlags(state)
	if readyAfter[owner.Profile.PlayerID] != readyBefore[owner.Profile.PlayerID] {
		t.Fatalf("recovery changed the authoritative Ready flag: before=%v after=%v",
			readyBefore[owner.Profile.PlayerID], readyAfter[owner.Profile.PlayerID])
	}
	if revisionAfter != revisionBefore {
		t.Fatalf("projection repair mutated World revision: before=%d after=%d", revisionBefore, revisionAfter)
	}

	// The same run is genuinely orphaned once the World membership is gone;
	// the lifecycle edge must use the formal quit finish.
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) != nil {
		t.Fatal("orphan runtime survived World departure")
	}
	result := func() contests.Result {
		rows, err := server.playerStore.ContestHistory(t.Context(), owner.UIN, contests.Speedrun, 0)
		if err != nil || len(rows) != 1 {
			t.Fatalf("history after quit = %d %v", len(rows), err)
		}
		return rows[0]
	}()
	if result.Status != "quit" || !result.Finished() {
		t.Fatalf("orphan finish status = %+v", result)
	}
	if used, err := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); err != nil || used != 1 {
		t.Fatalf("orphan finish lost attempt: %d %v", used, err)
	}
	// Repeating the lifecycle edge is an idempotent no-op.
	server.reconcileContestRuntimeForAccount(owner.UIN)
}

func TestContestRecoveryAdoptsFinishedDurableRow(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	run := server.contest(99)
	if run == nil {
		t.Fatal("contest runtime missing")
	}
	id := run.id
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	// A maintenance path finalized the same run while the process kept its
	// runtime. Recovery must detach memory, not rewrite the durable outcome.
	if _, err := server.playerStore.FinishContest(t.Context(), id, persistence.ContestFinish{Status: "interrupted"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) != nil {
		t.Fatal("finished durable row retained a runtime")
	}
	result, err := server.playerStore.ContestResult(t.Context(), id)
	if err != nil || result.Status != "interrupted" || !result.Finished() {
		t.Fatalf("durable interrupted row changed: %+v %v", result, err)
	}
	if used, err := server.playerStore.ContestAttempts(t.Context(), owner.UIN, time.Now()); err != nil || used != 1 {
		t.Fatalf("memory adoption changed attempts: %d %v", used, err)
	}
}

func TestContestRecoveryFinishedRowNeverClearsLiveScene(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	run := server.contest(99)
	if run == nil {
		t.Fatal("contest runtime missing")
	}
	// External maintenance may mark the row terminal while the player is still
	// in the authoritative scene. The live World membership wins; recovery must
	// not yank the run from under the game.
	if _, err := server.playerStore.FinishContest(t.Context(), run.id, persistence.ContestFinish{Status: "interrupted"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) == nil {
		t.Fatal("live runtime followed a terminal durable row")
	}
	if !server.accountContestActive(owner.UIN) {
		t.Fatal("live guard released because of external row change")
	}
}

func TestContestRecoveryOrphanQuitIsConcurrentAndIdempotent(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			server.reconcileContestRuntimeForAccount(owner.UIN)
			server.accountContestActive(owner.UIN)
		}()
	}
	workers.Wait()
	if server.contest(99) != nil {
		t.Fatal("orphan runtime retained after concurrent recovery")
	}
	result := func() contests.Result {
		rows, err := server.playerStore.ContestHistory(t.Context(), owner.UIN, contests.Speedrun, 0)
		if err != nil || len(rows) != 1 {
			t.Fatalf("history after concurrent quit = %d %v", len(rows), err)
		}
		return rows[0]
	}()
	if result.Status != "quit" || !result.Finished() {
		t.Fatalf("concurrent orphan finish = %+v", result)
	}
}

func TestContestRecoveryPrecreatedStartIsNotOrphan(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	// A start delivery is the pre-created/world-preparing window. Even without
	// a membership snapshot, recovery must not finalize the pending run.
	server.matchStarts.Store(uint32(99), &matchStartDelivery{roomID: 63, gameID: 99})
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) == nil {
		t.Fatal("pre-created start runtime was finalized")
	}
	server.matchStarts.Delete(uint32(99))
	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) != nil {
		t.Fatal("orphan runtime survived after the start delivery disappeared")
	}
}

func TestContestRecoveryDurableReadWindowKeepsNewScene(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	owner.RoomID = 0
	owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 0, 0, 0
	old := server.contest(99)
	if old == nil {
		t.Fatal("old contest runtime missing")
	}

	// The post-read gate is a pure decision matrix so the read window is
	// deterministic without a mutable package-level test hook. A scene that
	// becomes live while SQLite is reading must win over both the durable row
	// and a finalizer that starts later in the same window.
	for _, tc := range []struct {
		name            string
		scene           contestRecoveryScene
		startPending    bool
		finalizerOwns   bool
		durableFinished bool
		want            contestRecoveryPostReadAction
	}{
		{"new_live_scene", contestRecoverySceneLive, false, false, false, contestRecoveryStopSceneChanged},
		{"other_game_scene", contestRecoverySceneOtherGame, false, false, false, contestRecoveryStopSceneChanged},
		{"scene_wins_over_pending_start", contestRecoverySceneLive, true, false, false, contestRecoveryStopSceneChanged},
		{"scene_wins_over_finalizer", contestRecoverySceneLive, false, true, false, contestRecoveryStopSceneChanged},
		{"precreated_start", contestRecoveryScenePreparing, true, false, false, contestRecoveryStopStartPending},
		{"start_wins_over_finalizer", contestRecoverySceneNoMember, true, true, false, contestRecoveryStopStartPending},
		{"finalizer_during_read", contestRecoverySceneNoMember, false, true, false, contestRecoveryStopFinalizerOwns},
		{"finalizer_wins_over_finished", contestRecoverySceneNoMember, false, true, true, contestRecoveryStopFinalizerOwns},
		{"finished_without_scene", contestRecoverySceneNoMember, false, false, true, contestRecoveryAdoptFinished},
		{"finished_in_preparing_room", contestRecoveryScenePreparing, false, false, true, contestRecoveryAdoptFinished},
		{"running_in_preparing_room", contestRecoveryScenePreparing, false, false, false, contestRecoveryKeepPreparing},
		{"orphan_running", contestRecoverySceneNoMember, false, false, false, contestRecoveryFinishOrphan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := contestRecoveryPostReadDecision(tc.scene, tc.startPending, tc.finalizerOwns, tc.durableFinished)
			if got != tc.want {
				t.Fatalf("post-read decision = %d, want %d", got, tc.want)
			}
		})
	}

	// End-to-end: when the new scene is already authoritative before recovery,
	// the old runtime and its still-running durable row remain untouched.
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatalf("new scene room: %v", err)
	}
	state, active := server.worldState().Room(63)
	if !active {
		t.Fatal("new scene room missing")
	}
	if _, err := state.StartMatch(100); err != nil {
		t.Fatalf("new scene match: %v", err)
	}
	owner.CurrentGameID, owner.CurrentStageGameID, owner.CurrentMapID = 100, 100, 1649
	server.contestMu.Lock()
	server.contestRuns[100] = &contestRuntime{uin: owner.UIN, gameID: 100, roomID: 63}
	server.contestMu.Unlock()

	server.reconcileContestRuntimeForAccount(owner.UIN)
	if server.contest(99) != old {
		t.Fatal("old runtime removed after a new scene appeared")
	}
	if server.contest(100) == nil {
		t.Fatal("new runtime removed")
	}
	if result := contestRecoveryStatus(t, server, owner.UIN); result.Finished() || result.Status != "running" {
		t.Fatalf("old durable run changed in the read window: %+v", result)
	}
}

func TestContestRecoveryFinishedDurableRowLeavesFinalizerOwnership(t *testing.T) {
	t.Run("existing_snapshot", func(t *testing.T) {
		server, owner, _ := contestRecoveryParty(t)
		run := server.contest(99)
		if run == nil {
			t.Fatal("contest runtime missing")
		}
		if _, err := server.playerStore.FinishContest(t.Context(), run.id, persistence.ContestFinish{Status: "interrupted"}, time.Now()); err != nil {
			t.Fatal(err)
		}
		run.mu.Lock()
		run.finishingAt = time.Now()
		run.finishStatus = "quit"
		run.finishSnapshot = &persistence.ContestFinish{Status: "quit"}
		run.mu.Unlock()
		if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
			t.Fatal(err)
		}
		server.reconcileContestRuntimeForAccount(owner.UIN)
		if server.contest(99) == nil {
			t.Fatal("finalizer-owned runtime was removed")
		}
		result, err := server.playerStore.ContestResult(t.Context(), run.id)
		if err != nil || result.Status != "interrupted" {
			t.Fatalf("durable finalizer result changed: %+v %v", result, err)
		}
	})

	t.Run("finalizer_owns_after_durable_read", func(t *testing.T) {
		// A finalizer that starts while SQLite is reading must win over memory
		// adoption. The pure helper proves the exact post-read gate; injecting a
		// real callback into the production read path would require a test-only
		// seam, which this revision intentionally avoids.
		if got := contestRecoveryPostReadDecision(contestRecoverySceneNoMember, false, true, false); got != contestRecoveryStopFinalizerOwns {
			t.Fatalf("post-read decision = %d, want finalizer ownership stop", got)
		}
	})
}

func TestContestRecoveryLoginContinuationKeepsOtherLiveGame(t *testing.T) {
	server, owner := contestRecoveryActiveWorld(t)
	state, _ := server.worldState().Room(63)
	readyBefore := false
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == owner.Profile.PlayerID {
			readyBefore = member.Ready
		}
	}

	session := &connectionSession{UIN: owner.UIN, Profile: game.DefaultPlayerProfile()}
	lease := authenticatedSessionLease{Profile: owner.Profile, RoomID: owner.RoomID,
		CurrentGameID: 97, CurrentStageGameID: 97, CurrentMapID: 1649}
	session.mu.Lock()
	claimed := server.claimAuthenticatedLease(session, "127.0.0.1:9000", owner.UIN, lease)
	session.mu.Unlock()
	if !claimed {
		t.Fatal("login continuation was not claimed")
	}
	if session.CurrentGameID != 97 || session.CurrentStageGameID != 97 || session.CurrentMapID != 1649 {
		t.Fatalf("login repair cleared a projection while another game is live: %+v", session)
	}

	// CurrentGameID-only gates must stay closed even though the cached game
	// (97) differs from the World's active game (98).
	if err := server.requirePetMutationContext(session); !errors.Is(err, errPetMutationContext) {
		t.Fatalf("pet gate accepted a live game after login repair: %v", err)
	}
	if got := server.executeAdventureTierCommand(session, []string{"pve-tier", "0"}); !strings.HasSuffix(got, "|2") {
		t.Fatalf("tier gate accepted a live game after login repair: %s", got)
	}

	// Settlement is still a real scene and must keep the cached projection.
	if _, err := state.BeginSettlement(98); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	cleared := server.reconcileContestSessionProjection(session)
	session.mu.Unlock()
	if cleared || session.CurrentGameID != 97 {
		t.Fatalf("settling scene cleared the cached projection: %+v", session)
	}

	if session.UIN != owner.UIN || session.RoomID != owner.RoomID || session.Profile.PlayerID != owner.Profile.PlayerID {
		t.Fatalf("login repair changed identity/room: %+v", session)
	}
	readyAfter := false
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == owner.Profile.PlayerID {
			readyAfter = member.Ready
		}
	}
	if readyAfter != readyBefore {
		t.Fatal("login repair changed the authoritative Ready flag")
	}
}

func TestContestRecoveryProjectionRequiresBoundIdentity(t *testing.T) {
	server, owner := contestRecoveryIdleWorld(t)
	state, active := server.worldState().Room(63)
	if !active {
		t.Fatal("identity recovery room missing")
	}
	// The room owner cannot be Ready by design (Start is the owner's explicit
	// transition). Keep a legitimate non-owner member Ready=true as the real
	// negative case: projection repair must not touch any World Ready flag.
	if _, err := server.worldState().SetReady(owner.UIN, true); err != nil {
		t.Fatal(err)
	}
	peerProfile := game.DefaultPlayerProfile()
	peerProfile.PlayerID = 3
	if err := server.worldState().EnterLobby(3, peerProfile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(3, peerProfile, owner.RoomID, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().SetReady(3, true); err != nil {
		t.Fatal(err)
	}
	readyBefore, revisionBefore := contestRecoveryReadyFlags(state)
	if readyBefore[owner.Profile.PlayerID] {
		t.Fatal("fixture owner was Ready; the owner must start explicitly")
	}
	if !readyBefore[3] {
		t.Fatal("legitimate non-owner Ready member missing")
	}
	base := func() *connectionSession {
		session := &connectionSession{UIN: owner.UIN, Profile: owner.Profile, RoomID: owner.RoomID,
			CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
		session.liveUIN.Store(owner.UIN)
		return session
	}
	for _, tc := range []struct {
		name   string
		mutate func(*connectionSession)
	}{
		{"player_id", func(session *connectionSession) { session.Profile.PlayerID = 3 }},
		{"section_id", func(session *connectionSession) { session.Profile.SectionID = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := base()
			tc.mutate(session)
			session.mu.Lock()
			cleared := server.reconcileContestSessionProjection(session)
			session.mu.Unlock()
			if cleared || session.CurrentGameID != 99 {
				t.Fatalf("identity mismatch was treated as proof of idleness: %+v", session)
			}
			readyAfter, revisionAfter := contestRecoveryReadyFlags(state)
			for playerID, want := range readyBefore {
				if got := readyAfter[playerID]; got != want {
					t.Fatalf("projection repair changed player %d Ready: before=%v after=%v", playerID, want, got)
				}
			}
			if revisionAfter != revisionBefore {
				t.Fatalf("projection repair mutated World revision: before=%d after=%d", revisionBefore, revisionAfter)
			}
		})
	}

	session := base()
	session.mu.Lock()
	cleared := server.reconcileContestSessionProjection(session)
	session.mu.Unlock()
	if !cleared || session.CurrentGameID != 0 {
		t.Fatalf("matching idle projection was not cleared: %+v", session)
	}
	readyAfter, revisionAfter := contestRecoveryReadyFlags(state)
	for playerID, want := range readyBefore {
		if got := readyAfter[playerID]; got != want {
			t.Fatalf("idle projection clear changed player %d Ready: before=%v after=%v", playerID, want, got)
		}
	}
	if revisionAfter != revisionBefore {
		t.Fatalf("idle projection clear mutated World revision: before=%d after=%d", revisionBefore, revisionAfter)
	}
}

func TestAdventureTierCommandReconcilesStaleProjectionAfterDeparture(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)
	if got := server.executeAdventureTierCommand(owner, []string{"pve-tier", "0"}); !strings.HasSuffix(got, "|2") {
		t.Fatalf("live tier edit was accepted: %s", got)
	}
	if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveDisconnected); err != nil {
		t.Fatal(err)
	}
	// Do not touch pets first: the tier command itself must repair the cached
	// projection once the World proves the player has really left.
	if got := server.executeAdventureTierCommand(owner, []string{"pve-tier", "0"}); !strings.HasSuffix(got, "|1") {
		t.Fatalf("tier edit remained blocked after departure: %s", got)
	}
	if owner.CurrentGameID != 0 {
		t.Fatalf("stale tier projection survived: %d", owner.CurrentGameID)
	}
	if server.accountContestActive(owner.UIN) {
		t.Fatal("orphan contest still active after departure")
	}
}

func TestContestRecoveryPublishedReplayGuard(t *testing.T) {
	root := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	if contestReplayFileExists(root, id) {
		t.Fatal("absent replay reported present")
	}
	if err := os.WriteFile(filepath.Join(root, id+".qcr"), []byte("published"), 0600); err != nil {
		t.Fatal(err)
	}
	if !contestReplayFileExists(root, id) {
		t.Fatal("published replay not detected")
	}
	if contestReplayFileExists("", id) || contestReplayFileExists(root, "") {
		t.Fatal("empty path accepted")
	}
}

func TestContestRecoveryProjectionIdentityAndAuxiliary(t *testing.T) {
	server, owner, _ := contestRecoveryParty(t)

	// A continuation copy of a live projection must survive; it will be
	// promoted to the same account and still needs to route the game.
	continuation := &connectionSession{UIN: owner.UIN, Profile: owner.Profile, RoomID: owner.RoomID,
		CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
	continuation.liveUIN.Store(owner.UIN)
	continuation.mu.Lock()
	cleared := server.reconcileContestSessionProjection(continuation)
	continuation.mu.Unlock()
	if cleared || continuation.CurrentGameID != 99 {
		t.Fatalf("live continuation projection cleared: %+v", continuation)
	}

	// A stale cached room number must not cause the exact live game to be
	// dropped: the World still owns this game ID for the same identity.
	staleRoom := &connectionSession{UIN: owner.UIN, Profile: owner.Profile, RoomID: 0,
		CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
	staleRoom.liveUIN.Store(owner.UIN)
	staleRoom.mu.Lock()
	cleared = server.reconcileContestSessionProjection(staleRoom)
	staleRoom.mu.Unlock()
	if cleared || staleRoom.CurrentGameID != 99 {
		t.Fatalf("live game dropped with stale room number: %+v", staleRoom)
	}

	// Auxiliary shop sockets never own the room/match projection.
	auxiliary := &connectionSession{UIN: owner.UIN, Profile: owner.Profile, auxiliary: true,
		CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
	auxiliary.mu.Lock()
	cleared = server.reconcileContestSessionProjection(auxiliary)
	auxiliary.mu.Unlock()
	if cleared || auxiliary.CurrentGameID != 99 {
		t.Fatalf("auxiliary projection changed: %+v", auxiliary)
	}
	if err := server.requirePetMutationContext(auxiliary); !errors.Is(err, errPetMutationContext) ||
		!strings.Contains(err.Error(), "auxiliary") {
		t.Fatalf("auxiliary diagnostic = %v", err)
	}
}

func TestContestRecoveryHealsStaleSessionProjection(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	session := &connectionSession{UIN: 2, Profile: profile,
		CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
	session.liveUIN.Store(2)
	// No World membership and no pending start: the cached game is a stale
	// projection from a previous connection.
	session.mu.Lock()
	cleared := server.reconcileContestSessionProjection(session)
	session.mu.Unlock()
	if !cleared || session.CurrentGameID != 0 || session.CurrentStageGameID != 0 || session.CurrentMapID != 0 {
		t.Fatalf("stale projection not cleared: %+v", session)
	}
	// The pet guard must both clear it and allow the idle lobby mutation.
	session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 99, 99, 1649
	if err := server.requirePetMutationContext(session); err != nil {
		t.Fatalf("idle account still locked: %v", err)
	}
	if session.CurrentGameID != 0 {
		t.Fatalf("pet guard left game projection %d", session.CurrentGameID)
	}
}

func TestContestRecoveryProjectionKeepsPrecreatedStart(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	session := &connectionSession{UIN: 2, Profile: profile, RoomID: 63,
		CurrentGameID: 99, CurrentStageGameID: 99, CurrentMapID: 1649}
	session.liveUIN.Store(2)
	server.matchStarts.Store(uint32(99), &matchStartDelivery{roomID: 63, gameID: 99})
	session.mu.Lock()
	cleared := server.reconcileContestSessionProjection(session)
	session.mu.Unlock()
	if cleared || session.CurrentGameID != 99 {
		t.Fatalf("pre-created start projection cleared: %+v", session)
	}
}
