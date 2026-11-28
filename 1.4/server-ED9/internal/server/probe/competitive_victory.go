package probe

import (
	"fmt"
	"time"
)

func (server *Server) scheduleCompetitiveBossVictory(delivery tcpSequenceDelivery) {
	commit := *delivery.competitiveRoomSettlement
	roomID := commit.RoomID
	if roomID == 0 {
		// Synchronous internal callers have no captured transport room.
		roomID = sessionRoomActorID(delivery.session)
	}
	gameID := commit.Battle.GameID()
	// Do not cut off the native Boss countdown with the ordinary 750ms
	// elimination delay. Normal GAME_OVER settles earlier when received; this
	// fallback starts at Boss death and is never extended by drops or pickups.
	delay := competitiveBossVictoryConclusionDelay
	scheduled := time.Now()
	server.log(logEvent{Level: "info", Event: "competitive_boss_completion_scheduled", RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game=%d conclusion_ms=%d", gameID, delay.Milliseconds())})
	server.runAfter(delay, func() {
		if err := runRoomActor(server, roomID, "competitive-final-loot", func() error {
			// Resolve live membership, not the socket that reported the death.
			// Leaving/rejoining or starting a later round cannot settle it twice.
			active, err := server.competitiveBattle(gameID)
			if err != nil || active != commit.Battle {
				return nil
			}
			members := server.liveRoomMatchSessions(roomID, gameID)
			if len(members) == 0 {
				server.removeCompetitiveBattle(gameID)
				return nil
			}
			commit.Battle.CompleteBossVictoryGrace()
			server.log(logEvent{Level: "info", Event: "competitive_boss_pickup_closed", RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game=%d elapsed_ms=%d", gameID, time.Since(scheduled).Milliseconds())})
			started := time.Now()
			err = server.completeRoomResultOnRoomActor(roomID, gameID, &commit, nil, "qqt_competitive_boss_final_loot_settlement", false)
			server.log(logEvent{Level: "info", Event: "competitive_boss_settlement_attempt", RoomID: fmt.Sprint(roomID), Result: fmt.Sprintf("game=%d elapsed_ms=%d success=%t", gameID, time.Since(started).Milliseconds(), err == nil)})
			return err
		}); err != nil {
			server.log(logEvent{Level: "error", Event: "competitive_final_loot_settlement_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
		}
	})
}
