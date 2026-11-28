package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
)

type adventureTimeoutSchedule struct {
	RoomID   uint16
	GameID   uint32
	Battle   *match.AdventureBattle
	Deadline time.Time
	Stage    uint64
}

func (server *Server) scheduleAdventureTimeout(schedule adventureTimeoutSchedule) {
	if schedule.RoomID == 0 || schedule.GameID == 0 || schedule.Battle == nil {
		return
	}
	server.log(logEvent{Level: "info", Event: "adventure_timeout_scheduled", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d_limit_%s", schedule.GameID, schedule.Battle.TimeLimit())})
	// Capture the stage deadline: even a delayed previous-stage callback must
	// not settle the next stage. Its own timer is armed after each transition.
	if schedule.Stage == 0 || schedule.Deadline.IsZero() {
		schedule.Stage, schedule.Deadline = schedule.Battle.StageClock()
	}
	server.runAfter(time.Until(schedule.Deadline), func() {
		server.completeAdventureTimeout(schedule, time.Now())
	})
}

func (server *Server) completeAdventureTimeout(schedule adventureTimeoutSchedule, now time.Time) {
	err := runRoomActor(server, schedule.RoomID, "adventure-timeout", func() error {
		return server.completeAdventureTimeoutOnRoomActor(schedule, now)
	})
	if err != nil {
		server.log(logEvent{Level: "error", Event: "adventure_timeout_completion_failed", RoomID: fmt.Sprint(schedule.RoomID), Result: fmt.Sprintf("game_%d", schedule.GameID), ErrorContext: err.Error()})
	}
}

func (server *Server) completeAdventureTimeoutOnRoomActor(schedule adventureTimeoutSchedule, now time.Time) error {
	battle, err := server.adventureBattle(schedule.GameID)
	if err != nil || battle != schedule.Battle {
		return nil // A removed/replaced battle's timer cannot affect a new match.
	}
	stage, deadline := battle.StageClock()
	if (schedule.Stage != 0 && stage != schedule.Stage) ||
		(!schedule.Deadline.IsZero() && !deadline.Equal(schedule.Deadline)) {
		return nil // A previous stage's timer cannot end the current stage.
	}
	resolution, err := battle.ConcludeTimeout(now)
	if err != nil || !resolution.NewlyConcluded {
		return err
	}
	members := server.liveRoomMatchSessions(schedule.RoomID, schedule.GameID)
	if len(members) == 0 {
		server.removeAdventureBattle(schedule.GameID)
		return nil
	}
	gameOver, err := adventureFinalGameOverData(battle, resolution, battle.ElapsedMilliseconds())
	if err != nil {
		return err
	}
	if after, deferred := server.deferAdventureDamageCompletion(members[0], battle, gameOver); deferred {
		after()
		return nil
	}
	server.applyAdventurePetCourageBonus(&gameOver, members, battle)
	return server.completeRoomResultOnRoomActor(schedule.RoomID, schedule.GameID, nil, &adventureRoomSettlementCommit{GameOver: gameOver, Battle: battle}, "qqt_adventure_game_over_timeout_all_players_lost", false)
}
