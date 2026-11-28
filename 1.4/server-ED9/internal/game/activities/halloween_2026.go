package activities

import "encoding/json"

// HalloweenAdventureRule preserves configured amounts for permitted sources.
// Other materials have zero probability; route switches stay editable in GM.
func HalloweenAdventureRule(a *AdventureRule) *AdventureRule {
	if a == nil {
		a = DefaultAdventureRule()
	}
	c := (Config{Adventure: a}).WithRouteAdventure()
	a = c.Adventure
	// Some GM snapshots contain only selected routes. Add missing definitions
	// before applying this period's whitelist, preserving existing amounts.
	seen := map[uint32]bool{}
	for _, r := range a.Routes {
		seen[r.RouteID] = true
	}
	for _, r := range DefaultAdventureRule().Routes {
		if !seen[r.RouteID] {
			a.Routes = append(a.Routes, r)
		}
	}
	for i := range a.Routes {
		r := &a.Routes[i]
		candy := r.RouteID == 1 || r.RouteID == 3 || r.RouteID == 12
		box := r.RouteID == 4 || r.RouteID == 13
		r.Enabled = candy || box
		if !candy {
			r.Candy.ChanceBPS = 0
		}
		if !box {
			r.GiftBox.ChanceBPS = 0
		}
	}
	return a
}

// ApplyHalloween2026Rules is a one-time release update, not a read-time
// override. Later GM saves must remain authoritative across restarts.
func ApplyHalloween2026Rules(c Config) Config {
	if c.ID != HalloweenID {
		return c
	}
	raw, _ := json.Marshal(c)
	var out Config
	_ = json.Unmarshal(raw, &out)
	want := DefaultConfigs()[0]
	out.StartsAt, out.EarnEndsAt, out.ClaimEndsAt, out.CleanupAt = want.StartsAt, want.EarnEndsAt, want.ClaimEndsAt, want.CleanupAt
	out.Description = want.Description
	out.Login, out.Buy, out.Convert = want.Login, want.Buy, want.Convert
	out.CleanupItemIDs = want.CleanupItemIDs
	// Retain the existing offer IDs so a prior claim cannot be claimed twice.
	out.Offers = want.Offers
	for _, d := range want.DropSources {
		found := false
		for i := range out.DropSources {
			if out.DropSources[i].Source == d.Source {
				old := &out.DropSources[i]
				old.ItemID = d.ItemID
				old.BossIDs = d.BossIDs
				old.MinElapsedSeconds = d.MinElapsedSeconds
				if d.Source == SourceCompetitive {
					old.DelayMinSeconds = 120
					old.DelayMaxSeconds = 120
				}
				found = true
				break
			}
		}
		if !found {
			out.DropSources = append(out.DropSources, d)
		}
	}
	carrier := out.CarrierSettings()
	carrier.CompetitiveDelaySeconds = 120
	out.Carrier = &carrier
	out.Adventure = HalloweenAdventureRule(out.Adventure)
	// Expand missing encounters without overwriting explicit GM drops or switches.
	out.UpgradeHalloweenBossPools()
	// Keep this release's confirmed five-HP duration gate even if the pool
	// migration already ran. This release migration itself only runs once.
	for i := range out.BossDrops.Bosses {
		b := &out.BossDrops.Bosses[i]
		for _, expected := range want.BossDrops.Bosses {
			if b.BossID == expected.BossID && expected.MinElapsedSeconds > 0 {
				b.MinElapsedSeconds = expected.MinElapsedSeconds
			}
		}
	}
	return out
}

func (d DropRule) AllowsElapsedMilliseconds(elapsed uint32) bool {
	return d.MinElapsedSeconds == 0 || uint64(elapsed) > uint64(d.MinElapsedSeconds)*1000
}
