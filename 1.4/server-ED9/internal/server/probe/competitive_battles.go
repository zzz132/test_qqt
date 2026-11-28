package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
)

type competitiveTimeoutSchedule struct {
	RoomID       uint16
	GameID       uint32
	Duration     time.Duration
	ResultTimeMS uint32
}

func competitiveTimeoutTiming(roundDurationMS uint32) (time.Duration, uint32) {
	return time.Duration(roundDurationMS) * time.Millisecond, roundDurationMS
}

func (server *Server) replaceCompetitiveBattle(gameID, mapID uint32, arbitratorID uint16, participants []match.CompetitiveParticipant, config match.CompetitiveRuleConfig) error {
	battle, err := match.NewCompetitiveBattleWithRuleConfig(gameID, mapID, arbitratorID, participants, config)
	if err != nil {
		return err
	}
	if server.spectatorRewardChecksEnabled() {
		battle.EnableRewardAvailability()
	}
	// Freeze XP inputs before publishing the battle or sending GAME_BEGIN.
	battle.PinExperiencePolicy(time.Now(), func(at time.Time, mapID uint32, initial []match.CompetitiveParticipant) match.CompetitiveExperiencePolicySnapshot {
		snapshot := server.buildWorkbookExperiencePolicy(at, mapID, initial)
		if config.Objective == match.CompetitiveObjectiveBoss {
			snapshot = bossExperienceSnapshot(snapshot, config.BossID)
		}
		return snapshot
	})
	if err := server.freezePickupCaps(battle); err != nil {
		return err
	}
	server.battleMu.Lock()
	if server.competitiveBattles == nil {
		server.competitiveBattles = make(map[uint32]*match.CompetitiveBattle)
	}
	server.competitiveBattles[gameID] = battle
	server.battleMu.Unlock()
	server.activityRounds.Store(gameID, newActivityRound(battle))
	return nil
}

func (server *Server) competitiveBattle(gameID uint32) (*match.CompetitiveBattle, error) {
	server.battleMu.RLock()
	battle := server.competitiveBattles[gameID]
	server.battleMu.RUnlock()
	if battle == nil {
		return nil, fmt.Errorf("competitive game %d is not active", gameID)
	}
	return battle, nil
}

func (server *Server) removeCompetitiveBattle(gameID uint32) {
	server.activityRounds.Delete(gameID)
	server.stopCompetitiveAIRuntime(gameID)
	server.battleMu.Lock()
	if server.nativeDataHooks != nil {
		server.nativeDataHooks.CloseGame(gameID, "match_closed")
	}
	delete(server.competitiveBattles, gameID)
	delete(server.workbookDeliveries, gameID)
	server.battleMu.Unlock()
}

func (server *Server) scheduleCompetitiveTimeout(schedule competitiveTimeoutSchedule) {
	if schedule.RoomID == 0 || schedule.GameID == 0 || schedule.Duration <= 0 {
		return
	}
	server.log(logEvent{Level: "info", Event: "competitive_timeout_scheduled", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d_duration_%s", schedule.GameID, schedule.Duration)})
	deadline := time.Now().Add(schedule.Duration)
	server.runAfter(schedule.Duration, func() {
		server.log(logEvent{Level: "info", Event: "competitive_timeout_fired", RoomID: fmt.Sprint(schedule.RoomID), GameID: schedule.GameID, Result: fmt.Sprintf("late_ms_%d", max(int64(0), time.Since(deadline).Milliseconds()))})
		server.completeCompetitiveTimeout(schedule)
	})
}

func (server *Server) completeCompetitiveTimeout(schedule competitiveTimeoutSchedule) {
	queuedAt := time.Now()
	err := runRoomActor(server, schedule.RoomID, "competitive-timeout", func() error {
		server.log(logEvent{Level: "info", Event: "competitive_timeout_actor_entered", RoomID: fmt.Sprint(schedule.RoomID), GameID: schedule.GameID, Result: fmt.Sprintf("queue_ms_%d", time.Since(queuedAt).Milliseconds())})
		server.completeCompetitiveTimeoutOnRoomActor(schedule)
		return nil
	})
	if err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_timeout_actor_failed", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d", schedule.GameID), ErrorContext: err.Error()})
	}
}

func (server *Server) completeCompetitiveTimeoutOnRoomActor(schedule competitiveTimeoutSchedule) {
	battle, err := server.competitiveBattle(schedule.GameID)
	if err != nil {
		return
	}
	resolution, err := battle.ConcludeTimeout()
	if err != nil {
		server.log(logEvent{Level: "info", Event: "competitive_timeout_ignored", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d", schedule.GameID), ErrorContext: err.Error()})
		return
	}
	if !resolution.NewlyConcluded {
		if len(server.liveRoomMatchSessions(schedule.RoomID, schedule.GameID)) == 0 {
			server.removeCompetitiveBattle(schedule.GameID)
		}
		return
	}
	members := server.liveRoomMatchSessions(schedule.RoomID, schedule.GameID)
	if len(members) == 0 {
		server.removeCompetitiveBattle(schedule.GameID)
		return
	}
	resultTimeMS := schedule.ResultTimeMS
	if resultTimeMS == 0 {
		resultTimeMS = uint32(schedule.Duration / time.Millisecond)
	}
	gameOver := competitiveGameOverData(resultTimeMS, resolution)
	timeoutResult := "qqt_competitive_game_over_timeout_draw"
	if resolution.AllPlayersLost {
		timeoutResult = "qqt_competitive_game_over_timeout_cooperative_loss"
	} else if resolution.WinnerTeamID != 0 {
		timeoutResult = fmt.Sprintf("qqt_competitive_game_over_timeout_winner_team_%d", resolution.WinnerTeamID)
	}
	if err = server.completeRoomResultOnRoomActor(schedule.RoomID, schedule.GameID, &competitiveRoomSettlementCommit{GameOver: gameOver, Battle: battle, RoomID: schedule.RoomID}, nil, timeoutResult, false); err != nil {
		server.log(logEvent{Level: "error", Event: "competitive_timeout_completion_failed", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d", schedule.GameID), ErrorContext: err.Error()})
	}
}
