package probe

import (
	"errors"
	"fmt"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// roomSettlementRecovery is the bounded, immutable evidence of one
// inconclusive settlement. It keeps the original owner, the exact frozen
// recipients with their per-stage event IDs, and the value-only result table;
// it keeps no battle, session or database handle. Its purpose is a later
// finalize-only probe (all committed), a proven-none decision, or inspection.
// Holding the record must never pay, void or remove anything by itself.
type roomSettlementRecovery struct {
	RoomID      uint16
	GameID      uint32
	Owner       string
	Recipients  []roomSettlementRecipient
	Display     game.GameOverData
	Competitive bool
	Watchers    bool
	// CompletionKey binds the retained competitive evidence to the original
	// room-wide task batch. It is empty for adventure terminals.
	CompletionKey string
	Reason        string
	SealedAt      time.Time
}

func (server *Server) storeRoomSettlementRecovery(plan *roomSettlementReconcile, reason string) bool {
	if server == nil || plan == nil || plan.gameID == 0 {
		return false
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	if server.settlementRecoveries == nil {
		server.settlementRecoveries = make(map[uint32]*roomSettlementRecovery)
	}
	if _, exists := server.settlementRecoveries[plan.gameID]; exists {
		return false
	}
	server.settlementRecoveries[plan.gameID] = &roomSettlementRecovery{
		RoomID: plan.roomID, GameID: plan.gameID, Owner: plan.owner,
		Recipients: append([]roomSettlementRecipient(nil), plan.recipients...),
		Display:    cloneRoomGameOver(plan.display), Competitive: plan.competitive, Watchers: plan.watchers,
		CompletionKey: plan.completionKey, Reason: reason, SealedAt: time.Now(),
	}
	return true
}

// roomSettlementRecoveryFor returns a copy of the recovery evidence of one
// game, so callers cannot mutate the retained record.
func (server *Server) roomSettlementRecoveryFor(gameID uint32) (roomSettlementRecovery, bool) {
	if server == nil || gameID == 0 {
		return roomSettlementRecovery{}, false
	}
	server.settlementMu.Lock()
	defer server.settlementMu.Unlock()
	record := server.settlementRecoveries[gameID]
	if record == nil {
		return roomSettlementRecovery{}, false
	}
	copyRecord := *record
	copyRecord.Recipients = append([]roomSettlementRecipient(nil), record.Recipients...)
	copyRecord.Display = cloneRoomGameOver(record.Display)
	return copyRecord, true
}

func (server *Server) dropRoomSettlementRecovery(gameID uint32) {
	if server == nil || gameID == 0 {
		return
	}
	server.settlementMu.Lock()
	delete(server.settlementRecoveries, gameID)
	server.settlementMu.Unlock()
}

// resumeUnresolvedRoomSettlement is the explicit recovery entry for a sealed
// settlement. It takes a recovery-only lease from the original owner, then
// consumes exactly the same typed durable proof as the normal reconciler: All
// publishes the retained result and committed profiles without paying again,
// None denies and voids the unpaid escrow, and Unknown/Mixed restores the seal
// without touching a reward.
func (server *Server) resumeUnresolvedRoomSettlement(gameID uint32) error {
	record, ok := server.roomSettlementRecoveryFor(gameID)
	if !ok {
		return fmt.Errorf("game %d has no unresolved settlement recovery record", gameID)
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return fmt.Errorf("game %d has no authoritative settlement gate", gameID)
	}
	gate.mu.RLock()
	state := gate.state
	gate.mu.RUnlock()
	switch state {
	case roomstate.MatchSettlementAbandoned:
		// Any retained record on an Abandoned game is a void-only recovery:
		// older seals may still carry their original reason. Promote it with the
		// same original owner before the first write; never guess a new owner.
		record.Reason = "void_pending"
		server.markRoomSettlementVoidPending(gameID, record.Owner)
		lease, leaseErr := server.beginRoomSettlementCleanupRecovery(gameID, record.Owner)
		if leaseErr != nil {
			return leaseErr
		}
		if hold := server.settlementCleanupHold; hold != nil {
			hold()
		}
		if voidErr := server.voidUnpaidRoomSettlement(gameID); voidErr != nil {
			lease.Keep()
			return voidErr
		}
		// Release the gate before any room-actor call: an actor callback may
		// already be waiting for this gate's read side (gate -> actor inversion).
		lease.Keep()
		if closeErr := server.closeUnresolvedRoomMatch(record.RoomID, gameID, nil, nil); closeErr != nil {
			return closeErr
		}
		server.dropRoomSettlementRecovery(gameID)
		return nil
	case roomstate.MatchSettlementCommitted:
		if err := server.publishRecoveredRoomSettlement(record); err != nil {
			return err
		}
		server.dropRoomSettlementRecovery(gameID)
		return nil
	case roomstate.MatchSettlementUnresolved:
	default:
		return fmt.Errorf("game %d settlement is not sealed unresolved (state %d)", gameID, state)
	}
	lease, err := server.beginRoomSettlementRecovery(gameID, record.Owner, server.currentSettlementRoom(record.RoomID))
	if err != nil {
		if errors.Is(err, errRoomSettlementInProgress) {
			// Another recovery currently owns the record; keep the seal.
			return errRoomSettlementUnresolved
		}
		return err
	}
	proof, proofErr := server.roomSettlementRecoveryProof(record)
	if proofErr != nil {
		proof = roomSettlementProofUnknown
	}
	marked := server.roomSettlementCommittedMarked(gameID)
	server.log(logEvent{Level: "info", Event: "room_settlement_recovery_probe", RoomID: fmt.Sprint(record.RoomID), GameID: gameID,
		Result: fmt.Sprintf("proof_%d_proof_err_%t_mark_%t_recipients_%d", proof, proofErr != nil, marked, len(record.Recipients))})
	switch {
	case proof == roomSettlementProofAll || marked:
		profiles, restoreErr := server.roomSettlementRecipientProfiles(record.Recipients)
		if restoreErr != nil {
			lease.Keep()
			return restoreErr
		}
		lease.Commit(server.currentSettlementRoom(record.RoomID))
		if publishErr := server.publishRecoveredRoomSettlementWithProfiles(record, profiles); publishErr != nil {
			return publishErr
		}
		server.dropRoomSettlementRecovery(gameID)
		return nil
	case proof == roomSettlementProofNone:
		// Promote the retained evidence before Abandon releases the gate lock,
		// so a concurrent capacity prune cannot drop the gate/record in between.
		server.markRoomSettlementVoidPending(gameID, record.Owner)
		if hook := server.settlementNoneBeforeAbandon; hook != nil {
			hook()
		}
		lease.Abandon(server.currentSettlementRoom(record.RoomID), "unresolved_resume_no_receipt")
		server.finishDeniedRoomSettlementCleanup(&roomSettlementReconcile{roomID: record.RoomID, gameID: gameID, owner: record.Owner,
			retire: func() error { return server.closeUnresolvedRoomMatch(record.RoomID, gameID, nil, nil) }})
		// The cleanup drops the evidence only after its void succeeds. If it is
		// still retrying, keep the record for the void-only resume path.
		return nil
	default:
		lease.Keep()
		return errRoomSettlementUnresolved
	}
}

// roomSettlementRecoveryProof is the durable proof of the retained evidence,
// shared with the live reconciler through the same probe functions.
func (server *Server) roomSettlementRecoveryProof(record roomSettlementRecovery) (roomSettlementBatchProof, error) {
	if record.Competitive {
		return server.roomSettlementBatchProof(record.GameID, record.Owner, record.CompletionKey, record.Recipients)()
	}
	return server.adventureLedgerProof(record.GameID, record.Recipients)()
}

// resumeUnresolvedRoomSettlementBounded retries only while the record remains
// sealed Unresolved. It is started once when a seal first stores its evidence,
// so a transient read failure can still converge without reopening payments.
func (server *Server) resumeUnresolvedRoomSettlementBounded(gameID uint32, attempt int) {
	if server == nil || gameID == 0 || attempt > roomSettlementReconcileAttempts {
		return
	}
	if err := server.resumeUnresolvedRoomSettlement(gameID); err == nil {
		return
	}
	gate := server.settlementGate(gameID)
	if gate == nil {
		return
	}
	gate.mu.RLock()
	state := gate.state
	gate.mu.RUnlock()
	if state != roomstate.MatchSettlementUnresolved {
		return
	}
	server.runAfter(roomSettlementReconcileDelay(attempt+1), func() { server.resumeUnresolvedRoomSettlementBounded(gameID, attempt+1) })
}

// publishRecoveredRoomSettlement finalizes a sealed game from its retained
// evidence. Profiles are reloaded from durable storage; no reward is written.
func (server *Server) publishRecoveredRoomSettlement(record roomSettlementRecovery) error {
	profiles, err := server.roomSettlementRecipientProfiles(record.Recipients)
	if err != nil {
		return err
	}
	return server.publishRecoveredRoomSettlementWithProfiles(record, profiles)
}

func (server *Server) publishRecoveredRoomSettlementWithProfiles(record roomSettlementRecovery, profiles map[uint32]game.PlayerProfile) error {
	display := cloneRoomGameOver(record.Display)
	frozen := make(map[uint32]bool, len(record.Recipients))
	for _, recipient := range record.Recipients {
		frozen[recipient.UIN] = true
	}
	return runRoomActor(server, record.RoomID, "publish-recovered-room-settlement", func() error {
		state, roomExists := server.worldState().Room(record.RoomID)
		roomActiveGame := uint32(0)
		if roomExists {
			roomActiveGame = state.Snapshot().ActiveGameID
		}
		// A recovered old result may only touch sessions that still belong to
		// the recovered game. A room that already started a new game keeps its
		// state, its new players and their profiles untouched, and never
		// receives the old result table.
		type recoveredRecipient struct {
			session   *connectionSession
			uin       uint32
			playerID  uint32
			roomEpoch uint64
		}
		var recipients []recoveredRecipient
		server.liveMu.RLock()
		live := make([]*connectionSession, 0, len(server.liveSessions))
		for _, session := range server.liveSessions {
			live = append(live, session)
		}
		server.liveMu.RUnlock()
		for _, session := range live {
			uin := session.liveUIN.Load()
			session.mu.Lock()
			currentGame, roomID, liveUIN := session.CurrentGameID, session.RoomID, session.UIN
			session.mu.Unlock()
			belongsToRecoveredGame := currentGame == record.GameID || (currentGame == 0 && roomID == record.RoomID && roomActiveGame == record.GameID)
			if frozen[liveUIN] && !session.transportClosed.Load() && session.liveRoomID.Load() == uint32(record.RoomID) && belongsToRecoveredGame {
				// Still the same game: project only the committed balance for
				// this exact account and keep the close authorized.
				if profile, ok := profiles[liveUIN]; ok && liveUIN != 0 && uin == liveUIN {
					session.mu.Lock()
					session.replaceProfile(profile)
					pendingProfile := clonePlayerProfile(profile)
					session.pendingProfile.Store(&pendingProfile)
					session.mu.Unlock()
				}
				recipients = append(recipients, recoveredRecipient{session: session, uin: session.liveUIN.Load(),
					playerID: session.livePlayerID.Load(), roomEpoch: session.udpRendezvousRoomEpoch.Load()})
				continue
			}
			// A reconnect, a new game or another account is never a recipient
			// of the old settlement; it only gets a balance refresh.
			if frozen[liveUIN] {
				server.scheduleCommittedCurrencyRefresh(liveUIN)
			}
		}
		if roomExists && roomActiveGame == record.GameID {
			if _, err := server.worldState().FinishAbandonedMatch(record.RoomID, record.GameID); err != nil {
				return err
			}
			for _, recipient := range recipients {
				recipient.session.mu.Lock()
				if recipient.session.CurrentGameID == record.GameID {
					recipient.session.CurrentGameID = 0
					recipient.session.CurrentStageGameID = 0
					recipient.session.CurrentMapID = 0
				}
				recipient.session.mu.Unlock()
			}
		}
		if len(display.Results) != 0 && (roomActiveGame == record.GameID || roomActiveGame == 0) {
			proof := make(map[uint32]roomCoinProof, len(profiles))
			for uin, profile := range profiles {
				proof[uin] = roomCoinProof{nickname: profile.Nickname}
			}
			targets := make([]*connectionSession, 0, len(recipients))
			for _, recipient := range recipients {
				targets = append(targets, recipient.session)
			}
			server.publishCachedRoomCoins(record.RoomID, record.GameID, proof, targets)
			for _, recipient := range recipients {
				member := recipient.session
				template := member.packetTemplate()
				if len(template) == 0 {
					continue
				}
				packet, err := game.BuildLocalGameOverPushForRecipient(template, record.RoomID, server.nextGameDataSequence(), display)
				if err != nil {
					server.log(logEvent{Level: "warn", Event: "recovered_game_over_encode_failed", ConnectionID: member.connectionID, RoomID: fmt.Sprint(record.RoomID), ErrorContext: err.Error()})
					continue
				}
				uin, playerID, epoch := recipient.uin, recipient.playerID, recipient.roomEpoch
				server.enqueueTCPIfCurrent(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_recovered_room_settlement", func() bool {
					return !member.transportClosed.Load() && member.liveUIN.Load() == uin && member.livePlayerID.Load() == playerID &&
						member.liveRoomID.Load() == uint32(record.RoomID) && member.udpRendezvousRoomEpoch.Load() == epoch
				})
			}
		}
		if len(recipients) != 0 {
			server.broadcastRoomLobbyMutation(recipients[0].session.Profile.SectionID, record.RoomID, false, "qqt_room_lobby_push_recovered_settlement")
		}
		server.log(logEvent{Level: "info", Event: "room_settlement_recovery_published", RoomID: fmt.Sprint(record.RoomID), GameID: record.GameID,
			Result: fmt.Sprintf("recipients_%d_finalize_only_room_active_game_%d", len(recipients), roomActiveGame)})
		return nil
	})
}
