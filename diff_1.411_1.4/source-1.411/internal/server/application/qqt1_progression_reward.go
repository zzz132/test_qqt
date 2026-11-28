package application

import "math"

const (
	AdventureProgressionBonusLimit   int64  = 1_000_000_000
	CompetitiveProgressionBonusLimit uint32 = 1_000_000
)

// AdventureProgressionReward is applied to a positive, final match award,
// after ordinary bonuses and time reductions. Penalty bases never enter it.
// Eligibility uses the durable balance before this settlement, including a
// negative courage balance. Crossing the limit does not split the award.
func AdventureProgressionReward(balance int64, award uint32) uint32 {
	if balance >= AdventureProgressionBonusLimit {
		return award
	}
	return uint32(min(uint64(award)*2, uint64(math.MaxUint32)))
}

// CompetitiveProgressionReward leaves picked-up points at face value. It runs
// before the existing account/daily caps, not on money, base rankings or GM
// grants. The application service calls it using its freshly loaded profile.
func CompetitiveProgressionReward(balance, award, scenePoints uint32) uint32 {
	if balance >= CompetitiveProgressionBonusLimit {
		return award
	}
	eligible := award - min(award, scenePoints)
	return uint32(min(uint64(award)+uint64(eligible), uint64(math.MaxUint32)))
}
