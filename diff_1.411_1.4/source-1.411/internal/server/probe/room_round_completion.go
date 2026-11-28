package probe

import (
	"fmt"
	"sync/atomic"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// A real ordered delivery owns at most one retry timer, with a fixed budget.
// The flag is independent of socket success: it only keeps that read loop open
// while an uncommitted terminal result waits for its atomic database write.
type roomCompletionRetry struct {
	deadline time.Time
	failures atomic.Uint32
	queued   atomic.Bool
	deferred atomic.Bool
	// onExhausted runs once after the bounded budget is spent. Room result
	// retries use it to probe the durable outcome instead of silently leaving
	// the room in PhaseSettling with an unknown write.
	onExhausted func()
	exhausted   atomic.Bool
}

func (server *Server) retryCompletedRoomGameOver(delivery tcpSequenceDelivery, notification []byte, result string, cause error) {
	server.retryRoomRewardWrite(delivery.settlementRetry, delivery.connectionID, cause, func() {
		server.deliverCompletedRoomGameOver(delivery, notification, result)
	})
}

func (server *Server) retryRoomRewardWrite(retry *roomCompletionRetry, connectionID string, cause error, attempt func()) {
	if retry == nil || !retryableRoomRewardWrite(cause) {
		return
	}
	// A failed atomic commit is not a broken socket, even when its retry
	// scheduling budget has expired. Retain the connection and uncommitted
	// room; the flag must not depend on whether another timer can be armed.
	retry.deferred.Store(true)
	if !retry.queued.CompareAndSwap(false, true) {
		return
	}
	failures := retry.failures.Add(1)
	if failures >= roomSettlementRetryAttempts || !time.Now().Before(retry.deadline) {
		server.exhaustRoomRewardWrite(retry, connectionID, cause)
		return // Retain the uncommitted room/game.
	}
	server.runAfter(roomSettlementRetryDelay(failures), func() {
		retry.queued.Store(false)
		// This bounds new attempts, not the duration of a database operation
		// or an already queued room-actor turn. A timer that fires after the
		// deadline is exhausted too: silently dropping it would leave the room
		// claimed with no convergence path, even though fewer than the maximum
		// attempts ran.
		if !time.Now().Before(retry.deadline) {
			server.exhaustRoomRewardWrite(retry, connectionID, cause)
			return
		}
		attempt()
	})
}

// exhaustRoomRewardWrite is the single exhaustion funnel for synchronously
// retried room reward writes. It runs only after the previous attempt (and its
// database call) returned, never while a transaction is still in flight.
func (server *Server) exhaustRoomRewardWrite(retry *roomCompletionRetry, connectionID string, cause error) {
	if retry == nil {
		return
	}
	retry.queued.Store(false)
	server.log(logEvent{Level: "error", Event: "room_settlement_retry_exhausted", ConnectionID: connectionID, ErrorContext: cause.Error()})
	// Never emit a success frame. The callback only observes the durable
	// outcome of the attempt that has already returned.
	if hook := retry.onExhausted; hook != nil && retry.exhausted.CompareAndSwap(false, true) {
		hook()
	}
}

// roomActorCompletion captures a conclusion once. Retries must not call
// ConcludeTimeout, FinalizePendingVictory, or a departing player's individual
// settlement again. Every attempt runs in the original room actor, but the
// backoff and all socket writes run outside it.
type roomActorCompletion struct {
	roomID      uint16
	gameID      uint32
	room        *roomstate.State
	competitive *competitiveRoomSettlementCommit
	adventure   *adventureRoomSettlementCommit
	recipients  []roomSettlementRecipient
	result      string
	watchers    bool
	retry       roomCompletionRetry
	// settlementOwner is created once per conclusion. Internal retries keep it,
	// so they reuse the same room claim instead of refreshing the budget.
	settlementOwner string
}

func cloneRoomGameOver(data game.GameOverData) game.GameOverData {
	data.Results = append([]game.GameResultData(nil), data.Results...)
	for i := range data.Results {
		data.Results[i].Fields = append([]game.GameResultField(nil), data.Results[i].Fields...)
	}
	return data
}

// completeRoomResultOnRoomActor is ONLY for callers already in that actor.
// Departure callers still hold the departed session's mutex, but its room
// projection has already been cleared. Select only retained live members;
// never use that departed connection as an actor fallback.
func (server *Server) completeRoomResultOnRoomActor(roomID uint16, gameID uint32, competitive *competitiveRoomSettlementCommit, adventure *adventureRoomSettlementCommit, result string, watchers bool) error {
	if server.asyncCompetitiveCompletion(competitive) {
		retry := &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
		retry.onExhausted = func() {
			// Admission failures never opened a database transaction. Falling
			// back to the synchronous transaction converges the room without a
			// new owner or a refreshed retry budget.
			server.runAfter(0, func() { server.completeSettlementWithoutWorker(roomID, *competitive, result, watchers) })
		}
		return server.startCompetitiveCompletionWithRetryOnRoomActor(roomID, *competitive, result, watchers, retry)
	}
	state, exists := server.worldState().Room(roomID)
	if !exists || state.Snapshot().ActiveGameID != gameID {
		return nil
	}
	pending := &roomActorCompletion{roomID: roomID, gameID: gameID, room: state, result: result, watchers: watchers,
		retry: roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}}
	pending.settlementOwner = server.newRoomSettlementOwner(roomID, gameID)
	if competitive != nil {
		copy := *competitive
		copy.GameOver = cloneRoomGameOver(copy.GameOver)
		copy.SettlementOwner = pending.settlementOwner
		copy.Recipients = &pending.recipients
		pending.competitive = &copy
	} else if adventure != nil {
		copy := *adventure
		copy.GameOver = cloneRoomGameOver(copy.GameOver)
		copy.SettlementOwner = pending.settlementOwner
		copy.Recipients = &pending.recipients
		pending.adventure = &copy
	} else {
		return fmt.Errorf("room result has no settlement")
	}
	pending.retry.onExhausted = func() {
		recipients := append([]roomSettlementRecipient(nil), pending.recipients...)
		if len(recipients) == 0 {
			// No transaction can have started before recipient capture.
			server.log(logEvent{Level: "error", Event: "room_settlement_exhausted_without_recipients", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "writes_stay_closed"})
			return
		}
		plan := server.roomResultReconcilePlan(roomID, gameID, pending.settlementOwner, recipients, pending.competitive, pending.adventure, pending.watchers, "")
		server.reconcileExhaustedRoomSettlement(plan)
	}
	return server.completeCapturedRoomResultOnRoomActor(pending)
}

