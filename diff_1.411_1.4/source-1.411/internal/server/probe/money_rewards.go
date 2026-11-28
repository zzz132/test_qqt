package probe

import (
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/match"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func (s *Server) moneyRewardConfig() moneyreward.Config {
	if s != nil && s.config.GMSettings != nil {
		return s.config.GMSettings.Snapshot().MoneyRewards.Clone()
	}
	return moneyreward.Default()
}
func (s *Server) competitiveMoneyPolicy(session *connectionSession) moneyreward.Competitive {
	if session != nil {
		if b, err := s.competitiveRewardBattle(session); err == nil && b != nil {
			if p, ok := b.ExperiencePolicy(); ok && p.Money != nil {
				return *p.Money
			}
		}
	}
	// Legacy test/in-process battles without a start snapshot never read live GM.
	return moneyreward.Default().Competitive
}
func (s *Server) competitiveMoneyAward(session *connectionSession, at time.Time, directRequested uint32) *persistence.MoneyAward {
	return &persistence.MoneyAward{Bucket: "competitive", Day: moneyreward.Day(at), DailyLimit: s.competitiveMoneyPolicy(session).DailyLimit, DirectRequested: directRequested}
}

// A share of the room's coin pool is credited at face value, after personal
// bonuses. Its original Boss allowance is doubled; daily and wallet limits
// remain unchanged and the committed receipt determines the displayed amount.
func (s *Server) finalCompetitiveMoney(session *connectionSession, settlement competitiveSettlementCommit, elapsed, personal uint32) (total, direct uint32) {
	if settlement.ForfeitRewards || session == nil || session.UIN == 0 {
		return 0, 0
	}
	ordinary := saturatingAddUint32(personal, s.dailyVictoryMoney(session, settlement, elapsed))
	var share uint32
	if battle, err := s.competitiveRewardBattle(session); err == nil {
		share = battle.DirectCoinShare(session.Profile.PlayerID, session.UIN)
	}
	if settlement.BossRound {
		limit := s.competitiveMoneyPolicy(session).BossRoundLimit
		ordinary = min(ordinary, limit)
		// The room share was doubled before division. Double only the original
		// direct allowance left after ordinary rewards; do not undo the bonus
		// by applying the old combined cap, or multiply ordinary rewards.
		remaining := limit - ordinary
		share = min(share, saturatingAddUint32(remaining, remaining))
	}
	total = saturatingAddUint32(ordinary, share)
	return total, total - min(total, ordinary)
}
func (s *Server) outcomeMoney(battle *match.CompetitiveBattle, result game.GameResultCode) uint32 {
	p := moneyreward.Default().Competitive
	if v, ok := battle.ExperiencePolicy(); ok && v.Money != nil {
		p = *v.Money
	}
	switch result {
	case game.GameResultWin:
		return p.Win
	case game.GameResultLoss:
		return p.Loss
	case game.GameResultDraw:
		return p.Draw
	}
	return 0
}

// Money covers all thirteen routes, independently of the smaller daily-courage
// selection pool. Only a formal route start can acquire a full-route payout.
func (s *Server) adventureMoneyPolicyForMap(mapID uint32) moneyreward.Adventure {
	route, ok := activities.AdventureRouteForStart(mapID)
	if !ok {
		return moneyreward.Adventure{}
	}
	return s.moneyRewardConfig().Adventure(route.ID)
}
