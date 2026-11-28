package activities

// AddStarfleeceWeekendQuantities fills only absent weekend totals on the four
// approved map/Boss rules. Explicit GM zeroes, disabled rules and all unrelated
// fields remain untouched; new defaults already contain these totals.
func (c *Config) AddStarfleeceWeekendQuantities() bool {
	if c.ID != StarfleeceActivityID || !c.DropEnabled || c.BossDrops == nil {
		return false
	}
	changed := false
	for bi := range c.BossDrops.Bosses {
		boss := &c.BossDrops.Bosses[bi]
		if !boss.Enabled {
			continue
		}
		for di := range boss.Drops {
			d := &boss.Drops[di]
			approved := (boss.BossID == "jie_prince" && (d.MapID == 217 || d.MapID == 311)) ||
				(boss.BossID == "golden_prince" && (d.MapID == 218 || d.MapID == 310))
			if !approved || !d.Enabled || d.ItemID != StarfleeceStarID || d.ChanceBPS == 0 || d.Quantity == 0 || d.Quantity > maxDropQuantity/2 {
				continue
			}
			if d.SaturdayQuantity == nil {
				quantity := d.Quantity * 2
				d.SaturdayQuantity = &quantity
				changed = true
			}
			if d.SundayQuantity == nil {
				quantity := d.Quantity * 2
				d.SundayQuantity = &quantity
				changed = true
			}
		}
	}
	return changed
}