// completeSettlementWithoutWorker is the admission-exhaustion fallback for a
// game whose async worker never ran. It builds the same captured room-actor
// plan (original owner, frozen recipients, bounded retry and receipt
// reconciliation) instead of calling the bare synchronous settlement, so a
// fallback write carries the same credential and failure recovery.
func (server *Server) completeSettlementWithoutWorker(roomID uint16, commit competitiveRoomSettlementCommit, result string, watchers bool) {
	if commit.Battle == nil {
		return
	}
	gameID := commit.Battle.GameID()
	if gameID == 0 {
		return
	}
	var pending *roomActorCompletion
	err := runRoomActor(server, roomID, "competitive-settlement-worker-fallback", func() error {
		state, exists := server.worldState().Room(roomID)
		if !exists || state.Snapshot().ActiveGameID != gameID {
			return nil
		}
		if registered, lookupErr := server.competitiveBattle(gameID); lookupErr != nil || registered != commit.Battle {
			return nil
		}
		members := server.liveRoomMatchSessions(roomID, gameID)
		if len(members) == 0 {
			server.log(logEvent{Level: "error", Event: "competitive_settlement_no_live_sessions", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "room_retained_for_members"})
			return nil
		}
		pending = &roomActorCompletion{roomID: roomID, gameID: gameID, room: state, result: result, watchers: watchers,
			retry: roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}}
		pending.settlementOwner = commit.SettlementOwner
		if pending.settlementOwner == "" {
			pending.settlementOwner = server.newRoomSettlementOwner(roomID, gameID)
		}
		copy := commit
		copy.GameOver = cloneRoomGameOver(copy.GameOver)
		copy.SettlementOwner = pending.settlementOwner
		copy.Recipients = &pending.recipients
		pending.competitive = &copy
		pending.retry.onExhausted = func() {
			recipients := append([]roomSettlementRecipient(nil), pending.recipients...)
			if len(recipients) == 0 {
				server.log(logEvent{Level: "error", Event: "room_settlement_exhausted_without_recipients", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "writes_stay_closed"})
				return
			}
			plan := server.roomResultReconcilePlan(roomID, gameID, pending.settlementOwner, recipients, pending.competitive, nil, pending.watchers, "")
			server.reconcileExhaustedRoomSettlement(plan)
		}
		return server.completeCapturedRoomResultOnRoomActor(pending)
	})
	if err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_settlement_worker_fallback_failed", RoomID: fmt.Sprint(roomID), GameID: gameID, ErrorContext: err.Error()})
	}
}

