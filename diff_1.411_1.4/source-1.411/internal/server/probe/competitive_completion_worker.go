package probe

import (
	"context"
	"fmt"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

type competitiveCompletionJob struct {
	roomID        uint16
	gameID        uint32
	room          *roomstate.State
	commit        competitiveRoomSettlementCommit
	result        string
	watchers      bool
	members       []*connectionSession
	frozen        []*connectionSession
	clocks        []application.PetRoundSettlement
	plans         []persistence.MatchTaskPlan
	recipients    []roomSettlementRecipient
	completionKey string
	// settlementOwner keeps the room reward claim across this job's internal
	// retries. It is created once and never refreshed by another terminal.
	settlementOwner string
	first           chan struct{}
	firstOnce       sync.Once
	firstErr        error // published once by closing first
	done            chan struct{}
	finalErr        error // published by closing done
	started         time.Time
}

func (s *Server) asyncCompetitiveCompletion(commit *competitiveRoomSettlementCommit) bool {
	return !s.config.DisableCompetitiveSettlementWorkers && s.playerStore != nil && s.done != nil && commit != nil && commit.Battle != nil && !commit.BossVictory && commit.Battle.BossID() == ""
}

func (s *Server) startCompetitiveCompletionWithRetryOnRoomActor(roomID uint16, commit competitiveRoomSettlementCommit, result string, watchers bool, retry *roomCompletionRetry) error {
	_, err := s.startCompetitiveCompletionOnRoomActor(roomID, commit, result, watchers)
	if err != nil {
		s.retryRoomRewardWrite(retry, "", err, func() {
			if retryErr := runRoomActor(s, roomID, "competitive-completion-admission-retry", func() error {
				return s.startCompetitiveCompletionWithRetryOnRoomActor(roomID, commit, result, watchers, retry)
			}); retryErr != nil {
				s.log(logEvent{Level: "warn", Event: "competitive_completion_admission_retry_failed", GameID: commit.Battle.GameID(), ErrorContext: retryErr.Error()})
			}
		})
	}
	return err
}

// Called only in the original room actor. It captures identity and clocks,
// marks PhaseSettling and returns without any player-store read or write.
func (s *Server) startCompetitiveCompletionOnRoomActor(roomID uint16, commit competitiveRoomSettlementCommit, result string, watchers bool) (*competitiveCompletionJob, error) {
	gameID := commit.Battle.GameID()
	if value, ok := s.competitiveCompletions.Load(gameID); ok {
		return value.(*competitiveCompletionJob), nil
	}
	state, exists := s.worldState().Room(roomID)
	if !exists || state.Snapshot().ActiveGameID != gameID {
		return nil, nil
	}
	registered, err := s.competitiveBattle(gameID)
	if err != nil || registered != commit.Battle {
		return nil, nil
	}
	if commit.Battle.HasPendingExperienceCommits() {
		return nil, &roomRewardPersistenceError{fmt.Errorf("departure reward receipt is still committing")}
	}
	members := s.liveRoomMatchSessions(roomID, gameID)
	if len(members) == 0 {
		// No live account can receive or persist this result. Keep the room and
		// its members untouched; only the absence of a live session is reported.
		s.log(logEvent{Level: "error", Event: "competitive_settlement_no_live_sessions", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "room_retained_for_members"})
		return nil, nil
	}
	if len(commit.GameOver.Results) != len(commit.Battle.Participants()) {
		return nil, fmt.Errorf("incomplete competitive result table")
	}
	for _, p := range commit.Battle.Participants() {
		if _, err = competitiveSettlementForPlayer(commit.GameOver, p.PlayerID); err != nil {
			return nil, err
		}
	}
	s.competitiveCompletionOnce.Do(func() { s.competitiveCompletionSlots = make(chan struct{}, 64) })
	select {
	case s.competitiveCompletionSlots <- struct{}{}:
	default:
		return nil, &roomRewardPersistenceError{fmt.Errorf("competitive settlement queue is full")}
	}
	accepted := false
	defer func() {
		if !accepted {
			<-s.competitiveCompletionSlots
		}
	}()
	players, err := s.players()
	if err != nil {
		return nil, err
	}
	job := &competitiveCompletionJob{roomID: roomID, gameID: gameID, room: state, commit: commit, result: result, watchers: watchers, members: members, first: make(chan struct{}), done: make(chan struct{}), started: time.Now()}
	job.completionKey = fmt.Sprintf("%d:%d", gameID, job.started.UnixNano())
	job.commit.GameOver = cloneRoomGameOver(commit.GameOver)
	job.settlementOwner = commit.SettlementOwner
	if job.settlementOwner == "" {
		job.settlementOwner = s.newRoomSettlementOwner(roomID, gameID)
	}
	at := commit.Battle.PetCodexSettlementTime(time.Now())
	for _, member := range members {
		member.mu.Lock()
		frozen := &connectionSession{UIN: member.UIN, Profile: clonePlayerProfile(member.Profile), temporaryPlayerID: member.temporaryPlayerID,
			worldUIN:       member.worldUIN,
			SelectedRoleID: member.SelectedRoleID, SelectedTeamID: member.SelectedTeamID, RoomID: roomID, CurrentGameID: gameID, CurrentStageGameID: member.CurrentStageGameID, CurrentMapID: member.CurrentMapID,
			connectionID: member.connectionID, departureRewardContext: &departureRewardContext{competitive: commit.Battle, elapsedMS: s.competitiveRoundElapsed(member),
				gameID: gameID, playerID: member.Profile.PlayerID, uin: member.UIN, capturedAt: time.Now(), captured: true}}
		observable := s.observablePetRound(member, application.PetRoundSettlement{GameID: gameID, ElapsedMS: frozen.departureRewardContext.elapsedMS})
		frozen.departureRewardContext.observableElapsedMS = observable.ObservableElapsedMS
		job.clocks = append(job.clocks, players.SnapshotPetRound(member.UIN, observable))
		job.recipients = append(job.recipients, roomSettlementRecipient{UIN: member.UIN, Stage: settlementStageGameID(member), Player: member.Profile.PlayerID})
		plan := s.matchTaskPlan(at, frozen.CurrentMapID, s.roomTaskMode(roomID))
		plan.CompletionKey = job.completionKey
		job.plans = append(job.plans, plan)
		job.frozen = append(job.frozen, frozen)
		member.mu.Unlock()
	}
	if err = s.beginAdventureSettlement(sessionWorldUIN(members[0]), gameID, roomID); err != nil {
		return nil, err
	}
	// Registration and shutdown share this lock. No worker can be added after
	// Close starts draining, and all accepted workers can still re-enter actors.
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, fmt.Errorf("server is closing")
	}
	s.competitiveCompletionWG.Add(1)
	s.competitiveCompletions.Store(gameID, job)
	s.mu.Unlock()
	accepted = true
	go s.runCompetitiveCompletion(job)
	return job, nil
}

