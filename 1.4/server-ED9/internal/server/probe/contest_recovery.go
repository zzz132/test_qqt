package probe

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"qqtang/internal/game/contests"
	roomstate "qqtang/internal/game/room"
)

// A contestRuntime is process memory. The durable contest_runs row and the
// application World remainder are the authorities. A process that stayed up
// across a maintenance/restart boundary can therefore hold a run that is no
// longer playing: the account remains blocked from pets, items and tier
// selection even though the row is already interrupted/finished.
//
// Recovery is deliberately conservative:
//   - a live World scene always wins and is never finalized here;
//   - a member still standing in the run's own preparation room is treated as
//     a pre-created/new contest and is not called an orphan;
//   - terminal durable rows only detach the stale memory projection;
//   - a genuinely orphaned row that is still running goes through the normal
//     finishContest(quit) path, retaining the attempt and recording ledger.
//
// The global contestMu is never held across store IO. The only locks held
// across that boundary are the short per-run mutex and the existing World read
// lock; contestMu is used only for short map snapshots.

type contestRecoveryScene uint8

const (
	// The World could not prove either way. Never release a guard on this.
	contestRecoverySceneUnknown contestRecoveryScene = iota
	// No membership, or the account moved to a different non-playing room.
	contestRecoverySceneNoMember
	// The account is in the run's room, but no game has been committed yet.
	contestRecoveryScenePreparing
	// The run's exact game ID is the authoritative active game.
	contestRecoverySceneLive
	// The room has another active game (or an inconsistent projection).
	contestRecoverySceneOtherGame
)

func (server *Server) contestRuntimeScene(uin uint32, roomID uint16, gameID uint32) contestRecoveryScene {
	if server == nil || uin == 0 || roomID == 0 || gameID == 0 {
		return contestRecoverySceneNoMember
	}
	world := server.worldState()
	if world == nil {
		return contestRecoverySceneUnknown
	}
	member, snapshot, present := world.PlayerRoom(uin)
	if !present {
		return contestRecoverySceneNoMember
	}
	// Any authoritative active/settling room is a real scene, even when the
	// runtime belongs to an older room. Do not treat a different room as proof
	// that the account is idle.
	if snapshot.Phase == roomstate.PhaseInMatch || snapshot.Phase == roomstate.PhaseSettling {
		if member.RoomID == roomID && snapshot.ActiveGameID == gameID {
			return contestRecoverySceneLive
		}
		return contestRecoverySceneOtherGame
	}
	if member.RoomID != roomID {
		// A different room is only proof of idleness when it is explicitly
		// preparing without a committed game. Any other phase/active value is
		// inconsistent and must stay closed.
		if snapshot.Phase == roomstate.PhasePreparing && snapshot.ActiveGameID == 0 {
			return contestRecoverySceneNoMember
		}
		return contestRecoverySceneOtherGame
	}
	if snapshot.Phase == roomstate.PhasePreparing && snapshot.ActiveGameID == 0 {
		return contestRecoveryScenePreparing
	}
	// An unknown phase, or preparing with a committed game, is an inconsistent
	// projection rather than proof of idleness.
	return contestRecoverySceneOtherGame
}

// A delivery in matchStarts is the pre-created start window. Its presence is
// enough to avoid treating a preparation projection as stale; the gate fields
// are owned by the room actor and must not be inspected from this path.
func (server *Server) contestRuntimeStartPending(gameID uint32, roomID uint16) bool {
	if server == nil || gameID == 0 {
		return false
	}
	value, pending := server.matchStarts.Load(gameID)
	if !pending {
		return false
	}
	start, ok := value.(*matchStartDelivery)
	if !ok || start == nil {
		return false
	}
	return roomID == 0 || start.roomID == roomID
}

