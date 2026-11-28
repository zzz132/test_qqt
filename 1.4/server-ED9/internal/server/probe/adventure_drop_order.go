package probe

import (
	"sort"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/game/petegg"
)

// Rank only after the weighted inventory and quantity/skill transformations
// have finished. Do not draw again or truncate lower-priority items here.
func adventureDropPriority(item mapdata.AdventureNPCDropItem) int {
	if item.ItemID == uint32(petegg.SceneID) || petegg.IsCard(item.ItemID) || item.Kind == "pet-card" {
		return 0
	}
	if reward, ok := sceneelement.NativeReward(sceneelement.ID(item.ItemID)); ok && reward.Kind == sceneelement.RewardMatchSugar {
		return 1
	}
	if moneyreward.IsGroundCoin(item.ItemID) {
		return 1
	}
	return 2
}

func prioritizeAdventureDropItems(selected []mapdata.AdventureNPCDropItem) []mapdata.AdventureNPCDropItem {
	ordered := append([]mapdata.AdventureNPCDropItem(nil), selected...)
	sort.SliceStable(ordered, func(i, j int) bool { return adventureDropPriority(ordered[i]) < adventureDropPriority(ordered[j]) })
	return ordered
}
