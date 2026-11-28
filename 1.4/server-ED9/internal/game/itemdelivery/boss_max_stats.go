package itemdelivery

// These four ordinary-rule families need a per-round 3..7 supply of each
// maximum-stat pickup in an admitted BOSS match. Apply after generic BOSS and
// field scaling: the requested range is a final total, not another multiplier.
func hasBossMaxStatSupply(m Map, o Options) bool {
	if !o.BossActive || !m.BossAvailable || m.NativeRule != 1 {
		return false
	}
	switch m.Family {
	case "field", "mine", "snow", "water":
		return true
	default:
		return false
	}
}

func isMaxStatScene(id uint32) bool {
	return id == 6 || id == 7 || id == 8
}

func applyBossMaxStatSupply(m Map, o Options, quota []Count) []Count {
	if !hasBossMaxStatSupply(m, o) {
		return quota
	}
	result := make([]Count, 0, len(quota)+3)
	for _, count := range quota {
		if !isMaxStatScene(count.SceneID) {
			result = append(result, count)
		}
	}
	// A separate stream preserves all other items' authored rolls. Existing
	// maximum-stat entries are replaced, never duplicated or multiplied again.
	random := newRandom(o.ItemSeed, m.ID, "boss-max-stat-supply/20261016")
	for _, id := range []uint32{6, 7, 8} {
		result = append(result, Count{id, 3 + int(random.bounded(5))})
	}
	return result
}

func isFixedSupplyItem(m Map, o Options, id uint32) bool {
	return hasBossTransformations(m, o) && isTransformation(id) || IsScopedSupplyItem(m, id) || hasBossMaxStatSupply(m, o) && isMaxStatScene(id) || hasBossForkSupply(m, o) && id == 24
}
