package probe

import "qqtang/internal/protocol/game"

// Apply the shared role policy to personal experience and courage. Collected
// scene experience is still appended at face value by the caller.
func applyStaffFinalRewardBonus(identity uint32, reward uint32) uint32 {
	if game.StaffExperienceBonusPercent(identity) == 0 {
		return reward // plain diamond already enters the legacy account stage
	}
	return applyPersonalIdentityRewardBonus(identity, reward)
}

func applyPersonalIdentityRewardBonus(identity uint32, reward uint32) uint32 {
	amount := uint64(reward) * uint64(100+game.PersonalIdentityExperienceBonusPercent(identity)) / 100
	return uint32(min(amount, uint64(^uint32(0))))
}

func applyStaffSettlementRewardBonus(identity, reward uint32, short bool) uint32 {
	if short {
		// Preserve the pre-existing short-round exclusion of diamond bonuses.
		identity &^= uint32(game.IdentityPurpleDiamond)
	}
	return applyStaffFinalRewardBonus(identity, reward)
}
