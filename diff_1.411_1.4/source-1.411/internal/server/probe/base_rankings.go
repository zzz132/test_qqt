package probe

import (
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// Rank the round's own points before GM/account/item/pet/marriage bonuses.
// Keep the base divisor, short-round gate and per-round cap. The allowance
// measured in boosted daily earnings must not disadvantage a boosted account
// in a leaderboard that compares underlying activity.
func (server *Server) competitiveBaseRankingPoints(session *connectionSession, settlement competitiveSettlementCommit) uint32 {
	if settlement.ForfeitRewards || competitiveExperienceTooShort(server.competitiveRoundElapsed(session)) {
		return 0
	}
	points := server.observableCompetitivePoints(session, settlement.Points)
	rules := server.config.DailyPointRules
	if rules.PointDivisor > 1 {
		points /= rules.PointDivisor
	}
	elapsed := server.competitiveRoundElapsed(session)
	if settlement.PointCap > 0 && points > settlement.PointCap {
		points = settlement.PointCap
	}
	return saturatingAddUint32(points, server.competitiveSettlementSceneExperience(settlement, elapsed))
}

// Read original kill/rescue/pickup scores rather than dividing the displayed
// total: integer rounding and negative pet talents make inversion unreliable.
func adventureBaseRankingCourage(battle *match.AdventureBattle, playerID uint16, outcome game.GameResultCode) (uint32, error) {
	statistics, err := battle.PlayerStatistics(playerID)
	if err != nil {
		return 0, err
	}
	base := saturatingAddUint32(statistics.KillScore, statistics.RescueScore)
	base = saturatingAddUint32(base, statistics.RewardScore)
	numerator, denominator := adventureOutcomeMultiplier(outcome)
	if numerator < denominator {
		base = uint32((uint64(base)*numerator + denominator/2) / denominator)
	}
	return base, nil
}

// Excluding bonuses must not undo an existing prohibition/reduction, such as
// the ordinary pig's -100% courage talent. Positive pet bonuses never enter.
func adventureBaseCourageAfterPetReduction(base uint32, percent int32) uint32 {
	if percent >= 0 {
		return base
	}
	value := int64(base) + int64(base)*int64(percent)/100
	if value < 0 {
		return 0
	}
	return uint32(value)
}
