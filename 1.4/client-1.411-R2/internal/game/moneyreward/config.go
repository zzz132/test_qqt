package moneyreward

import (
	"fmt"
	"time"
)

var Beijing = time.FixedZone("Asia/Shanghai", 8*60*60)

// Keep the same N bound for current direct awards and historical ground coins.
const MaxGroundN uint32 = 8

// Applied only to the server-owned direct settlement amount, never currency
// purchases, activity pickups, ordinary win/loss rewards or persisted receipts.
const DirectCoinMultiplier uint32 = 2
const GroundCoinID uint32 = 34991
const GroundGoldCoinID uint32 = 34992

func IsGroundCoin(id uint32) bool { return id == GroundCoinID || id == GroundGoldCoinID }

func Day(at time.Time) string { return at.In(Beijing).Format("2006-01-02") }

type Competitive struct {
	DailyLimit       uint32 `json:"daily_limit"`
	BossRoundLimit   uint32 `json:"boss_round_limit"`
	Win              uint32 `json:"win"`
	Loss             uint32 `json:"loss"`
	Draw             uint32 `json:"draw"`
	FeaturedPerHuman uint32 `json:"featured_per_human"`
}
type Config struct {
	Competitive         Competitive       `json:"competitive"`
	AdventureDailyLimit uint32            `json:"adventure_daily_limit"`
	AdventureRoundLimit uint32            `json:"adventure_round_limit"`
	Routes              map[uint32]uint32 `json:"routes,omitempty"`
	GroundRoutes        map[uint32]uint32 `json:"ground_routes,omitempty"`
	AdventureCoinRoutes map[uint32]uint32 `json:"adventure_coin_routes,omitempty"`
}

func Default() Config {
	return Config{Competitive: Competitive{50000, 2000, 50, 25, 30, 100}, AdventureDailyLimit: 50000, AdventureRoundLimit: 5000,
		AdventureCoinRoutes: defaultAdventureCoinRoutes()}
}

func defaultAdventureCoinRoutes() map[uint32]uint32 {
	return map[uint32]uint32{1: 6, 2: 6, 3: 6, 4: 8, 5: 8, 6: 6, 7: 6, 8: 6, 9: 6, 10: 6, 11: 6, 12: 4, 13: 8}
}

func (c Config) WithAdventureCoinDefaults() Config {
	if c.AdventureCoinRoutes == nil {
		c.AdventureCoinRoutes = defaultAdventureCoinRoutes()
	}
	return c
}
func (c Config) Clone() Config {
	c.Routes = cloneRoutes(c.Routes)
	c.GroundRoutes = cloneRoutes(c.GroundRoutes)
	c.AdventureCoinRoutes = cloneRoutes(c.AdventureCoinRoutes)
	return c
}
func cloneRoutes(in map[uint32]uint32) map[uint32]uint32 {
	if in == nil {
		return nil
	}
	out := make(map[uint32]uint32, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (c Config) Validate() error {
	if len(c.AdventureCoinRoutes) != 13 {
		return fmt.Errorf("必须配置全部13条探险路线的N")
	}
	for id := uint32(1); id <= 13; id++ {
		v, ok := c.AdventureCoinRoutes[id]
		if !ok || v > MaxGroundN {
			return fmt.Errorf("探险路线%d的N必须为0至%d", id, MaxGroundN)
		}
	}
	if c.Competitive.DailyLimit > 1000000000 || c.AdventureDailyLimit > 1000000000 {
		return fmt.Errorf("每日糖币上限不能超过1000000000")
	}
	for _, v := range []uint32{c.Competitive.BossRoundLimit, c.Competitive.Win, c.Competitive.Loss, c.Competitive.Draw, c.Competitive.FeaturedPerHuman, c.AdventureRoundLimit} {
		if v > 100000 {
			return fmt.Errorf("单局糖币配置必须为0至100000")
		}
	}
	return nil
}

type Adventure struct {
	DailyLimit uint32 `json:"daily_limit"`
	RoundLimit uint32 `json:"round_limit"`
	Ground     bool   `json:"ground"`
	N          uint32 `json:"n"`
	CoinValue  uint32 `json:"coin_value,omitempty"`
}

// Historical pinned policies did not store a denomination and remain 100.
func (p Adventure) UnitValue() uint32 {
	if p.CoinValue == 0 {
		return 100
	}
	return p.CoinValue
}

func (p Adventure) ValidCoinValue() bool {
	return p.UnitValue() == 100 || p.UnitValue() == 200 || p.UnitValue() == 500
}

func (p Adventure) CoinSceneID() uint32 {
	if p.UnitValue() == 500 {
		return GroundGoldCoinID
	}
	return GroundCoinID
}

// DirectAmount is one player's nominal route award before their remaining
// daily allowance. Historical ground/denomination-less policies never become
// direct awards when an old settlement is replayed.
func (p Adventure) DirectAmount() uint32 {
	if p.Ground || p.N == 0 || p.N > MaxGroundN || p.CoinValue == 0 || !p.ValidCoinValue() ||
		p.DailyLimit == 0 || p.DailyLimit > 1000000000 || p.RoundLimit == 0 || p.RoundLimit > 100000 {
		return 0
	}
	// Bound the original personal award first. N <= 8 and UnitValue <= 500
	// make this product at most 8000, safely representable in uint32.
	return min(p.N*p.UnitValue(), p.RoundLimit) * DirectCoinMultiplier
}

func (c Config) Adventure(route uint32) Adventure {
	n, formal := c.AdventureCoinRoutes[route]
	if route < 1 || route > 13 || !formal || n > MaxGroundN {
		return Adventure{}
	}
	value := uint32(200)
	if route == 12 {
		value = 100
	}
	if route == 4 || route == 13 {
		value = 500
	}
	return Adventure{DailyLimit: c.AdventureDailyLimit, RoundLimit: c.AdventureRoundLimit, Ground: false, N: n, CoinValue: value}
}
