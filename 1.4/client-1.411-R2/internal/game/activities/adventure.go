package activities

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

const SourceAdventureCandy = "adventure_candy"
const SourceAdventureBox = "adventure_box"

// Adventure settings stay on the server. The legacy client receives only the
// shared quota rows; rule pages describe the effective per-route amounts.
type AdventureDropAmount struct {
	WeekendQuantities
	ChanceBPS uint32 `json:"chance_bps"`
	Quantity  uint32 `json:"quantity"`
}
type AdventureLevel struct {
	Difficulty uint32              `json:"difficulty"`
	Candy      AdventureDropAmount `json:"candy"`
	GiftBox    AdventureDropAmount `json:"gift_box"`
}
type AdventureRouteRule struct {
	RouteID uint32               `json:"route_id"`
	Enabled bool                 `json:"enabled"`
	Candy   *AdventureDropAmount `json:"candy,omitempty"`
	GiftBox *AdventureDropAmount `json:"gift_box,omitempty"`
	// Retained only to read old snapshots without rewriting their history.
	Levels []AdventureLevel `json:"levels,omitempty"`
}
type AdventureRule struct {
	Enabled        bool                 `json:"enabled"`
	MinRealPlayers uint32               `json:"min_real_players"`
	Routes         []AdventureRouteRule `json:"routes"`
}
type AdventureRouteInfo struct {
	ID       uint32 `json:"id"`
	Name     string `json:"name"`
	FirstMap uint32 `json:"first_map"`
	LastMap  uint32 `json:"last_map"`
}

var adventureRoutes = []AdventureRouteInfo{
	{1, "魔法王国1", 1601, 1606}, {2, "魔法王国2", 1607, 1611},
	{3, "机械王国", 1612, 1615}, {4, "黑龙王国", 1616, 1622},
	{5, "迷之森林", 1623, 1627}, {6, "迷之沙漠", 1628, 1632},
	{7, "迷之底", 1633, 1636}, {8, "风暴海湾", 1637, 1639},
	{9, "极昼平原", 1640, 1642}, {10, "怒风峡谷", 1643, 1645},
	{11, "守望山麓", 1646, 1648}, {12, "永冬之巅", 1649, 1650},
	{13, "迷失森林", 1800, 1804},
}

func AdventureRoutes() []AdventureRouteInfo {
	return append([]AdventureRouteInfo(nil), adventureRoutes...)
}
func AdventureRouteForStart(mapID uint32) (AdventureRouteInfo, bool) {
	for _, r := range adventureRoutes {
		if r.FirstMap == mapID {
			return r, true
		}
	}
	return AdventureRouteInfo{}, false
}

//go:embed adventure-defaults.json
var adventureDefaults []byte