func (server *Server) completeCapturedRoomResultOnRoomActor(pending *roomActorCompletion) error {
	state, exists := server.worldState().Room(pending.roomID)
	if !exists || state != pending.room {
		return server.convergeCapturedRoomCompletion(pending, "captured_room_replaced_or_closed")
	}
	snapshot := state.Snapshot()
	if snapshot.ActiveGameID != pending.gameID || (snapshot.Phase != roomstate.PhaseInMatch && snapshot.Phase != roomstate.PhaseSettling) {
		return server.convergeCapturedRoomCompletion(pending, "captured_game_no_longer_settling")
	}
	if pending.retry.failures.Load() != 0 && !time.Now().Before(pending.retry.deadline) {
		return server.convergeCapturedRoomCompletion(pending, "captured_retry_deadline_spent")
	}
	if commit := pending.competitive; commit != nil {
		registered, err := server.competitiveBattle(pending.gameID)
		if err != nil || registered != commit.Battle {
			return server.convergeCapturedRoomCompletion(pending, "captured_competitive_battle_replaced")
		}
	} else {
		registered, err := server.adventureBattle(pending.gameID)
		if err != nil || registered != pending.adventure.Battle {
			return server.convergeCapturedRoomCompletion(pending, "captured_adventure_battle_replaced")
		}
	}
	members := server.liveRoomMatchSessions(pending.roomID, pending.gameID)
	if len(members) == 0 {
		return server.convergeCapturedRoomCompletion(pending, "captured_room_has_no_live_members")
	}
	candidates := append([]*connectionSession(nil), members...)
	if pending.watchers {
		server.liveMu.RLock()
		for _, session := range server.liveSessions {
			if session.spectatingRoomID.Load() == uint32(pending.roomID) && session.liveRoomID.Load() != uint32(pending.roomID) {
				candidates = append(candidates, session)
			}
		}
		server.liveMu.RUnlock()
	}
	var display game.GameOverData
	if commit := pending.competitive; commit != nil {
		display = cloneRoomGameOver(commit.GameOver)
	} else {
		display = server.adventureRewardDisplay(cloneRoomGameOver(pending.adventure.GameOver), pending.adventure.Battle)
	}
	packets := make([]completedRoomRecipient, 0, len(candidates))
	for _, session := range candidates {
		if session.liveUIN.Load() == 0 || session.transportClosed.Load() {
			continue
		}
		template := session.packetTemplate()
		if len(template) == 0 {
			continue // A missing template cannot suppress actual persistence.
		}
		packet, err := game.BuildLocalGameOverPushForRecipient(template, pending.roomID, server.nextGameDataSequence(), display)
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "completed_room_game_over_encode_failed", ConnectionID: session.connectionID, RoomID: fmt.Sprint(pending.roomID), ErrorContext: err.Error()})
			continue
		}
		packets = append(packets, completedRoomRecipient{session: session, uin: session.liveUIN.Load(),
			playerID: session.livePlayerID.Load(), roomID: session.liveRoomID.Load(), roomEpoch: session.udpRendezvousRoomEpoch.Load(),
			watchRoom: session.spectatingRoomID.Load(), packet: packet})
	}
	actor := members[0]
	var refreshes []preparedCompetitiveRoomSettlement
	var err error
	if commit := pending.competitive; commit != nil {
		copy := *commit
		copy.GameOver = cloneRoomGameOver(copy.GameOver)
		copy.deferredRefreshes = &refreshes
		err = server.completeCompetitiveRoomMatchOnRoomActor(actor, actor.connectionID, copy)
	} else {
		copy := *pending.adventure
		copy.GameOver = cloneRoomGameOver(copy.GameOver)
		err = server.completeAdventureRoomMatchOnRoomActor(actor, actor.connectionID, copy)
	}
	if err != nil {
		server.retryRoomRewardWrite(&pending.retry, actor.connectionID, err, func() {
			if retryErr := runRoomActor(server, pending.roomID, "room-result-persistence-retry", func() error {
				return server.completeCapturedRoomResultOnRoomActor(pending)
			}); retryErr != nil {
				server.log(logEvent{Level: "error", Event: "room_result_retry_failed", RoomID: fmt.Sprint(pending.roomID), ErrorContext: retryErr.Error()})
			}
		})
		return err
	}
	if commit := pending.competitive; commit != nil {
		display = committedCompetitiveDisplay(commit.GameOver, commit.Battle)
		for i := range packets {
			packets[i].packet, err = game.BuildLocalGameOverPushForRecipient(packets[i].packet, pending.roomID, server.nextGameDataSequence(), display)
			if err != nil {
				return err
			}
		}
	}
	for _, recipient := range packets {
		if recipient.current() {
			session := recipient.session
			server.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress, recipient.packet, pending.result, recipient.current)
		}
	}
	server.publishCompetitiveSettlementRefreshes(refreshes, pending.roomID, pending.gameID)
	return nil
}