func (s *Server) prepareCompetitiveCompletion(job *competitiveCompletionJob) ([]preparedCompetitiveRoomSettlement, error) {
	var prepared []preparedCompetitiveRoomSettlement
	for i, frozen := range job.frozen {
		settlement, prepareErr := competitiveSettlementForPlayer(job.commit.GameOver, frozen.Profile.PlayerID)
		if prepareErr != nil {
			return nil, prepareErr
		}
		settlement.CodexAt = job.plans[i].At
		reward := job.commit.Battle.SceneRewards()[frozen.Profile.PlayerID]
		settlement.SceneExperience, settlement.MoneyReward = reward.Experience, reward.Money
		s.applyCompetitiveEconomyRules(&settlement, job.commit.Battle)
		settlement.CollectedItems = job.commit.Battle.CollectedBossItemsForSettlement()[frozen.Profile.PlayerID]
		stampPatternAward(&settlement, job.commit.Battle)
		item, prepareErr := s.prepareCompetitiveRoomSettlement(frozen, settlement, 0)
		if prepareErr != nil {
			return nil, prepareErr
		}
		item.petRound = item.petRound.WithClockFrom(job.clocks[i])
		plan := job.plans[i]
		plan.Result = settlement.Result
		item.petRound.MatchTasks = &plan
		prepared = append(prepared, item)
	}
	return prepared, nil
}