func (server *Server) contestRuntimeSnapshotForAccount(uin uint32) []*contestRuntime {
	if server == nil || uin == 0 {
		return nil
	}
	server.contestMu.Lock()
	runs := make([]*contestRuntime, 0, 1)
	for _, run := range server.contestRuns {
		if run != nil && run.uin == uin {
			runs = append(runs, run)
		}
	}
	server.contestMu.Unlock()
	return runs
}

// reconcileContestRuntimeForAccount is called from the existing account
// guards and from departure/login lifecycle edges. It is safe to call when
// there is no run; it performs no store IO in that case.
func (server *Server) reconcileContestRuntimeForAccount(uin uint32) {
	for _, run := range server.contestRuntimeSnapshotForAccount(uin) {
		server.reconcileContestRuntime(run)
	}
}

func (server *Server) reconcileContestRuntime(run *contestRuntime) {
	if server == nil || run == nil || server.playerStore == nil {
		return
	}
	run.mu.Lock()
	if run.finished || !run.finishingAt.IsZero() || run.finishSnapshot != nil {
		run.mu.Unlock()
		return
	}
	id, uin, gameID, roomID := run.id, run.uin, run.gameID, run.roomID
	run.mu.Unlock()

	// Never call the store or finish a run while the World still owns a real
	// scene. This includes another room's active game: the account is not
	// idle just because the old runtime's room number is gone.
	scene := server.contestRuntimeScene(uin, roomID, gameID)
	if scene != contestRecoverySceneNoMember && scene != contestRecoveryScenePreparing {
		return
	}

	persisted, err := server.playerStore.ContestResult(context.Background(), id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			server.logContestRecovery("warn", "contest_runtime_reconcile_failed", run, scene,
				"durable_run_missing", err)
			return
		}
		server.logContestRecovery("warn", "contest_runtime_reconcile_failed", run, scene,
			"durable_run_unreadable", err)
		return
	}
	if persisted.ID != id || persisted.UIN != uin {
		server.logContestRecovery("error", "contest_runtime_reconcile_failed", run, scene,
			"durable_identity_mismatch", fmt.Errorf("stored id=%q uin=%d", persisted.ID, persisted.UIN))
		return
	}

	// Re-confirm the authoritative scene after the durable read. A match or a
	// pre-created start can commit while SQLite is reading. The runtime map is
	// keyed by this exact game ID and a new start allocates a fresh ID, so this
	// re-check prevents acting on the old run while a new scene is live; it
	// does not hold contestMu across store IO.
	scene = server.contestRuntimeScene(uin, roomID, gameID)
	switch contestRecoveryPostReadDecision(scene,
		server.contestRuntimeStartPending(gameID, roomID),
		contestRuntimeFinalizerOwns(run), persisted.Finished()) {
	case contestRecoveryStopSceneChanged:
		server.logContestRecovery("info", "contest_runtime_reconcile_skipped", run, scene,
			"scene_changed_after_durable_read", nil)
		return
	case contestRecoveryStopStartPending:
		server.logContestRecovery("warn", "contest_runtime_reconcile_skipped", run, scene,
			"start_delivery_pending", nil)
		return
	case contestRecoveryStopFinalizerOwns:
		// A finalizer that already froze/started this run owns the archive and
		// the memory deletion. Re-check it after the durable read so a finalizer
		// that began during the read is not raced by adoption or a second finish.
		server.logContestRecovery("info", "contest_runtime_reconcile_skipped", run, scene,
			"finalizer_owns_finish", nil)
		return
	case contestRecoveryAdoptFinished:
		// The same run ID and account reached a terminal durable state. If no
		// World scene is active, detach the stale memory projection. This does
		// not write the durable row again and therefore cannot roll back an
		// interrupted/finished result written by another maintenance path.
		if server.adoptFinishedContestRuntime(run, persisted) {
			server.logContestRecovery("info", "contest_runtime_reconciled", run, scene,
				"durable_"+persisted.Status, nil)
		}
		return
	case contestRecoveryKeepPreparing:
		// A member standing in the run's own preparation room is not an orphan.
		// It can be a room number reused by a newly prepared contest, or the
		// post-match preparation phase before departure/login lifecycle finishes
		// this run. Leave the decision to that lifecycle instead of guessing.
		return
	}

	// Truly orphaned process state: the account has no World membership for
	// this run, the durable row is still running, and no start/finish path is
	// pending. Use the formal lifecycle so attempts, recording and reward
	// accounting remain the same as a normal quit.
	//
	// The map holds one pointer per game ID. Refuse to finish if this exact run
	// was already replaced (for example by a new start reusing the key) so a
	// newer run can never be finalized through an older snapshot.
	if server.contest(gameID) != run {
		return
	}
	server.finishContest(gameID, "quit")
	server.logContestRecovery("warn", "contest_runtime_orphan_finished", run, scene,
		"formal_quit_queued", nil)
}

