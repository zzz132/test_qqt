package activities

import "time"

const StarfleeceActivityID = "starfleece-2026"
const StarfleeceStarID uint16 = 32738

func IsBuiltInMaterial(id uint16) bool {
	return id == CandyID || id == GiftBoxID || id == StarfleeceStarID
}

func StarfleeceActivity() Config {
	start := time.Date(2026, time.November, 16, 0, 0, 0, 0, Beijing)
	earnEnd := time.Date(2026, time.December, 4, 0, 0, 0, 0, Beijing)
	claimEnd := time.Date(2026, time.December, 7, 0, 0, 0, 0, Beijing)
	star := StarfleeceStarID
	drop := func(id string, mapID, quantity uint32) BossDropItem {
		saturday, sunday := quantity*2, quantity*2
		return BossDropItem{ID: id, MapID: mapID, Enabled: true, ItemID: star, ChanceBPS: 5000, Quantity: quantity, QuotaSource: SourceBoss5, WeekendQuantities: WeekendQuantities{SaturdayQuantity: &saturday, SundayQuantity: &sunday}}
	}
	offer := func(id, title string, item uint16, cost, limit, days uint32) Offer {
		return Offer{ID: id, Title: title, Costs: []ItemAmount{{star, cost}}, Reward: Reward{Items: []ItemAmount{{item, 1}}}, MaxPerPeriod: limit, DurationDays: days}
	}
	config := Config{
		ID: StarfleeceActivityID, Title: "缀夜星活动", Kind: "exchange", Status: "published", DisplayEnabled: true, ClaimEnabled: true, DropEnabled: true,
		StartsAt: start, EarnEndsAt: earnEnd, ClaimEndsAt: claimEnd, CleanupAt: claimEnd, CleanupItemIDs: []uint16{star},
		Description: "击败暗黑或金色杰王子有机会掉落星星。星星可兑换缀夜星宠物卡和虎甲外观。",
		Login:       &LoginRule{ItemID: star, Quantity: 5}, Buy: &BuyRule{ItemID: star, UnitPrice: 5000, DailyLimit: 3},
		DropSources: []DropRule{{Source: SourceBoss5, ItemID: star, Quantity: 1, MinRealPlayers: 1, PoolName: "星星"}},
		BossDrops: &BossDropConfig{SchemaVersion: 1, Ground: true, Bosses: []BossDropRule{
			{BossID: "jie_prince", Enabled: true, MinRealPlayers: 1, Drops: []BossDropItem{drop("outer-city", 217, 2), drop("love-trial", 311, 2)}},
			{BossID: "golden_prince", Enabled: true, MinRealPlayers: 1, Drops: []BossDropItem{drop("inner-city", 218, 4), drop("desert-10", 310, 4)}},
		}},
		Offers: []Offer{
			offer("starfleece-pet", "S宠物缀夜星", 28086, 500, 2, 0),
			offer("gold-helmet", "金红虎甲·头盔", 32990, 100, 1, 30),
			offer("gold-armor", "金红虎甲·衣甲", 32992, 100, 1, 30),
			offer("gold-cloak", "金红虎甲·白披风", 32994, 100, 1, 30),
			offer("gold-spear", "金红虎甲·背负长枪", 32996, 100, 1, 30),
			offer("gold-hall", "金红虎魂殿", 34000, 100, 1, 30),
			offer("silver-helmet", "银紫虎甲·头盔", 32991, 100, 1, 30),
			offer("silver-armor", "银紫虎甲·衣甲", 32993, 100, 1, 30),
			offer("silver-cloak", "银紫虎甲·白披风", 32995, 100, 1, 30),
			offer("silver-spear", "银紫虎甲·背负长枪", 32997, 100, 1, 30),
			offer("silver-hall", "银紫虎魂殿", 34001, 100, 1, 30),
		},
	}
	config.AddStarfleeceDropSources()
	return config
}

// AddStarfleeceDropSources seeds the two new editors without overwriting GM
// decisions already saved for this period.
func (c *Config) AddStarfleeceDropSources() bool {
	if c.ID != StarfleeceActivityID {
		return false
	}
	if _, ok := c.Drop(SourceBoss5); !ok {
		return false
	}
	changed := false
	if _, ok := c.Drop(SourceCompetitive); !ok {
		c.DropSources = append(c.DropSources, DropRule{
			Source: SourceCompetitive, QuotaSource: SourceBoss5, ItemID: StarfleeceStarID,
			ChanceBPS: 5000, MinRealPlayers: 1, DelayMinSeconds: 120, DelayMaxSeconds: 120,
		})
		changed = true
	}
	if c.Adventure == nil {
		_, hasSecond := c.Drop(SourceBossHigh)
		c.Adventure = &AdventureRule{Enabled: true, MinRealPlayers: 1}
		for _, route := range AdventureRoutes() {
			rule := AdventureRouteRule{RouteID: route.ID, Enabled: true, Candy: &AdventureDropAmount{ChanceBPS: 5000}}
			if hasSecond {
				rule.GiftBox = &AdventureDropAmount{}
			}
			c.Adventure.Routes = append(c.Adventure.Routes, rule)
		}
		changed = true
	}
	return changed
}