func (s *Server) runCompetitiveCompletion(job *competitiveCompletionJob) {
	defer s.competitiveCompletionWG.Done()
	defer func() { <-s.competitiveCompletionSlots }()
	defer close(job.done)
	defer func() {
		if failure := recover(); failure != nil {
			job.finalErr = fmt.Errorf("competitive completion panic: %v", failure)
			job.firstOnce.Do(func() { job.firstErr = job.finalErr; close(job.first) })
			s.competitiveCompletions.Delete(job.gameID)
			s.log(logEvent{Level: "error", Event: "competitive_settlement_worker_failed", GameID: job.gameID, ErrorContext: job.finalErr.Error()})
		}
	}()
	prepareAt := time.Now()
	prepared, err := s.prepareCompetitiveCompletion(job)
	s.attachCompetitiveCompletionClaim(job, prepared)
	prepareMS := time.Since(prepareAt).Milliseconds()
	for attempt := uint32(0); ; attempt++ {
		// Validate the room first, WITHOUT the gate. Holding the gate while
		// waiting for the room actor would invert the actor->gate lock order.
		valid, checkErr := callRoomActor(s, job.roomID, "competitive-reward-write-current", func() (bool, error) {
			// An explicit replacement round in the retained room invalidates a
			// failed old attempt. Deleting/recreating the room only suppresses
			// publication; departed participants keep their captured reward.
			if state, exists := s.worldState().Room(job.roomID); exists && state == job.room {
				if activeID := state.Snapshot().ActiveGameID; activeID != 0 && activeID != job.gameID {
					return false, nil
				}
			}
			if registered, lookupErr := s.competitiveBattle(job.gameID); lookupErr == nil && registered != job.commit.Battle {
				return false, nil
			}
			return true, nil
		})
		if checkErr != nil || !valid {
			job.finalErr = checkErr
			job.firstOnce.Do(func() { job.firstErr = checkErr; close(job.first) })
			s.competitiveCompletions.Delete(job.gameID)
			return
		}
		if hook := s.competitiveWorkerPreClaim; hook != nil {
			hook()
		}
		// Hold the per-game gate only around the database transaction. The
		// worker never waits for the room actor while holding it.
		lease, leaseErr := s.beginRoomSettlementWrite(job.gameID, job.settlementOwner, job.room)
		if leaseErr != nil {
			job.finalErr = leaseErr
			job.firstOnce.Do(func() { job.firstErr = leaseErr; close(job.first) })
			s.competitiveCompletions.Delete(job.gameID)
			s.log(logEvent{Level: "error", Event: "competitive_settlement_refused", GameID: job.gameID, ErrorContext: leaseErr.Error()})
			return
		}
		writeAt := time.Now()
		if err == nil {
			err = s.persistOrRecoverCompetitiveCompletion(prepared)
		}
		writeMS := time.Since(writeAt).Milliseconds()
		if err == nil {
			if prepared[0].petRound.MatchTasks != nil {
				job.completionKey = prepared[0].petRound.MatchTasks.CompletionKey
			}
			lease.Commit(s.currentSettlementRoom(job.roomID))
			// The old client keeps a cached pet list. Publish the committed
			// growth/mood through its existing full-list packet, including when
			// result publication later needs finalize-only recovery.
			for _, item := range prepared {
				s.sendPetGrowthRefresh(item.uin)
			}
			err = runRoomActor(s, job.roomID, "competitive-reward-committed", func() error { return s.finishCompetitiveCompletionOnRoomActor(job, prepared) })
			job.finalErr = err
			job.firstOnce.Do(func() { job.firstErr = err; close(job.first) })
			s.log(logEvent{Level: "info", Event: "competitive_settlement_timing", RoomID: fmt.Sprint(job.roomID), GameID: job.gameID,
				Result: fmt.Sprintf("prepare_ms_%d_persist_ms_%d_total_ms_%d_attempt_%d", prepareMS, writeMS, time.Since(job.started).Milliseconds(), attempt+1)})
			// A post-commit callback failure must never rerun the reward write,
			// but it must also not leave an already paid game permanently
			// Settling. Converge with a finalize-only recovery from the durable
			// receipts; the Committed gate refuses any new payment.
			if err != nil {
				s.log(logEvent{Level: "error", Event: "competitive_settlement_publish_failed", GameID: job.gameID, ErrorContext: err.Error()})
				s.recoverCommittedCompetitiveCompletion(job)
			}
			if releaseErr := s.playerStore.ReleaseMatchTasks(context.Background(), job.completionKey); releaseErr != nil {
				s.matchTaskPublications.Store(job.completionKey, true)
				s.log(logEvent{Level: "error", Event: "competitive_post_settlement_release_failed", GameID: job.gameID, ErrorContext: releaseErr.Error()})
			}
			s.competitiveCompletions.Delete(job.gameID)
			return
		}
		lease.Keep()
		cause := &roomRewardPersistenceError{err}
		job.firstOnce.Do(func() { job.firstErr = cause; close(job.first) })
		s.log(logEvent{Level: "warn", Event: "competitive_settlement_write_retry", GameID: job.gameID, ErrorContext: err.Error(), Result: fmt.Sprintf("attempt_%d_persist_ms_%d", attempt+1, writeMS)})
		if attempt+1 >= roomSettlementRetryAttempts || time.Since(job.started) >= roomSettlementRetryTimeout {
			job.finalErr = cause
			s.log(logEvent{Level: "error", Event: "room_settlement_retry_exhausted", GameID: job.gameID, ErrorContext: err.Error()})
			s.competitiveCompletions.Delete(job.gameID)
			// The writer returned, so its transaction is no longer in flight. A
			// durable journal probe of the exact frozen recipients now decides
			// between finalize-only and a reward-denied void; an unknown answer
			// keeps the claim and retries.
			recipients := append([]roomSettlementRecipient(nil), job.recipients...)
			// Build the shared plan so publish/retire/display and, critically,
			// sealUnresolved are always present. This worker only replaces the
			// restore/publish legs with its own receipt-aware projection.
			plan := s.roomResultReconcilePlan(job.roomID, job.gameID, job.settlementOwner, recipients, &job.commit, nil, job.watchers, job.completionKey)
			plan.restore = func() (map[uint32]game.PlayerProfile, error) {
				// The durable room batch marker is already proven committed, so
				// the per-account receipt (written by the same transaction) can
				// restore the original deltas. Without an award receipt the batch
				// still committed; load the durable profiles and suppress the
				// delta-only notices.
				profiles, loadErr := s.roomSettlementRecipientProfiles(recipients)
				if loadErr != nil {
					return nil, loadErr
				}
				for index := range prepared {
					if profile, ok := profiles[prepared[index].uin]; ok {
						prepared[index].profile = profile
						if applied := profile.GameInfo.Point - prepared[index].baseProfile.GameInfo.Point; applied > 0 {
							prepared[index].progression.AppliedPoints = applied
						}
					}
					prepared[index].pointsReplayed = true
					prepared[index].moneyReceipt = nil
				}
				if found, receiptErr := s.recoverCompetitiveCompletionReceipts(prepared); receiptErr != nil {
					return nil, receiptErr
				} else if found {
					for index := range prepared {
						profiles[prepared[index].uin] = prepared[index].profile
					}
				}
				return profiles, nil
			}
			plan.publish = func(map[uint32]game.PlayerProfile) error {
				publishErr := runRoomActor(s, job.roomID, "competitive-reconciled-finalize", func() error {
					return s.finishCompetitiveCompletionOnRoomActor(job, prepared)
				})
				if releaseErr := s.playerStore.ReleaseMatchTasks(context.Background(), job.completionKey); releaseErr != nil {
					s.matchTaskPublications.Store(job.completionKey, true)
					s.log(logEvent{Level: "error", Event: "competitive_post_settlement_release_failed", GameID: job.gameID, ErrorContext: releaseErr.Error()})
				}
				return publishErr
			}
			s.runAfter(0, func() { s.reconcileExhaustedRoomSettlement(plan) })
			return
		}
		time.Sleep(roomSettlementRetryDelay(attempt + 1))
		// Preparation retries use the same clocks, day and authoritative outcome.
		if len(prepared) != len(job.frozen) {
			prepared, err = s.prepareCompetitiveCompletion(job)
			s.attachCompetitiveCompletionClaim(job, prepared)
		} else {
			err = nil
		}
	}
}

