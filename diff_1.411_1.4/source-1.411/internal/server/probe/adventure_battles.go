package probe

import (
	"errors"
	"fmt"

	"qqtang/internal/game/match"
)

// replaceAdventureBattle publishes match state at server scope rather than on
// one TCP connection. Future room members can therefore share a GameID and the
// same elimination state. The current local room contributes one participant.
func (server *Server) replaceAdventureBattle(gameID, mapID uint32, arbitratorID uint16, participants []match.AdventureParticipant) error {
	battle, err := match.NewAdventureBattle(gameID, mapID, arbitratorID, participants)
	if err != nil {
		return err
	}
	if server.spectatorRewardChecksEnabled() {
		battle.EnableRewardAvailability()
	}
	if err = server.registerAdventureParticipants(gameID, participants); err != nil {
		return err
	}
	server.battleMu.Lock()
	defer server.battleMu.Unlock()
	if server.battles == nil {
		server.battles = make(map[uint32]*match.AdventureBattle)
	}
	server.battles[gameID] = battle
	return nil
}

func (server *Server) replaceAdventureBattleWithStage(gameID, mapID, itemSeed, expectedNPCDeaths uint32, arbitratorID uint16, participants []match.AdventureParticipant) error {
	battle, err := match.NewAdventureBattleWithStage(gameID, mapID, itemSeed, expectedNPCDeaths, arbitratorID, participants)
	if err != nil {
		return err
	}
	if server.spectatorRewardChecksEnabled() {
		battle.EnableRewardAvailability()
	}
	if err = server.registerAdventureParticipants(gameID, participants); err != nil {
		return err
	}
	server.battleMu.Lock()
	defer server.battleMu.Unlock()
	if server.battles == nil {
		server.battles = make(map[uint32]*match.AdventureBattle)
	}
	server.battles[gameID] = battle
	return nil
}

func (server *Server) removeAdventureBattle(gameID uint32) {
	if err := server.removeAdventureBattleIfCurrent(gameID, nil); err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_deferred_settlement_failed", Result: fmt.Sprint(gameID), ErrorContext: err.Error()})
	}
}

// The ordinary wrapper retains its old logging and signature. A captured
// recovery continuation also needs the actual deferred-ledger write failure,
// and must not remove a different battle registered under the same ID.
func (server *Server) removeAdventureBattleIfCurrent(gameID uint32, expected *match.AdventureBattle) error {
	server.battleMu.RLock()
	battle := server.battles[gameID]
	server.battleMu.RUnlock()
	if expected != nil && battle != expected {
		return nil
	}
	if battle != nil {
		// The deferred courage/coin ledger is a separate payment route for the
		// same game. It may run only for a genuinely open or already committed
		// game, and never after an abandonment decision. Every gate error is
		// propagated: an existing decision must not be mistaken for permission.
		if err := server.settleCapturedAdventureEscrow(gameID, battle); err != nil {
			return err
		}
	}
	server.finishContest(gameID, "quit")
	server.battleMu.Lock()
	defer server.battleMu.Unlock()
	if expected != nil && server.battles[gameID] != expected {
		return nil
	}
	if server.nativeDataHooks != nil {
		server.nativeDataHooks.CloseGame(gameID, "match_closed")
	}
	delete(server.battles, gameID)
	server.activityRounds.Delete(gameID)
	return nil
}

// retireCommittedAdventureBattle closes the captured battle of a game whose
// settlement already committed. If finalizing the pre-frozen deferred escrow
// fails, the close is retried: the game is paid, so losing that pending ledger
// (or leaving the battle as an open terminal) is not acceptable. No reward is
// recomputed.
func (server *Server) retireCommittedAdventureBattle(gameID uint32, battle *match.AdventureBattle) {
	if battle == nil {
		server.removeAdventureBattle(gameID)
		return
	}
	if err := server.removeAdventureBattleIfCurrent(gameID, battle); err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_deferred_settlement_failed", Result: fmt.Sprint(gameID), ErrorContext: err.Error()})
		server.retryCommittedAdventureBattleRemoval(gameID, battle, 1)
	}
}

func (server *Server) retryCommittedAdventureBattleRemoval(gameID uint32, battle *match.AdventureBattle, attempt int) {
	if attempt > roomSettlementReconcileAttempts {
		server.log(logEvent{Level: "error", Event: "adventure_deferred_settlement_unresolved", Result: fmt.Sprint(gameID), ErrorContext: "escrow finalize still failing after bounded retries"})
		return
	}
	server.runAfter(roomSettlementReconcileDelay(attempt), func() {
		if err := server.removeAdventureBattleIfCurrent(gameID, battle); err != nil {
			server.log(logEvent{Level: "error", Event: "adventure_deferred_settlement_failed", Result: fmt.Sprint(gameID), ErrorContext: err.Error()})
			server.retryCommittedAdventureBattleRemoval(gameID, battle, attempt+1)
		}
	})
}

// detachAdventureBattle removes only the registry entry of the captured
// battle. It is used exclusively after a terminal Unresolved decision: the
// unpaid ledger rows stay untouched for later recovery (never silently paid,
// never marked voided) and the room can start a new game without waiting.
func (server *Server) detachAdventureBattle(gameID uint32, expected *match.AdventureBattle) {
	server.battleMu.Lock()
	defer server.battleMu.Unlock()
	current := server.battles[gameID]
	if current == nil || (expected != nil && current != expected) {
		return
	}
	delete(server.battles, gameID)
}

// finalizeCapturedAdventureEscrow is the only deferred-ledger payment route.
// A pending game (ordinary completion) and an already committed game (its paid
// plan) finish the escrow; a claimed or abandoned game never does. The gate
// read lease is held until the ledger transaction returned, so the decision
// cannot land between the check and the write.
func (server *Server) settleCapturedAdventureEscrow(gameID uint32, battle *match.AdventureBattle) error {
	gate, err := server.beginRoomSettlementEscrowFinalize(gameID, battle)
	if err != nil {
		if errors.Is(err, errRoomSettlementAbandoned) {
			// Permanently denied. Close the unpaid ledger so a later cleanup
			// cannot pay courage/coins for this game; already paid rewards stay.
			if voidErr := server.voidUnpaidRoomSettlement(gameID); voidErr != nil {
				return voidErr
			}
			server.log(logEvent{Level: "error", Event: "adventure_deferred_reward_voided", GameID: gameID, Result: "abandoned_settlement_not_finalized"})
			return nil
		}
		return err
	}
	defer releaseRoomSettlementRead(gate)
	return server.finalizeDeferredAdventureRewards(gameID, battle)
}

func (server *Server) adventureBattle(gameID uint32) (*match.AdventureBattle, error) {
	if gameID == 0 {
		return nil, fmt.Errorf("adventure game ID is zero")
	}
	server.battleMu.RLock()
	battle := server.battles[gameID]
	server.battleMu.RUnlock()
	if battle == nil {
		return nil, fmt.Errorf("adventure battle %d is not active", gameID)
	}
	return battle, nil
}
