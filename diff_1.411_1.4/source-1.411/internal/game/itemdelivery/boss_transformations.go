package itemdelivery

import (
	"slices"

	"qqtang/internal/clientdata/sceneelement"
)

// Only maps which already author transformations participate. In particular
// Jingyanggang, New Year and football must never acquire a new supply.
func BossTransformationPool(mapID uint32) []uint32 {
	switch mapID {
	case 11, 12:
		return []uint32{104, 107, 108, 110, 114}
	case 102, 104, 124:
		return []uint32{101, 104, 107, 108, 109, 110, 114}
	case 411, 510, 511, 512, 513:
		return []uint32{101, 104, 107, 108, 110}
	case 905, 906, 910:
		return []uint32{115}
	}
	return nil
}
func BossTransformationCount(mapID, seed uint32) int {
	if len(BossTransformationPool(mapID)) == 0 {
		return 0
	}
	return 2 + int(newRandom(seed, mapID, "boss-transform-supply/20261026").bounded(2))
}
func BossTransformationMask(mapID uint32) uint32 {
	var mask uint32
	for _, id := range BossTransformationPool(mapID) {
		mask |= 1 << (id - 101)
	}
	return mask
}
func hasBossTransformations(m Map, o Options) bool {
	return o.BossActive && m.BossAvailable && m.NativeRule == 1 && len(BossTransformationPool(m.ID)) != 0
}
func isTransformation(id uint32) bool {
	return sceneelement.IsTransformationPickup(sceneelement.ID(id))
}
func applyBossTransformations(m Map, o Options, quota []Count) []Count {
	// These alternate Prince arenas retain the original encounters' supply
	// rule. Their ordinary PvP rounds still use the authored desert pool.
	if o.BossActive && m.BossAvailable && (m.ID == 310 || m.ID == 311) {
		return slices.DeleteFunc(quota, func(c Count) bool { return isTransformation(c.SceneID) })
	}
	if !hasBossTransformations(m, o) {
		return quota
	}
	result := make([]Count, 0, len(quota)+3)
	for _, c := range quota {
		if !isTransformation(c.SceneID) {
			result = append(result, c)
		}
	}
	pool := BossTransformationPool(m.ID)
	rng := newRandom(o.ItemSeed, m.ID, "boss-transform-types/20261026")
	counts := map[uint32]int{}
	for n := BossTransformationCount(m.ID, o.ItemSeed); n > 0; n-- {
		counts[pool[rng.bounded(uint32(len(pool)))]]++
	}
	for _, id := range pool {
		if counts[id] > 0 {
			result = append(result, Count{id, counts[id]})
		}
	}
	return result
}
