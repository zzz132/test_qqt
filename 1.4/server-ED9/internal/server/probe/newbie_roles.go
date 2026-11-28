package probe

import (
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// adventureNewbieCount counts unique actual participants whose pre-settlement
// adventure balance is strictly below 2,000,000,000. Spectators and staff
// subscription sessions never enter the battle's original participant set.
func (server *Server) adventureNewbieCount(members []*connectionSession, battle *match.AdventureBattle) uint32 {
	seen := make(map[uint32]struct{}, len(members))
	var count uint32
	for _, member := range members {
		if member == nil || member.UIN == 0 {
			continue
		}
		if battle != nil && !battle.OriginalRewardParticipant(member.Profile.PlayerID, member.UIN) {
			continue
		}
		if _, duplicate := seen[member.UIN]; duplicate {
			continue
		}
		seen[member.UIN] = struct{}{}
		if game.NewbieIsNewbie(member.Profile.GameInfo.ExtPoint) {
			count++
		}
	}
	return count
}

// applyNewbieRoleRewardBonus is a separate multiplicative stage after the
// existing staff/personal bonus. It does not rewrite pet, GM or calendar
// formulas, and it is skipped entirely when the room has fewer than two
// newbies (enforced by the caller).
func applyNewbieRoleRewardBonus(role game.NewbieRole, reward uint32) uint32 {
	percent := game.NewbieAdventureExperienceBonusPercent(role)
	if percent == 0 {
		return reward
	}
	amount := uint64(reward) * uint64(100+percent) / 100
	return uint32(min(amount, uint64(^uint32(0))))
}
