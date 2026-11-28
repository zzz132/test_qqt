package itemdelivery

// Mine11 already has a protected 2..3 fork total in ApplyScopedSupply.
// Add the missing final supply only to Water11/12 admitted BOSS rounds.
func hasBossForkSupply(m Map, o Options) bool {
	return o.BossActive && m.BossAvailable && m.NativeRule == 1 && (m.ID == 11 || m.ID == 12)
}

func applyBossForkSupply(m Map, o Options, quota []Count) []Count {
	if !hasBossForkSupply(m, o) {
		return quota
	}
	result := make([]Count, 0, len(quota)+1)
	for _, count := range quota {
		if count.SceneID != 24 {
			result = append(result, count)
		}
	}
	// Replace existing forks after all multipliers; use an independent stream
	// so neither player count nor changes to other item rolls affect this total.
	random := newRandom(o.ItemSeed, m.ID, "boss-fork-supply/20261026")
	return append(result, Count{24, 2 + int(random.bounded(2))})
}