func DefaultAdventureRule() *AdventureRule {
	var r AdventureRule
	if err := json.Unmarshal(adventureDefaults, &r); err != nil {
		panic(err)
	}
	return &r
}
func QuotaSource(source string) string {
	switch source {
	case SourceAdventureCandy:
		return SourceBoss5
	case SourceAdventureBox:
		return SourceBossHigh
	}
	return source
}
func (c Config) AdventureDrop(routeID uint32, source string) (DropRule, bool) {
	if c.Adventure == nil || !c.Adventure.Enabled {
		return DropRule{}, false
	}
	if source != SourceAdventureCandy && source != SourceAdventureBox {
		return DropRule{}, false
	}
	base, ok := c.Drop(QuotaSource(source))
	if !ok {
		return DropRule{}, false
	}
	for _, r := range c.Adventure.Routes {
		if r.RouteID == routeID && r.Enabled {
			candy, box, ok := r.Amounts()
			if !ok {
				return DropRule{}, false
			}
			amount := candy
			if source == SourceAdventureBox {
				amount = box
			}
			base.Source = source
			base.MinElapsedSeconds = 0 // Shared quota is not a shared BOSS timer.
			base.ChanceBPS = amount.ChanceBPS
			base.WeekendQuantities = amount.WeekendQuantities
			base.Quantity = amount.Quantity
			base.MinRealPlayers = c.Adventure.MinRealPlayers
			return base, true
		}
	}
	return DropRule{}, false
}
func (c Config) validateAdventure() error {
	a := c.Adventure
	if a == nil {
		return nil
	}
	bad := func(s string) error { return fmt.Errorf("探险%s: %w", s, ErrInvalid) }
	if a.MinRealPlayers < 1 || a.MinRealPlayers > 8 || len(a.Routes) > len(adventureRoutes) {
		return bad("人数或路线数无效")
	}
	if _, ok := c.Drop(SourceBoss5); !ok {
		return bad("必须配置首项材料的共享额度")
	}
	_, hasSecond := c.Drop(SourceBossHigh)
	known := map[uint32]bool{}
	for _, r := range adventureRoutes {
		known[r.ID] = true
	}
	seen := map[uint32]bool{}
	for _, r := range a.Routes {
		if !known[r.RouteID] || seen[r.RouteID] {
			return bad("路线无效或重复")
		}
		seen[r.RouteID] = true
		candy, box, ok := r.Amounts()
		if !ok || hasSecond != (r.GiftBox != nil || len(r.Levels) > 0) {
			return bad("路线材料须对应活动的共享额度池；旧配置须包含唯一的难度0")
		}
		amounts := []AdventureDropAmount{candy}
		if hasSecond {
			amounts = append(amounts, box)
		}
		if len(r.Levels) > 0 {
			// Validate archived-format imports before converting them. Do not
			// silently accept a broken matrix or select the first array element.
			if len(r.Levels) != 10 {
				return bad("旧配置须保留难度0至9")
			}
			seenLevels := map[uint32]bool{}
			for _, l := range r.Levels {
				if l.Difficulty > 9 || seenLevels[l.Difficulty] {
					return bad("旧配置难度无效或重复")
				}
				seenLevels[l.Difficulty] = true
				amounts = append(amounts, l.Candy, l.GiftBox)
			}
		}
		for _, d := range amounts {
			if d.ChanceBPS > 10000 || !d.WeekendQuantities.valid(d.Quantity) {
				return bad("概率须在0至100%，全队数量须在0至32")
			}
		}
	}
	return nil
}

// Amounts resolves the current route or the original difficulty-zero row.
// Ambiguous/malformed input never falls back to a different difficulty.
func (r AdventureRouteRule) Amounts() (AdventureDropAmount, AdventureDropAmount, bool) {
	if r.Candy != nil || r.GiftBox != nil {
		if r.Candy == nil || len(r.Levels) != 0 {
			return AdventureDropAmount{}, AdventureDropAmount{}, false
		}
		var second AdventureDropAmount
		if r.GiftBox != nil {
			second = *r.GiftBox
		}
		return *r.Candy, second, true
	}
	var zero *AdventureLevel
	for i := range r.Levels {
		if r.Levels[i].Difficulty == 0 {
			if zero != nil {
				return AdventureDropAmount{}, AdventureDropAmount{}, false
			}
			zero = &r.Levels[i]
		}
	}
	if zero == nil {
		return AdventureDropAmount{}, AdventureDropAmount{}, false
	}
	return zero.Candy, zero.GiftBox, true
}

// WithRouteAdventure returns a detached view. Database history and callers'
// snapshots keep all original levels; only a subsequent explicit save writes
// the route format as a new revision.
func (c Config) WithRouteAdventure() Config {
	if c.Adventure == nil {
		return c
	}
	a := *c.Adventure
	a.Routes = append([]AdventureRouteRule(nil), a.Routes...)
	for i, r := range a.Routes {
		if len(r.Levels) == 0 {
			continue
		}
		candy, box, ok := r.Amounts()
		if ok {
			a.Routes[i].Candy, a.Routes[i].GiftBox = &candy, &box
			a.Routes[i].Levels = nil
		}
	}
	c.Adventure = &a
	return c
}