// recoverCommittedCompetitiveCompletion finalizes a settlement whose durable
// transaction already committed but whose room/session publication failed. It
// reads only committed profiles and republishes the original result table; it
// never writes points, money, items or task progress again, and it never turns
// the decision into an abandonment.
func (s *Server) recoverCommittedCompetitiveCompletion(job *competitiveCompletionJob) {
	s.runAfter(0, func() { s.recoverCommittedCompetitiveCompletionAttempt(job, 0) })
}

func (s *Server) recoverCommittedCompetitiveCompletionAttempt(job *competitiveCompletionJob, attempt int) {
	if s == nil || job == nil || job.commit.Battle == nil {
		return
	}
	if attempt >= roomSettlementReconcileAttempts {
		s.log(logEvent{Level: "error", Event: "competitive_settlement_finalize_unresolved", RoomID: fmt.Sprint(job.roomID), GameID: job.gameID,
			Result: "rewards_committed_publish_unresolved"})
		return
	}
	profiles, err := s.roomSettlementRecipientProfiles(job.recipients)
	if err == nil {
		err = s.publishCommittedRoomSettlement(job.roomID, job.gameID, &job.commit, nil, job.watchers, profiles)
	}
	if err != nil {
		s.log(logEvent{Level: "error", Event: "competitive_settlement_finalize_retry", RoomID: fmt.Sprint(job.roomID), GameID: job.gameID,
			Result: fmt.Sprintf("attempt_%d", attempt+1), ErrorContext: err.Error()})
		s.runAfter(roomSettlementReconcileDelay(attempt+1), func() { s.recoverCommittedCompetitiveCompletionAttempt(job, attempt+1) })
		return
	}
	s.log(logEvent{Level: "info", Event: "competitive_settlement_finalized_without_repay", RoomID: fmt.Sprint(job.roomID), GameID: job.gameID,
		Result: fmt.Sprintf("recipients_%d_attempt_%d", len(job.recipients), attempt+1)})
}

