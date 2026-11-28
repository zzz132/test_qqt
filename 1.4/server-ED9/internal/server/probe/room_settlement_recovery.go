package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

// roomResultReconcilePlan builds the finalize-only recovery for a room result
// whose durable settlement transaction already committed but whose observable
// finalization did not complete. restore only reads the committed profiles;
// publish never writes a reward.
func (server *Server) roomResultReconcilePlan(roomID uint16, gameID uint32, owner string, recipients []roomSettlementRecipient, competitive *competitiveRoomSettlementCommit, adventure *adventureRoomSettlementCommit, watchers bool, completionKey string) *roomSettlementReconcile {
	plan := &roomSettlementReconcile{roomID: roomID, gameID: gameID, owner: owner, recipients: append([]roomSettlementRecipient(nil), recipients...),
		competitive: competitive != nil && competitive.Battle != nil, watchers: watchers, completionKey: completionKey}
	switch {
	case competitive != nil && competitive.Battle != nil:
		server.cacheRoomCoinRoster(roomID, gameID, competitive.Battle.DirectCoinRoster())
		plan.display = committedCompetitiveDisplay(cloneRoomGameOver(competitive.GameOver), competitive.Battle)
	case adventure != nil && adventure.Battle != nil:
		if server.contest(gameID) == nil && server.contestPlanForRoom(roomID) == nil {
			server.cacheRoomCoinRoster(roomID, gameID, adventure.Battle.DirectCoinRoster())
		}
		plan.display = server.adventureRewardDisplay(cloneRoomGameOver(adventure.GameOver), adventure.Battle)
	}
	switch {
	case competitive != nil && competitive.Battle != nil:
		plan.roomBatchProof = server.roomSettlementBatchProof(gameID, owner, completionKey, plan.recipients)
	case adventure != nil && adventure.Battle != nil:
		plan.roomBatchProof = server.adventureLedgerProof(gameID, plan.recipients)
	}
	plan.restore = func() (map[uint32]game.PlayerProfile, error) {
		return server.roomSettlementRecipientProfiles(plan.recipients)
	}
	plan.publish = func(profiles map[uint32]game.PlayerProfile) error {
		return server.publishCommittedRoomSettlement(roomID, gameID, competitive, adventure, watchers, profiles)
	}
	plan.retire = func() error {
		return server.retireDeniedRoomSettlement(roomID, gameID, competitive, adventure)
	}
	plan.sealUnresolved = func() error {
		return server.closeUnresolvedRoomMatch(roomID, gameID, competitive, adventure)
	}
	return plan
}

// closeUnresolvedRoomMatch is the display-only close of a game whose durable
// outcome could not be proven. It returns the retained room to preparation and
// clears the captured session projection so members can start a new game, but
// removes no member, fabricates no result table and writes/voids no reward. The
// original battle is detached without finalizing its escrow, and the gate stays
// Unresolved so every later payment path remains closed.
func (server *Server) closeUnresolvedRoomMatch(roomID uint16, gameID uint32, competitive *competitiveRoomSettlementCommit, adventure *adventureRoomSettlementCommit) error {
	return runRoomActor(server, roomID, "close-unresolved-room-settlement", func() error {
		members := server.liveRoomMatchSessions(roomID, gameID)
		if state, exists := server.worldState().Room(roomID); exists && state.Snapshot().ActiveGameID == gameID {
			if _, err := server.worldState().FinishAbandonedMatch(roomID, gameID); err != nil {
				return err
			}
		}
		for _, member := range members {
			member.mu.Lock()
			if member.CurrentGameID == gameID {
				member.CurrentGameID = 0
				member.CurrentStageGameID = 0
				member.CurrentMapID = 0
			}
			member.mu.Unlock()
		}
		if competitive != nil && competitive.Battle != nil {
			if registered, err := server.competitiveBattle(gameID); err == nil && registered == competitive.Battle {
				server.removeCompetitiveBattle(gameID)
			}
		}
		if adventure != nil && adventure.Battle != nil {
			server.detachAdventureBattle(gameID, adventure.Battle)
		}
		if len(members) != 0 {
			// Real room push, not only a server-side projection: members keep
			// their seats and the client is told the room state changed. No
			// fabricated win/loss table is sent for an unknown outcome.
			server.broadcastRoomLobbyMutation(members[0].Profile.SectionID, roomID, false, "qqt_room_lobby_push_unresolved_settlement")
		}
		return nil
	})
}

