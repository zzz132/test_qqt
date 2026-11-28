package probe

import (
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Preserve the final-stage victory countdown instead of settling on the last
// NPC ACK. The arbitrator's validated normal GAME_OVER can finish sooner.
// This is a single fallback from final clear, never a second pickup window;
// activity drops, landing and pickups must not restart or extend it.
const adventureFinalConclusionDelay = 10 * time.Second

type adventureFinalVictorySchedule struct {
	gameID     uint32
	roomID     uint16
	clientTime uint32
	battle     *match.AdventureBattle
	x, y       uint16
	deathItems []game.GameItem
}

func adventureFinalGameOverData(battle *match.AdventureBattle, resolution match.AdventureFinalResolution, clientTime uint32) (game.GameOverData, error) {
	results := make([]game.GameResultData, 0, len(resolution.Players))
	for _, playerResult := range resolution.Players {
		statistics, err := battle.PlayerStatistics(playerResult.Participant.PlayerID)
		if err != nil {
			return game.GameOverData{}, err
		}
		outcome := game.GameResultLoss
		if playerResult.Won {
			outcome = game.GameResultWin
		}
		results = append(results, game.GameResultData{
			PlayerID: playerResult.Participant.PlayerID,
			Result:   outcome,
			Fields: (game.AdventureResultStatistics{
				KillCount: statistics.KillCount, KillScore: statistics.KillScore,
				RescueCount: statistics.RescueCount, RescueScore: statistics.RescueScore,
				RewardCount: statistics.RewardCount, RewardScore: statistics.RewardScore,
			}).GameResultFields(),
		})
	}
	data := game.GameOverData{Time: clientTime, Results: results, GameMode: game.SettlementGameModeAdventure}
	applyAdventureOutcomeCourageMultiplier(&data)
	return data, nil
}

func (server *Server) scheduleAdventureFinalVictory(schedule adventureFinalVictorySchedule) {
	server.dropAdventureCoins(schedule)
	server.dropAdventureActivities(schedule)
	server.log(logEvent{
		Level: "info", Event: "adventure_final_completion_scheduled",
		RoomID: strconv.FormatUint(uint64(schedule.roomID), 10),
		Result: "game_" + strconv.FormatUint(uint64(schedule.gameID), 10) + "_delay_" + adventureFinalConclusionDelay.String(),
	})
	server.runAfter(adventureFinalConclusionDelay, func() {
		server.completeAdventureFinalVictory(schedule)
	})
}

// completeAdventureFinalVictory resolves the room from the current live
// membership rather than from the connection that happened to trigger the
// final objective. Deferred completion therefore survives host/arbitrator
// migration and a closed trigger socket.
func (server *Server) completeAdventureFinalVictory(schedule adventureFinalVictorySchedule) {
	err := runRoomActor(server, schedule.roomID, "adventure-final-victory", func() error {
		server.completeAdventureFinalVictoryOnRoomActor(schedule)
		return nil
	})
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_final_victory_actor_failed", RoomID: fmt.Sprint(schedule.roomID), Result: fmt.Sprintf("game_%d", schedule.gameID), ErrorContext: err.Error()})
	}
}

func (server *Server) completeAdventureFinalVictoryOnRoomActor(schedule adventureFinalVictorySchedule) {
	members := server.liveRoomMatchSessions(schedule.roomID, schedule.gameID)
	if len(members) == 0 {
		server.removeAdventureBattle(schedule.gameID)
		return
	}
	resolution, err := schedule.battle.FinalizePendingVictory()
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_final_victory_finalize_failed", RoomID: fmt.Sprint(schedule.roomID), ErrorContext: err.Error()})
		return
	}
	if !resolution.NewlyConcluded && len(resolution.Players) == 0 {
		return
	}
	gameOver, err := adventureFinalGameOverData(schedule.battle, resolution, schedule.clientTime)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_final_victory_result_failed", RoomID: fmt.Sprint(schedule.roomID), ErrorContext: err.Error()})
		return
	}
	if after, deferred := server.deferAdventureDamageCompletion(members[0], schedule.battle, gameOver); deferred {
		after()
		return
	}
	server.applyAdventurePetCourageBonus(&gameOver, members, schedule.battle)
	if err := server.completeRoomResultOnRoomActor(schedule.roomID, schedule.gameID, nil, &adventureRoomSettlementCommit{GameOver: gameOver, Battle: schedule.battle}, "qqt_adventure_game_over_final_countdown_expired", false); err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_match_completion_failed", RoomID: fmt.Sprint(schedule.roomID), ErrorContext: err.Error()})
	}
}
