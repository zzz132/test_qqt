package match

import "qqtang/internal/clientdata/sceneelement"

// Frozen only once, before GAME_BEGIN. Settlement still clamps actual awards.
type PickupCaps uint8

const (
	PickupCapMoney PickupCaps = 1 << iota
	PickupCapExperience
)

func (caps PickupCaps) Blocks(item uint32) bool {
	reward, ok := sceneelement.NativeReward(sceneelement.ID(item))
	return ok && ((reward.Kind == sceneelement.RewardMatchSugar && caps&PickupCapMoney != 0) ||
		(reward.Kind == sceneelement.RewardCompetitiveExperience && caps&PickupCapExperience != 0))
}
func (battle *CompetitiveBattle) PinPickupCaps(caps map[uint16]PickupCaps) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.pickupCaps != nil {
		return
	}
	battle.pickupCaps = make(map[uint16]PickupCaps, len(caps))
	for id, flags := range caps {
		if _, ok := battle.participantByID[id]; ok {
			battle.pickupCaps[id] = flags
		}
	}
}
func (battle *CompetitiveBattle) PickupCaps(player uint16) PickupCaps {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.pickupCaps[player]
}
