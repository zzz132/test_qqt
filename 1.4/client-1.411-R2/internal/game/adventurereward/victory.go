package adventurereward

// PartyBonusPercent keeps callers without trusted damage observations on the
// frozen mentoring award. Missing damage is unknown, not a zero-valued ranking.
func PartyBonusPercent(humans, lowLevels uint32) uint32 {
	return MentoringAndDamageBonusPercent(humans, lowLevels, nil)
}

// MentoringAndDamageBonusPercent adds each below-33 starter's 10% and, only
// when known, this participant's highest-positive-damage 10% against one base.
// nil means unavailable; false means a known non-leader. Positive tied leaders
// can each receive true; an all-zero/missing observation must never yield true.
func MentoringAndDamageBonusPercent(humans, lowLevels uint32, highestDamage *bool) uint32 {
	if humans == 0 || humans > 8 || lowLevels > humans {
		return 0
	}
	percent := 10 * lowLevels
	if highestDamage != nil && *highestDamage {
		percent += 10
	}
	return min(uint32(40), percent)
}
