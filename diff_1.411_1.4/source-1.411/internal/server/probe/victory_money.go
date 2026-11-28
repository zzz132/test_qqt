package probe

import (
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// This configured award is added after pet currency scaling. It shares the
// competitive/Boss daily money budget and the atomic settlement journal.
// The XP budget remains independent.
func (server *Server) dailyVictoryMoney(session *connectionSession, settlement competitiveSettlementCommit, elapsed uint32) uint32 {
	if settlement.ForfeitRewards || session == nil || session.UIN == 0 || settlement.Result != game.GameResultWin || elapsed == 0 {
		return 0
	}
	if server.contestPlanForRoom(session.RoomID) != nil || server.contest(session.CurrentGameID) != nil {
		return 0
	}
	battle, err := server.competitiveRewardBattle(session)
	if err != nil {
		return 0
	}
	policy, exists := battle.ExperiencePolicy()
	if !exists || !policy.Featured || policy.InitialHumans == 0 || policy.InitialHumans > 8 {
		return 0
	}
	if !settlement.BossVictory && policy.MinimumRoundSeconds > 0 && uint64(elapsed) <= uint64(policy.MinimumRoundSeconds)*1000 {
		return 0
	}
	eligible := false
	for _, participant := range battle.Participants() {
		if participant.Source == match.CompetitiveParticipantHuman && participant.UIN == session.UIN && participant.PlayerID == session.Profile.PlayerID {
			eligible = true
			break
		}
	}
	if !eligible || server.observableCompetitivePoints(session, 1) == 0 {
		return 0
	}
	return server.competitiveMoneyPolicy(session).FeaturedPerHuman * policy.InitialHumans
}