// contestRuntimeFinalizerOwns reports whether finalizeContestAt already owns
// this runtime. Callers re-check it after durable IO; the per-run lock is only
// held for the field read and never across store IO.
func contestRuntimeFinalizerOwns(run *contestRuntime) bool {
	if run == nil {
		return false
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	return run.finished || !run.finishingAt.IsZero() || run.finishSnapshot != nil
}

// contestRecoveryPostReadAction is the pure decision taken after the durable
// read. It is split from reconcileContestRuntime so tests can deterministically
// prove the read-window gates (a new scene, a pending pre-created start, or a
// finalizer taking ownership) without a mutable package-level hook or a
// test-only production path.
type contestRecoveryPostReadAction uint8

const (
	contestRecoveryStopSceneChanged contestRecoveryPostReadAction = iota
	contestRecoveryStopStartPending
	contestRecoveryStopFinalizerOwns
	contestRecoveryAdoptFinished
	contestRecoveryKeepPreparing
	contestRecoveryFinishOrphan
)

// contestRecoveryPostReadDecision keeps the original fail-closed ordering: any
// real scene beats every other signal, then a pending start, then a finalizer
// that may have begun during the read. Only after those gates may a terminal
// durable row be adopted, a preparing member be left alone, or an orphan be
// finished through the formal quit lifecycle.
func contestRecoveryPostReadDecision(scene contestRecoveryScene, startPending, finalizerOwns, durableFinished bool) contestRecoveryPostReadAction {
	if scene != contestRecoverySceneNoMember && scene != contestRecoveryScenePreparing {
		return contestRecoveryStopSceneChanged
	}
	if startPending {
		return contestRecoveryStopStartPending
	}
	if finalizerOwns {
		return contestRecoveryStopFinalizerOwns
	}
	if durableFinished {
		return contestRecoveryAdoptFinished
	}
	if scene == contestRecoveryScenePreparing {
		return contestRecoveryKeepPreparing
	}
	return contestRecoveryFinishOrphan
}

// adoptFinishedContestRuntime mirrors the memory side of finalizeContest for a
// row that was already finalized outside this process. It intentionally does
// not call FinishContest again and does not emit a duplicate END receipt.
func (server *Server) adoptFinishedContestRuntime(run *contestRuntime, persisted contests.Result) bool {
	run.mu.Lock()
	if run.finished || !run.finishingAt.IsZero() || run.finishSnapshot != nil ||
		run.id != persisted.ID || run.uin != persisted.UIN {
		run.mu.Unlock()
		return false
	}
	// finalizeContest seals both archives under this same mutex. Reuse that
	// boundary so a late capture/journal cannot append after the row closed.
	elapsed := uint32(0)
	if run.battle != nil {
		elapsed = run.elapsed()
	}
	recordingMS := run.recordingElapsed()
	archiveRoot := server.playerStore.ContestArchiveRoot()
	// A durable row may have been finalized by another process that already
	// published the replay. Never let this stale stream rename over it. If the
	// final file exists, leave this process's .partial handle alone rather than
	// overwrite a legitimate asset.
	if run.serverData != nil && !contestReplayFileExists(contests.ServerDataRoot(archiveRoot), run.id) {
		if run.battle != nil {
			_, _, _ = server.closeContestServerData(run, persisted.Status, elapsed, recordingMS)
		} else {
			_, _, _ = run.serverData.Close(recordingMS, contests.ServerDataEnd{}, contests.ServerDataState{})
		}
	}
	if run.archive != nil && !contestReplayFileExists(archiveRoot, run.id) {
		_, _ = run.archive.Close(recordingMS)
	}
	run.result = persisted
	run.finished = true
	run.finishStatus = persisted.Status
	run.publishScreenStateLocked()
	gameID := run.gameID
	run.mu.Unlock()

	// A concurrent finalizer may already have removed this exact pointer.
	server.contestMu.Lock()
	if server.contestRuns[gameID] == run {
		delete(server.contestRuns, gameID)
	}
	server.contestMu.Unlock()
	return true
}

// reconcileContestSessionProjection clears only the connection's cached match
// projection. The caller must own session.mu (the dispatcher, login
// continuation, or departure path does). Room Ready and World state are never
// modified here.
//
// Clearing is fail-closed and requires authoritative proof of idleness:
//   - no World membership at all (and no pending start delivery); or
//   - PhasePreparing with ActiveGameID 0 while the World membership carries
//     this session's exact PlayerID and SectionID.
//
// Any InMatch/Settling scene, an unknown phase, preparing with a committed
// game, an identity/section mismatch, or a different cached game keeps the
// projection. CurrentGameID-only gates must remain closed while a real scene
// exists; a later login/start projection may replace the cached ID.
func (server *Server) reconcileContestSessionProjection(session *connectionSession) bool {
	if server == nil || session == nil || session.UIN == 0 || session.auxiliary {
		return false
	}
	gameID := session.CurrentGameID
	if gameID == 0 {
		return false
	}
	// A start is still being delivered. This is the pre-created/world-preparing
	// window: the session legitimately projects a game ID before the native
	// scene has consumed its start packet.
	if server.contestRuntimeStartPending(gameID, session.RoomID) {
		return false
	}
	world := server.worldState()
	if world == nil {
		return false
	}
	member, snapshot, present := world.PlayerRoom(session.UIN)
	if present {
		// The cached PlayerID/section must belong to this exact World
		// membership. A stale profile or another connection's identity is not
		// proof that this session is idle.
		if member.PlayerID != session.Profile.PlayerID || member.SectionID != session.Profile.SectionID {
			return false
		}
		// Keep the projection for any real match phase, even when the active
		// game ID differs from the cached one. This covers a login continuation
		// that reconnects while the World already owns a newer game.
		if snapshot.Phase == roomstate.PhaseInMatch || snapshot.Phase == roomstate.PhaseSettling {
			return false
		}
		// Only an explicit preparing room with no committed game proves
		// idleness. An unknown phase or preparing+active is inconsistent and
		// must stay closed.
		if snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
			return false
		}
	}
	previous := session.CurrentGameID
	session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID = 0, 0, 0
	if server.logWriter != nil {
		server.log(logEvent{Level: "info", Event: "contest_session_projection_cleared",
			AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(session.RoomID),
			GameID: previous, Result: "world_proved_idle"})
	}
	return true
}

func contestReplayFileExists(root, id string) bool {
	if root == "" || id == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(root, id+".qcr"))
	return err == nil
}

func (server *Server) logContestRecovery(level, event string, run *contestRuntime, scene contestRecoveryScene, result string, err error) {
	if server == nil || server.logWriter == nil || run == nil {
		return
	}
	log := logEvent{Level: level, Event: event, AccountID: fmt.Sprint(run.uin), RoomID: fmt.Sprint(run.roomID),
		GameID: run.gameID, Result: fmt.Sprintf("%s_scene_%d", result, scene)}
	if err != nil {
		log.ErrorContext = err.Error()
	}
	server.log(log)
}
