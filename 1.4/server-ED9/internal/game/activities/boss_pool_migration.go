package activities

// UpgradeHalloweenBossPools expands the original allow-list exactly once. The
// stable quota keys deliberately remain unchanged so existing daily counts and
// adventure pickups share the same ledgers across configuration revisions.
func (c *Config) UpgradeHalloweenBossPools() bool {
	if c.ID != HalloweenID || (c.BossDrops != nil && c.BossDrops.SchemaVersion >= 1) {
		return false
	}
	groups := []struct {
		source        string
		item          uint16
		chance, limit uint32
		ids           []string
	}{
		{SourceBoss5, CandyID, 4000, 6, []string{"sailor", "thief_griffin", "little_nian", "cristiano"}},
		{SourceBossHigh, GiftBoxID, 6000, 8, []string{"first_mate", "hook", "christmas_griffin", "ghost_griffin", "great_nian", "rooney"}},
	}
	legacy := c.BossDrops == nil
	if legacy {
		c.BossDrops = &BossDropConfig{}
	}
	for _, g := range groups {
		qi := -1
		for i := range c.DropSources {
			if c.DropSources[i].Source == g.source {
				qi = i
				break
			}
		}
		if qi < 0 {
			c.DropSources = append(c.DropSources, DropRule{Source: g.source, ItemID: g.item, ChanceBPS: g.chance, Quantity: 2, DailyLimit: g.limit, MinRealPlayers: 2})
			qi = len(c.DropSources) - 1
		}
		q := c.DropSources[qi]
		if legacy {
			// Preserve all legacy entries, including cross-tier or multiple-material overrides.
			seen := map[string]bool{}
			for _, id := range q.BossIDs {
				if seen[id] {
					continue
				}
				seen[id] = true
				bi := -1
				for i := range c.BossDrops.Bosses {
					if c.BossDrops.Bosses[i].BossID == id {
						bi = i
						break
					}
				}
				if bi < 0 {
					c.BossDrops.Bosses = append(c.BossDrops.Bosses, BossDropRule{BossID: id, Enabled: true, MinElapsedSeconds: q.MinElapsedSeconds, MinRealPlayers: q.MinRealPlayers})
					bi = len(c.BossDrops.Bosses) - 1
				}
				b := &c.BossDrops.Bosses[bi]
				b.Drops = append(b.Drops, BossDropItem{ID: g.source, Enabled: true, QuotaSource: g.source, ItemID: q.ItemID, ChanceBPS: q.ChanceBPS, Quantity: q.Quantity, WeekendQuantities: q.WeekendQuantities, MinRealPlayers: q.MinRealPlayers})
			}
		}
		for _, id := range g.ids {
			bi := -1
			for i := range c.BossDrops.Bosses {
				if c.BossDrops.Bosses[i].BossID == id {
					bi = i
					break
				}
			}
			if bi >= 0 && len(c.BossDrops.Bosses[bi].Drops) > 0 {
				continue
			} // Keep explicit GM rules and switches.
			if bi < 0 {
				c.BossDrops.Bosses = append(c.BossDrops.Bosses, BossDropRule{BossID: id})
				bi = len(c.BossDrops.Bosses) - 1
			}
			chance, quantity, minimum, weekend := q.ChanceBPS, q.Quantity, q.MinRealPlayers, q.WeekendQuantities
			if !legacy {
				chance = g.chance
				quantity = 2
				weekend = WeekendQuantities{}
			} // Old pool-only fields are not per-Boss rules.
			if minimum < 1 {
				minimum = 2
			}
			c.BossDrops.Bosses[bi] = BossDropRule{BossID: id, Enabled: true, MinElapsedSeconds: q.MinElapsedSeconds, MinRealPlayers: minimum, Drops: []BossDropItem{{ID: g.source, Enabled: true, QuotaSource: g.source, ItemID: q.ItemID, ChanceBPS: chance, Quantity: quantity, WeekendQuantities: weekend}}}
		}
		c.DropSources[qi].BossIDs = nil
		if c.DropSources[qi].PoolName == "" {
			c.DropSources[qi].PoolName = BossQuotaLabel(g.source)
		}
	}
	for i := range c.DropSources {
		if c.DropSources[i].Source == SourceCompetitive && c.DropSources[i].PoolName == "" {
			c.DropSources[i].PoolName = "竞技糖果池"
		}
	}
	c.BossDrops.SchemaVersion = 1
	return true
}
