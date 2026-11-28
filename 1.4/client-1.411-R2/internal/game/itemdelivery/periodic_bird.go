package itemdelivery

// BirdTransformationPolicy is server-owned metadata. InitialCount describes
// existing wall/reserve objects; it is not a limit on subsequent 30s refills.
type BirdTransformationPolicy struct {
	Mask         uint32
	InitialCount uint16
}

// Keep each map's authored kinds. Scoped overrides already permit all seven
// ordinary transformations; Boss maps retain their narrower explicit pools.
func OrdinaryBirdTransformationMask(m Map, boss bool) uint32 {
	if m.NativeRule == 4 && IsBrawlMap(m.ID) {
		return BrawlSupplyFlag
	}
	if m.NativeRule != 1 && m.NativeRule != 4 {
		return 0
	}
	if m.NativeRule == 1 && m.Family == "desert" && UsesDesertRecycling(m.ID, boss) {
		if boss {
			return DesertSupplyFlag
		}
		return DesertSupplyFlag | desertTransformMask
	}
	if boss {
		return BossTransformationMask(m.ID)
	}
	var mask uint32
	if HasScopedSupply(m) {
		for _, id := range scopedTransformations {
			mask |= 1 << (id - 101)
		}
		return mask
	}
	for _, c := range m.BaseQuota {
		if c.Quantity > 0 && isTransformation(c.SceneID) {
			mask |= 1 << (c.SceneID - 101)
		}
	}
	return mask
}