// attachCompetitiveCompletionClaim binds the worker's original task key and
// frozen recipient plan to every prepared account so the same SQL transaction
// writes one room-wide credential.
func (s *Server) attachCompetitiveCompletionClaim(job *competitiveCompletionJob, prepared []preparedCompetitiveRoomSettlement) {
	if job == nil || job.completionKey == "" || len(job.recipients) == 0 {
		return
	}
	claim := s.roomSettlementClaim(job.gameID, job.settlementOwner, job.completionKey, job.recipients)
	for index := range prepared {
		prepared[index].petRound.RoomClaim = claim
	}
}

func (s *Server) finishCompetitiveCompletionOnRoomActor(job *competitiveCompletionJob, prepared []preparedCompetitiveRoomSettlement) error {
	if hook := s.competitiveFinishTestHook; hook != nil {
		if err := hook(); err != nil {
			return err
		}
	}
	for _, item := range prepared {
		job.commit.Battle.RecordCommittedExperience(item.playerID, item.progression.AppliedPoints)
	}
	state, exists := s.worldState().Room(job.roomID)
	current := exists && state == job.room && state.Snapshot().ActiveGameID == job.gameID
	if registered, err := s.competitiveBattle(job.gameID); err != nil || registered != job.commit.Battle {
		current = false
	}
	var recipients []completedRoomRecipient
	retained := make(map[*connectionSession]bool)
	if current {
		members := s.liveRoomMatchSessions(job.roomID, job.gameID)
		for i, item := range prepared {
			session := job.members[i]
			session.mu.Lock()
			if session.UIN == item.uin && session.CurrentGameID == job.gameID && session.RoomID == job.roomID {
				session.replaceProfile(item.profile)
				profile := clonePlayerProfile(item.profile)
				session.pendingProfile.Store(&profile)
			}
			session.mu.Unlock()
		}
		for _, member := range members {
			retained[member] = true
			recipients = append(recipients, completedRoomRecipient{session: member, uin: member.liveUIN.Load(), playerID: member.livePlayerID.Load(), roomID: member.liveRoomID.Load(), roomEpoch: member.udpRendezvousRoomEpoch.Load()})
		}
		if job.watchers {
			s.liveMu.RLock()
			for _, watcher := range s.liveSessions {
				if watcher.spectatingRoomID.Load() == uint32(job.roomID) && watcher.liveRoomID.Load() != uint32(job.roomID) {
					recipients = append(recipients, completedRoomRecipient{session: watcher, uin: watcher.liveUIN.Load(), playerID: watcher.livePlayerID.Load(), roomID: watcher.liveRoomID.Load(), roomEpoch: watcher.udpRendezvousRoomEpoch.Load(), watchRoom: uint32(job.roomID)})
				}
			}
			s.liveMu.RUnlock()
		}
		if len(members) > 0 {
			if _, err := s.worldState().FinishSettlement(sessionWorldUIN(members[0]), job.gameID); err != nil {
				return err
			}
			ownerID := state.Snapshot().OwnerID
			s.broadcastCompetitiveAILeaveProjections(job.roomID, job.gameID, ownerID, job.commit.Battle.ArbitratorPlayerID())
			for _, member := range members {
				member.mu.Lock()
				member.CurrentGameID = 0
				member.CurrentStageGameID = 0
				member.CurrentMapID = 0
				member.mu.Unlock()
			}
		}
	}
	display := committedCompetitiveDisplay(job.commit.GameOver, job.commit.Battle)
	for _, recipient := range recipients {
		if !recipient.current() {
			continue
		}
		packet, err := game.BuildLocalGameOverPushForRecipient(recipient.session.packetTemplate(), job.roomID, s.nextGameDataSequence(), display)
		if err != nil {
			s.log(logEvent{Level: "warn", Event: "completed_room_game_over_encode_failed", GameID: job.gameID, ErrorContext: err.Error()})
			continue
		}
		session := recipient.session
		s.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, job.result, recipient.current)
	}
	proof, _ := competitiveCoinProof(prepared)
	s.publishCompetitiveRoomCoins(job.roomID, job.gameID, job.commit.Battle, proof, job.members)
	// Only the frozen event's delta is announced. Current wallet/profile
	// hydration happens separately, so a late callback cannot overwrite GM work.
	for i, item := range prepared {
		session := job.members[i]
		// A reconnect may already own this account. Publish an invalidation,
		// not an old profile replacement, without reading storage in this actor.
		s.liveMu.RLock()
		for _, active := range s.liveSessions {
			if active.liveUIN.Load() == item.uin {
				profile := clonePlayerProfile(item.profile)
				active.pendingProfile.Store(&profile)
			}
		}
		s.liveMu.RUnlock()
		if session.liveUIN.Load() != item.uin || session.transportClosed.Load() {
			s.scheduleCommittedCurrencyRefresh(item.uin)
			continue
		}
		item.session = session
		profile := clonePlayerProfile(item.profile)
		session.pendingProfile.Store(&profile)
		if retained[session] && session.liveRoomID.Load() == uint32(job.roomID) {
			session.mu.Lock()
			s.writeSettlementMoneyNotification(session, item.baseProfile.GameInfo.Money, item.profile.GameInfo.Money, job.roomID, job.gameID, "competitive")
			s.writeCompetitiveMoneyRewardAnnouncement(session, item.moneyReceipt, job.roomID, job.gameID)
			if !item.pointsReplayed {
				s.writeCompetitivePointsAnnouncement(session, item.progression.AppliedPoints, item.profile.GameInfo.Point, item.dailyPointsCapped, job.roomID, job.gameID)
			}
			session.mu.Unlock()
		} else {
			s.scheduleCommittedCurrencyRefresh(item.uin)
		}
	}
	if registered, err := s.competitiveBattle(job.gameID); err == nil && registered == job.commit.Battle {
		s.removeCompetitiveBattle(job.gameID)
	}
	if current && len(job.members) > 0 {
		s.broadcastRoomLobbyMutation(job.frozen[0].Profile.SectionID, job.roomID, false, "qqt_room_lobby_push_competitive_settled")
	}
	return nil
}

// Stable membership test used before departure cancels the captured pet clock
// or attempts a second individual reward for the same event.
func (s *Server) completionOwnsParticipant(gameID uint32, playerID uint16) bool {
	value, ok := s.competitiveCompletions.Load(gameID)
	if !ok {
		return false
	}
	for _, frozen := range value.(*competitiveCompletionJob).frozen {
		if frozen.Profile.PlayerID == playerID {
			return true
		}
	}
	return false
}

// A captured settlement is no longer an active gameplay phase, but departure
// still belongs to its competitive rule. Keep this exception out of gameplay
// authorization: accepting moves/hits in PhaseSettling remains forbidden.
func (s *Server) departureSessionMatchCategory(session *connectionSession) (roomstate.Category, error) {
	category, err := s.activeSessionMatchCategory(session)
	if err == nil || session == nil || !s.completionOwnsParticipant(session.CurrentGameID, session.Profile.PlayerID) {
		return category, err
	}
	if room, lookupErr := s.sessionRoom(session); lookupErr == nil {
		snapshot := room.Snapshot()
		if snapshot.ActiveGameID == session.CurrentGameID && snapshot.Phase == roomstate.PhaseSettling {
			return snapshot.Settings.GameType.Category()
		}
	}
	return category, err
}
