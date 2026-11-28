package mapdata

import "qqtang/internal/game/itemdelivery"

// Native rules without the ordinary item dispatcher retain their own supply.
// Derive kinds from configured ranges, not the random result of this round.
func (entry CompetitiveMap) OrdinaryBirdTransformationMask(boss bool) uint32 {
	m := itemdelivery.Map{ID: entry.ID, Family: entry.Family, NativeRule: entry.NativeRule}
	if len(entry.ResolvedWallItemRules) != 0 {
		for _, r := range entry.ResolvedWallItemRules {
			if r.Maximum > 0 && (r.ChancePercent == nil || *r.ChancePercent != 0) {
				m.BaseQuota = append(m.BaseQuota, itemdelivery.Count{SceneID: r.SceneID, Quantity: int(r.Maximum)})
			}
		}
	} else {
		for _, r := range entry.WallItemRules {
			if r.Maximum > 0 {
				m.BaseQuota = append(m.BaseQuota, itemdelivery.Count{SceneID: r.SceneID, Quantity: int(r.Maximum)})
			}
		}
	}
	return itemdelivery.OrdinaryBirdTransformationMask(m, boss)
}
