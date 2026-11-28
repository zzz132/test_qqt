package probe

import (
	"qqtang/internal/game/mapdata"
)

// Keep the advertised NPC inventory, wall inventory and death admission on the
// same deterministic policy. A room's rule is frozen in its battle after start.
func (server *Server) adventureStageRuleForSession(session *connectionSession, mapID uint32) (mapdata.AdventureStageRule, bool) {
	stage, ok := server.adventureStageRule(mapID)
	if !ok || session == nil {
		return stage, ok
	}
	ordinary := server.contestPlanForRoom(session.RoomID) == nil && server.contest(session.CurrentGameID) == nil
	var difficulty byte
	if battle, err := server.adventureBattle(session.CurrentGameID); err == nil {
		difficulty = battle.Difficulty()
	} else if session.RoomID != 0 {
		difficulty = server.roomSignupSnapshot(session.RoomID).Settings.AdventureDifficulty
	}
	stage = stage.WithDropQuantityBonuses(difficulty, ordinary)
	if !ordinary {
		stage = stage.WithContestSAPetDropBonus()
	}
	return stage, true
}