// convergeCapturedRoomCompletion is entered when a captured continuation can
// no longer reach its original room/battle. It never touches a replacement
// room, game or battle. Nothing is proven, so a frozen recipient set goes
// through the durable receipt probe (finalize-only when paid, deny when proven
// unpaid, Unresolved when unknown). Only a continuation with no frozen
// recipient provably never started a transaction and is closed here.
func (server *Server) convergeCapturedRoomCompletion(pending *roomActorCompletion, reason string) error {
	recipients := append([]roomSettlementRecipient(nil), pending.recipients...)
	if len(recipients) == 0 {
		if lease, err := server.beginRoomSettlementWrite(pending.gameID, pending.settlementOwner, server.currentSettlementRoom(pending.roomID)); err == nil {
			lease.Abandon(server.currentSettlementRoom(pending.roomID), reason)
		}
		server.log(logEvent{Level: "error", Event: "room_settlement_attempt_closed_without_write", RoomID: fmt.Sprint(pending.roomID), GameID: pending.gameID, Result: reason})
		return server.retireAbandonedRoomResultOnRoomActor(pending)
	}
	plan := server.roomResultReconcilePlan(pending.roomID, pending.gameID, pending.settlementOwner, recipients, pending.competitive, pending.adventure, pending.watchers, "")
	server.reconcileExhaustedRoomSettlement(plan)
	return nil
}

