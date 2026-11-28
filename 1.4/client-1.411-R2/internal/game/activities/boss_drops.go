package activities

import (
	"fmt"
	"regexp"
	"strings"
)

// A nil table preserves legacy grouped rules. An explicit empty table disables
// all competitive Boss drops without changing adventure or account counters.
type BossDropConfig struct {
	SchemaVersion uint32         `json:"schema_version,omitempty"`
	Ground        bool           `json:"ground,omitempty"`
	Bosses        []BossDropRule `json:"bosses"`
}
type BossDropRule struct {
	MinElapsedSeconds uint32         `json:"min_elapsed_seconds,omitempty"`
	BossID            string         `json:"boss_id"`
	Enabled           bool           `json:"enabled"`
	MinRealPlayers    uint32         `json:"min_real_players"`
	Drops             []BossDropItem `json:"drops"`
}
type BossDropItem struct {
	WeekendQuantities
	MapID       uint32 `json:"map_id,omitempty"`
	ID          string `json:"id"`
	Enabled     bool   `json:"enabled"`
	QuotaSource string `json:"quota_source"`
	ItemID      uint16 `json:"item_id"`
	ChanceBPS   uint32 `json:"chance_bps"`
	Quantity    uint32 `json:"quantity"`
	// Zero inherits the Boss minimum. An override preserves legacy rules whose
	// two quota groups used different minimums for the same Boss.
	MinRealPlayers uint32 `json:"min_real_players,omitempty"`
}

var bossDropIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,31}$`)

func BossDropSource(bossID, entryID string) string { return "boss:" + bossID + ":" + entryID }
func (c Config) bossDrop(source string) (DropRule, bool) {
	if c.BossDrops == nil {
		return DropRule{}, false
	}
	for _, b := range c.BossDrops.Bosses {
		if !b.Enabled {
			continue
		}
		for _, e := range b.Drops {
			if !e.Enabled || source != BossDropSource(b.BossID, e.ID) {
				continue
			}
			for _, q := range c.DropSources {
				if q.Source != e.QuotaSource {
					continue
				}
				minimum := b.MinRealPlayers
				if e.MinRealPlayers != 0 {
					minimum = e.MinRealPlayers
				}
				return DropRule{WeekendQuantities: e.WeekendQuantities, MapID: e.MapID, MinElapsedSeconds: b.MinElapsedSeconds, Source: source, ItemID: e.ItemID, ChanceBPS: e.ChanceBPS, Quantity: e.Quantity, DailyLimit: q.DailyLimit, MinRealPlayers: minimum}, true
			}
		}
	}
	return DropRule{}, false
}
func (c Config) QuotaSource(source string) string {
	if c.BossDrops != nil {
		for _, b := range c.BossDrops.Bosses {
			for _, e := range b.Drops {
				if source == BossDropSource(b.BossID, e.ID) {
					return e.QuotaSource
				}
			}
		}
	}
	for _, d := range c.DropSources {
		if d.Source == source && d.QuotaSource != "" {
			return d.QuotaSource
		}
	}
	return QuotaSource(source)
}

// BossSources resolves only this encounter. Explicit rules never stack with
// legacy groups, including when a Boss or every one of its entries is disabled.
func (c Config) BossSources(bossID string) []string {
	out := []string{}
	if c.BossDrops != nil {
		for _, b := range c.BossDrops.Bosses {
			if b.BossID != bossID || !b.Enabled {
				continue
			}
			for _, e := range b.Drops {
				if e.Enabled {
					out = append(out, BossDropSource(bossID, e.ID))
				}
			}
		}
		return out
	}
	for _, d := range c.DropSources {
		if d.Source != SourceBoss5 && d.Source != SourceBossHigh {
			continue
		}
		for _, id := range d.BossIDs {
			if id == bossID {
				out = append(out, d.Source)
				break
			}
		}
	}
	return out
}
func (c Config) BossSourcesForMap(bossID string, mapID uint32) []string {
	sources := c.BossSources(bossID)
	matched := sources[:0]
	for _, source := range sources {
		if drop, ok := c.Drop(source); ok && (drop.MapID == 0 || drop.MapID == mapID) {
			matched = append(matched, source)
		}
	}
	return matched
}

func (c Config) validateBossDrops() error {
	if c.BossDrops == nil {
		return nil
	}
	bad := func(s string) error { return fmt.Errorf("逐BOSS掉落%s: %w", s, ErrInvalid) }
	if c.Kind == "lottery" || len(c.BossDrops.Bosses) > 32 {
		return bad("类型或数量")
	}
	bosses := map[string]bool{}
	for _, b := range c.BossDrops.Bosses {
		if b.MinElapsedSeconds > 900 || !bossDropIDPattern.MatchString(b.BossID) || bosses[b.BossID] || b.MinRealPlayers < 1 || b.MinRealPlayers > 8 || len(b.Drops) > 8 {
			return bad("BOSS编号、真人数或条目数量")
		}
		bosses[b.BossID] = true
		ids := map[string]bool{}
		totals := map[uint32][3]uint32{}
		for _, e := range b.Drops {
			if !bossDropIDPattern.MatchString(e.ID) || ids[e.ID] || e.ItemID == 0 || e.ChanceBPS > 10000 || !e.WeekendQuantities.valid(e.Quantity) || e.MinRealPlayers > 8 || e.MapID > 65535 {
				return bad("材料条目")
			}
			ids[e.ID] = true
			if e.QuotaSource != SourceBoss5 && e.QuotaSource != SourceBossHigh {
				return bad("额度池")
			}
			if _, ok := c.Drop(e.QuotaSource); !ok {
				return bad("缺少共享每日额度")
			}
			if e.Enabled {
				totalsForMap := totals[e.MapID]
				for day, quantity := range e.WeekendQuantities.totals(e.Quantity) {
					totalsForMap[day] += quantity
				}
				totals[e.MapID] = totalsForMap
			}
		}
		common := totals[0]
		delete(totals, 0)
		for day, quantity := range common {
			if quantity > maxDropQuantity {
				return bad("平日、周六、周日每只BOSS全队投放总量各最多32个")
			}
			for _, specific := range totals {
				if quantity+specific[day] > maxDropQuantity {
					return bad("平日、周六、周日每张地图每只BOSS全队投放总量各最多32个")
				}
			}
		}
	}
	return nil
}
func isBossDropSource(source string) bool { return strings.HasPrefix(source, "boss:") }

// Labels identify quotas rather than promising that a pool contains one item.
func BossQuotaLabel(source string) string {
	if source == SourceBoss5 {
		return "挑战糖果池"
	}
	if source == SourceBossHigh {
		return "挑战礼盒池"
	}
	return source
}

func (c Config) PoolLabel(source string) string {
	for _, q := range c.DropSources {
		if q.Source == source && q.PoolName != "" {
			return q.PoolName
		}
	}
	return BossQuotaLabel(source)
}
