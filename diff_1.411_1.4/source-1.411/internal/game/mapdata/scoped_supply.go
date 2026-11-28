package mapdata

import (
	"fmt"

	"qqtang/internal/game/itemdelivery"
)

func (entry CompetitiveMap) applyScopedWallSupply(items []CompetitiveWallItem, seed uint32, capacity int) ([]CompetitiveWallItem, error) {
	m := itemdelivery.Map{ID: entry.ID, Family: entry.Family}
	if !itemdelivery.HasScopedSupply(m) {
		return items, nil
	}
	quota := make([]itemdelivery.Count, 0, len(items))
	for _, item := range items {
		quota = append(quota, itemdelivery.Count{SceneID: item.SceneID, Quantity: int(item.Quantity)})
	}
	quota = itemdelivery.ApplyScopedSupply(m, seed, quota)
	protected := 0
	other := make([]int16, len(quota))
	for i, q := range quota {
		if itemdelivery.IsScopedSupplyItem(m, q.SceneID) {
			protected += q.Quantity
		} else {
			other[i] = int16(q.Quantity)
		}
	}
	if protected > capacity {
		return nil, fmt.Errorf("map %d has %d wall cells, fewer than its required %d supply items", entry.ID, capacity, protected)
	}
	other = allocateWallItemQuantities(other, capacity-protected, seed^entry.ID^0x52770816)
	result := make([]CompetitiveWallItem, 0, len(quota))
	for i, q := range quota {
		quantity := other[i]
		if itemdelivery.IsScopedSupplyItem(m, q.SceneID) {
			quantity = int16(q.Quantity)
		}
		if quantity > 0 {
			result = append(result, CompetitiveWallItem{SceneID: q.SceneID, Quantity: quantity})
		}
	}
	return result, nil
}

// Legacy callers cannot return an error. An impossible fixed supply has no
// legal allocation; never fall back to the old, out-of-range item pool.
// Live starts, practice and battleengine use RollCompetitiveWallItems instead,
// whose error path rejects the round before emitting GAME_BEGIN.
func (entry CompetitiveMap) finalizeLegacyWallSupply(items []CompetitiveWallItem, seed uint32, capacity int) []CompetitiveWallItem {
	items = entry.doubleFieldWallItems(items, capacity, seed)
	result, err := entry.applyScopedWallSupply(items, seed, capacity)
	if err != nil {
		return nil
	}
	return result
}