// Only authoritative departure/destruction can retire an abandoned result.
// A missing live socket is not proof that a room's actual members have left.
// This runs in the original room actor; a replaced registration is never
// removed, and no room transition, reward, or GAME_OVER is fabricated here.
func (server *Server) retireAbandonedRoomResultOnRoomActor(pending *roomActorCompletion) error {
	if current, exists := server.worldState().Room(pending.roomID); exists && current == pending.room && len(current.Snapshot().Members) != 0 {
		return nil
	}
	if pending.retry.failures.Load() != 0 && !time.Now().Before(pending.retry.deadline) {
		return nil
	}
	if commit := pending.competitive; commit != nil {
		if registered, err := server.competitiveBattle(pending.gameID); err == nil && registered == commit.Battle {
			server.removeCompetitiveBattle(pending.gameID)
		}
	} else if registered, err := server.adventureBattle(pending.gameID); err == nil && registered == pending.adventure.Battle {
		if err := server.removeAdventureBattleIfCurrent(pending.gameID, pending.adventure.Battle); err != nil {
			cause := &roomRewardPersistenceError{err}
			server.retryRoomRewardWrite(&pending.retry, "", cause, func() {
				if retryErr := runRoomActor(server, pending.roomID, "abandoned-room-ledger-retry", func() error {
					return server.retireAbandonedRoomResultOnRoomActor(pending)
				}); retryErr != nil {
					server.log(logEvent{Level: "error", Event: "abandoned_room_settlement_retry_failed", RoomID: fmt.Sprint(pending.roomID), ErrorContext: retryErr.Error()})
				}
			})
			return cause
		}
	}
	return nil
}

// A terminal notification belongs to the room/game captured by dispatch, not
// to whichever room its producing connection may occupy after socket I/O.
// Encode each recipient before settlement clears the session game projection.
type completedRoomRecipient struct {
	extraCurrent func() bool
	session      *connectionSession
	uin          uint32
	playerID     uint32
	roomID       uint32
	roomEpoch    uint64
	watchRoom    uint32
	packet       []byte
}

func (recipient completedRoomRecipient) current() bool {
	if recipient.extraCurrent != nil && !recipient.extraCurrent() {
		return false
	}
	session := recipient.session
	if session.transportClosed.Load() || session.moderationKicked.Load() || session.liveUIN.Load() != recipient.uin ||
		session.livePlayerID.Load() != recipient.playerID ||
		session.udpRendezvousRoomEpoch.Load() != recipient.roomEpoch {
		return false
	}
	if recipient.watchRoom != 0 {
		// Ordinary room-finalization can close the watch route itself. This
		// already-authorized terminal packet still closes that same view.
		watchRoom := session.spectatingRoomID.Load()
		return session.liveRoomID.Load() == recipient.roomID && (watchRoom == 0 || watchRoom == recipient.watchRoom)
	}
	return session.liveRoomID.Load() == recipient.roomID
}