// publishCommittedRoomSettlement finalizes an already durable room settlement.
// It projects the committed profiles, resets the captured room, emits the
// original result table once, and closes the original battle. It never writes
// competitive points, money, items or task progress; the durable transaction
// already did that.
func (server *Server) publishCommittedRoomSettlement(roomID uint16, gameID uint32, competitive *competitiveRoomSettlementCommit, adventure *adventureRoomSettlementCommit, watchers bool, profiles map[uint32]game.PlayerProfile) error {
	var display game.GameOverData
	switch {
	case competitive != nil && competitive.Battle != nil:
		display = committedCompetitiveDisplay(competitive.GameOver, competitive.Battle)
	case adventure != nil && adventure.Battle != nil:
		display = server.adventureRewardDisplay(adventure.GameOver, adventure.Battle)
	default:
		return fmt.Errorf("game %d has no captured result table to publish", gameID)
	}
	return runRoomActor(server, roomID, "publish-reconciled-room-settlement", func() error {
		state, exists := server.worldState().Room(roomID)
		current := exists && state.Snapshot().ActiveGameID == gameID
		if competitive != nil {
			if registered, err := server.competitiveBattle(gameID); err != nil || registered != competitive.Battle {
				current = false
			}
		} else if adventure != nil {
			if registered, err := server.adventureBattle(gameID); err != nil || registered != adventure.Battle {
				current = false
			}
		}
		members := server.liveRoomMatchSessions(roomID, gameID)
		for _, member := range members {
			profile, ok := profiles[member.UIN]
			if !ok {
				continue
			}
			member.mu.Lock()
			if member.CurrentGameID == gameID && member.RoomID == roomID {
				member.replaceProfile(profile)
				pendingProfile := clonePlayerProfile(profile)
				member.pendingProfile.Store(&pendingProfile)
			}
			member.mu.Unlock()
		}
		if current {
			if _, err := server.worldState().FinishAbandonedMatch(roomID, gameID); err != nil {
				return err
			}
			for _, member := range members {
				member.mu.Lock()
				if member.CurrentGameID == gameID {
					member.CurrentGameID = 0
					member.CurrentStageGameID = 0
					member.CurrentMapID = 0
				}
				member.mu.Unlock()
			}
		}
		recipients := make([]completedRoomRecipient, 0, len(members))
		for _, member := range members {
			if member.liveUIN.Load() == 0 || member.transportClosed.Load() {
				continue
			}
			template := member.packetTemplate()
			if len(template) == 0 {
				continue
			}
			packet, err := game.BuildLocalGameOverPushForRecipient(template, roomID, server.nextGameDataSequence(), display)
			if err != nil {
				server.log(logEvent{Level: "warn", Event: "reconciled_game_over_encode_failed", ConnectionID: member.connectionID, RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
				continue
			}
			recipients = append(recipients, completedRoomRecipient{session: member, uin: member.liveUIN.Load(),
				playerID: member.livePlayerID.Load(), roomID: member.liveRoomID.Load(), roomEpoch: member.udpRendezvousRoomEpoch.Load(),
				watchRoom: member.spectatingRoomID.Load(), packet: packet})
		}
		proof := make(map[uint32]roomCoinProof, len(profiles))
		for uin, profile := range profiles {
			proof[uin] = roomCoinProof{nickname: profile.Nickname}
		}
		if competitive != nil {
			server.publishCompetitiveRoomCoins(roomID, gameID, competitive.Battle, proof, members)
		} else if adventure != nil {
			server.publishAdventureRoomCoins(roomID, gameID, adventure.Battle, proof, members)
		}
		// The battle closure pays only its own pre-frozen deferred escrow and
		// is authorized by the committed decision. Do it before publishing the
		// result so the client's balance refresh sees the final ledger.
		if competitive != nil {
			server.removeCompetitiveBattle(gameID)
		} else if adventure != nil && adventure.Battle != nil {
			server.retireCommittedAdventureBattle(gameID, adventure.Battle)
		} else {
			server.removeAdventureBattle(gameID)
		}
		for _, recipient := range recipients {
			if !recipient.current() {
				continue
			}
			session := recipient.session
			server.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress, recipient.packet, "qqt_room_settlement_reconciled_result", recipient.current)
		}
		for uin := range profiles {
			server.scheduleCommittedCurrencyRefresh(uin)
		}
		if len(members) > 0 {
			server.broadcastRoomLobbyMutation(members[0].Profile.SectionID, roomID, false, "qqt_room_lobby_push_competitive_settled")
		}
		return nil
	})
}

// retryCommittedRoomReset finishes only the room transition of a settlement
// whose rewards already committed. It never rewrites a reward and never
// converts the decision into an abandonment.
func (server *Server) retryCommittedRoomReset(roomID uint16, gameID uint32, attempt int) {
	if server == nil || roomID == 0 || gameID == 0 {
		return
	}
	if attempt >= 4 {
		server.log(logEvent{Level: "error", Event: "room_finalize_reset_unresolved", RoomID: fmt.Sprint(roomID), GameID: gameID, Result: "rewards_committed_room_retained"})
		return
	}
	server.runAfter(roomSettlementReconcileDelay(attempt), func() {
		err := runRoomActor(server, roomID, "retry-committed-room-reset", func() error {
			state, exists := server.worldState().Room(roomID)
			if !exists || state.Snapshot().ActiveGameID != gameID {
				return nil
			}
			if _, resetErr := server.worldState().FinishAbandonedMatch(roomID, gameID); resetErr != nil {
				return resetErr
			}
			for _, member := range server.liveRoomMatchSessions(roomID, gameID) {
				member.mu.Lock()
				if member.CurrentGameID == gameID {
					member.CurrentGameID = 0
					member.CurrentStageGameID = 0
					member.CurrentMapID = 0
				}
				member.mu.Unlock()
			}
			return nil
		})
		if err != nil {
			server.retryCommittedRoomReset(roomID, gameID, attempt+1)
		}
	})
}

// retireDeniedRoomSettlement closes a permanently denied game without paying
// anything. It removes only the captured battle and never touches a room that
// already moved to another game, so the same room can start a fresh match.
func (server *Server) retireDeniedRoomSettlement(roomID uint16, gameID uint32, competitive *competitiveRoomSettlementCommit, adventure *adventureRoomSettlementCommit) error {
	return runRoomActor(server, roomID, "retire-denied-room-settlement", func() error {
		if state, exists := server.worldState().Room(roomID); exists && state.Snapshot().ActiveGameID == gameID {
			if _, err := server.worldState().FinishAbandonedMatch(roomID, gameID); err != nil {
				return err
			}
		}
		members := server.liveRoomMatchSessions(roomID, gameID)
		for _, member := range members {
			member.mu.Lock()
			if member.CurrentGameID == gameID {
				member.CurrentGameID = 0
				member.CurrentStageGameID = 0
				member.CurrentMapID = 0
			}
			member.mu.Unlock()
		}
		if competitive != nil {
			server.removeCompetitiveBattle(gameID)
		}
		if registered, err := server.adventureBattle(gameID); err == nil {
			// The abandoned decision closes the unpaid ledger and keeps every
			// already committed reward. No deferred courage/coin is paid here.
			if err = server.removeAdventureBattleIfCurrent(gameID, registered); err != nil {
				return err
			}
		}
		if len(members) > 0 {
			server.broadcastRoomLobbyMutation(members[0].Profile.SectionID, roomID, false, "qqt_room_lobby_push_competitive_settled")
		}
		return nil
	})
}