// deliverCompletedRoomGameOver commits settlement and publishes the matching
// terminal frames in ONE room-actor turn. Thus the first observable GAME_OVER
// is never followed by an old FinishSettlement that erases a new READY.
// The socket writer never waits while this room actor is held: enqueue only.
// handled=false preserves older internal single-player delivery fixtures.
func (server *Server) deliverCompletedRoomGameOver(delivery tcpSequenceDelivery, notification []byte, result string) (handled, delivered bool) {
	if !competitiveGameOverNotification(notification) {
		return false, false
	}
	roomID, gameID := delivery.completionRoomID, uint32(0)
	if commit := delivery.competitiveRoomSettlement; delivery.completeCompetitive && commit != nil && commit.Battle != nil {
		gameID = commit.Battle.GameID()
		if roomID == 0 {
			roomID = commit.RoomID
		}
	} else if commit := delivery.adventureRoomSettlement; delivery.completeAdventure && commit != nil && commit.Battle != nil {
		gameID = delivery.completionGameID
	}
	if roomID == 0 || gameID == 0 {
		return false, false
	}
	// Capture one owner token before any retry can re-enter this delivery. The
	// ordered-delivery retry reuses the same token, so it keeps its claim;
	// another GAME_OVER for the same game presents a different token.
	if commit := delivery.competitiveRoomSettlement; delivery.completeCompetitive && commit != nil && commit.SettlementOwner == "" {
		commit.SettlementOwner = server.newRoomSettlementOwner(roomID, gameID)
	}
	if commit := delivery.adventureRoomSettlement; delivery.completeAdventure && commit != nil && commit.SettlementOwner == "" {
		commit.SettlementOwner = server.newRoomSettlementOwner(roomID, gameID)
	}
	if retry := delivery.settlementRetry; retry != nil && retry.onExhausted == nil &&
		!(delivery.completeCompetitive && server.asyncCompetitiveCompletion(delivery.competitiveRoomSettlement)) {
		recipients := &[]roomSettlementRecipient{}
		owner := ""
		var competitive *competitiveRoomSettlementCommit
		var adventure *adventureRoomSettlementCommit
		if commit := delivery.competitiveRoomSettlement; delivery.completeCompetitive && commit != nil {
			if commit.Recipients == nil {
				commit.Recipients = recipients
			}
			owner = commit.SettlementOwner
			competitive = commit
		}
		if commit := delivery.adventureRoomSettlement; delivery.completeAdventure && commit != nil {
			if commit.Recipients == nil {
				commit.Recipients = recipients
			}
			owner = commit.SettlementOwner
			adventure = commit
		}
		if owner != "" {
			retry.onExhausted = func() {
				batch := append([]roomSettlementRecipient(nil), (*recipients)...)
				if len(batch) == 0 {
					// The async admission failed before any recipient was frozen,
					// so no transaction ever started. Converge through the
					// synchronous path with the same owner token.
					if competitive != nil && server.asyncCompetitiveCompletion(competitive) {
						server.runAfter(0, func() { server.completeSettlementWithoutWorker(roomID, *competitive, delivery.followUpResult, false) })
					}
					return
				}
				server.reconcileExhaustedRoomSettlement(server.roomResultReconcilePlan(roomID, gameID, owner, batch, competitive, adventure, false, ""))
			}
		}
	}
	inspection, err := game.InspectLocalPacket(notification)
	if err != nil {
		return true, false
	}
	event, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	if err != nil || event.RoomID != roomID {
		return true, false
	}
	if delivery.completeCompetitive && server.asyncCompetitiveCompletion(delivery.competitiveRoomSettlement) {
		existing := false
		job, err := callRoomActor(server, roomID, "capture-competitive-completion", func() (*competitiveCompletionJob, error) {
			_, existing = server.competitiveCompletions.Load(gameID)
			return server.startCompetitiveCompletionOnRoomActor(roomID, *delivery.competitiveRoomSettlement, result, true)
		})
		if err != nil {
			server.retryCompletedRoomGameOver(delivery, notification, result, err)
			return true, false
		}
		if job == nil {
			return true, true
		}
		<-job.first // Outside the room actor; the final frame still requires COMMIT.
		if job.firstErr != nil {
			if existing {
				<-job.done
				if job.finalErr == nil {
					return true, true
				}
			}
			if delivery.settlementRetry != nil {
				delivery.settlementRetry.deferred.Store(true)
			}
			return true, false
		}
		return true, server.writeTCP(delivery.connection, delivery.connectionID, delivery.local, delivery.remote, nil, "qqt_completed_room_game_over_barrier")
	}
	selfCaptured, selfQueued := false, false
	err = runRoomActor(server, roomID, "complete-before-game-over", func() error {
		state, exists := server.worldState().Room(roomID)
		if !exists || state.Snapshot().ActiveGameID != gameID {
			return nil // A stale completion must not reset a new round.
		}
		if commit := delivery.competitiveRoomSettlement; delivery.completeCompetitive && commit != nil {
			registered, lookupErr := server.competitiveBattle(gameID)
			if lookupErr != nil || registered != commit.Battle {
				return nil
			}
		} else {
			registered, lookupErr := server.adventureBattle(gameID)
			if lookupErr != nil || registered != delivery.adventureRoomSettlement.Battle {
				return nil
			}
		}
		members := server.liveRoomMatchSessions(roomID, gameID)
		if len(members) == 0 {
			return nil
		}
		candidates := append([]*connectionSession(nil), members...)
		server.liveMu.RLock()
		for _, session := range server.liveSessions {
			if session.spectatingRoomID.Load() == uint32(roomID) && session.liveRoomID.Load() != uint32(roomID) {
				candidates = append(candidates, session)
			}
		}
		server.liveMu.RUnlock()
		packets := make([]completedRoomRecipient, 0, len(candidates))
		if retry := delivery.settlementRetry; retry != nil && retry.failures.Load() != 0 {
			// Refresh the table from the original authoritative result, not from
			// a stale pre-failure preview after another account operation.
			var display game.GameOverData
			if delivery.completeCompetitive {
				display = server.competitiveDisplay(delivery.competitiveRoomSettlement.GameOver, delivery.competitiveRoomSettlement.Battle, roomID)
			} else {
				display = server.adventureRewardDisplay(delivery.adventureRoomSettlement.GameOver, delivery.adventureRoomSettlement.Battle)
			}
			var encodeErr error
			notification, encodeErr = game.BuildLocalGameOverPushForRecipient(notification, roomID, event.GameDataSequence, display)
			if encodeErr != nil {
				return encodeErr
			}
		}
		for _, session := range candidates {
			if session.liveUIN.Load() == 0 || session.transportClosed.Load() {
				continue
			}
			if session == delivery.session && session.connection == delivery.connection {
				selfCaptured = true
			}
			packet, encodeErr := game.RebindLocalServerNotification(session.packetTemplate(), notification)
			if encodeErr != nil {
				server.log(logEvent{Level: "warn", Event: "completed_room_game_over_encode_failed", ConnectionID: session.connectionID, RoomID: fmt.Sprint(roomID), ErrorContext: encodeErr.Error()})
				continue
			}
			packets = append(packets, completedRoomRecipient{session: session, uin: session.liveUIN.Load(),
				playerID: session.livePlayerID.Load(), roomID: session.liveRoomID.Load(), roomEpoch: session.udpRendezvousRoomEpoch.Load(),
				watchRoom: session.spectatingRoomID.Load(), packet: packet})
		}
		var refreshes []preparedCompetitiveRoomSettlement
		if delivery.completeCompetitive {
			commit := *delivery.competitiveRoomSettlement
			commit.deferredRefreshes = &refreshes
			err = server.completeCompetitiveRoomMatchOnRoomActor(members[0], delivery.connectionID, commit)
		} else {
			err = server.completeAdventureRoomMatchOnRoomActor(members[0], delivery.connectionID, *delivery.adventureRoomSettlement)
		}
		if err != nil {
			return err
		}
		current := state.Snapshot()
		if current.Phase != roomstate.PhasePreparing || current.ActiveGameID != 0 {
			return fmt.Errorf("completed game %d did not prepare room %d", gameID, roomID)
		}
		if delivery.completeCompetitive {
			commit := delivery.competitiveRoomSettlement
			display := committedCompetitiveDisplay(commit.GameOver, commit.Battle)
			for i := range packets {
				packets[i].packet, err = game.BuildLocalGameOverPushForRecipient(packets[i].packet, roomID, event.GameDataSequence, display)
				if err != nil {
					return err
				}
			}
		}
		for _, recipient := range packets {
			if !recipient.current() {
				continue
			}
			session := recipient.session
			queued := server.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress,
				recipient.packet, result, recipient.current)
			if session == delivery.session && session.connection == delivery.connection {
				selfQueued = queued
			}
		}
		server.publishCompetitiveSettlementRefreshes(refreshes, roomID, gameID)
		return nil
	})
	if err != nil {
		server.retryCompletedRoomGameOver(delivery, notification, result, err)
		server.log(logEvent{Level: "error", Event: "complete_before_game_over_failed", ConnectionID: delivery.connectionID, RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game_%d", gameID), ErrorContext: err.Error()})
		return true, false
	}
	if selfQueued {
		// Wait outside the actor for this producer's FIFO to drain. No extra
		// game packet is emitted, and departed producers need no such barrier.
		return true, server.writeTCP(delivery.connection, delivery.connectionID, delivery.local, delivery.remote, nil, "qqt_completed_room_game_over_barrier")
	}
	if selfCaptured {
		return true, false
	}
	return true, true
}
