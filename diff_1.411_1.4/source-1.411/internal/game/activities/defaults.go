package activities

import "time"

func DefaultConfigs() []Config {
	at := func(month time.Month, day int) time.Time { return time.Date(2026, month, day, 0, 0, 0, 0, Beijing) }
	itemReward := func(id uint16, n uint32) Reward { return Reward{Items: []ItemAmount{{id, n}}} }
	offer := func(id, title string, costID uint16, cost uint32, rewardID uint16) Offer {
		return Offer{ID: id, Title: title, Costs: []ItemAmount{{costID, cost}}, Reward: itemReward(rewardID, 1), OncePerPeriod: true}
	}
	configs := []Config{
		{ID: HalloweenID, Carrier: func() *CarrierRule { r := DefaultCarrierRule(); return &r }(), Adventure: HalloweenAdventureRule(DefaultAdventureRule()), Title: "万圣节活动", Kind: "exchange", Status: "published", DisplayEnabled: true, ClaimEnabled: true, DropEnabled: true,
			StartsAt: at(time.October, 30), EarnEndsAt: at(time.November, 20), ClaimEndsAt: at(time.November, 23), CleanupAt: at(time.November, 23), CleanupItemIDs: []uint16{CandyID, GiftBoxID},
			Description: "10月30日至11月19日收集活动材料；11月20日至22日继续兑换和购买。11月22日可手动将剩余糖果按每颗2000糖币兑换，11月23日零点清除糖果和南瓜礼盒。",
			Login:       &LoginRule{CandyID, 3}, Buy: &BuyRule{CandyID, 5000, 2}, Convert: &ConvertRule{CandyID, 2000, at(time.November, 22), at(time.November, 23)},
			DropSources: []DropRule{
				{Source: SourceCompetitive, ItemID: CandyID, ChanceBPS: 2500, Quantity: 2, DailyLimit: 8, MinRealPlayers: 2, DelayMinSeconds: 120, DelayMaxSeconds: 120},
				{Source: SourceBoss5, MinElapsedSeconds: 30, ItemID: CandyID, ChanceBPS: 4000, Quantity: 2, DailyLimit: 6, MinRealPlayers: 2, BossIDs: []string{"sailor", "thief_griffin", "little_nian", "cristiano"}},
				{Source: SourceBossHigh, ItemID: GiftBoxID, ChanceBPS: 6000, Quantity: 2, DailyLimit: 8, MinRealPlayers: 2, BossIDs: []string{"ghost_griffin", "great_nian", "christmas_griffin", "first_mate", "hook", "rooney"}},
			},
			Offers: []Offer{offer("background", "万圣场景背景", CandyID, 30, 32001), offer("ghost-bubble", "幻月幽灵", CandyID, 100, 32003), offer("pumpkin-bubble", "水晶南瓜", CandyID, 120, 32004), offer("witch-cat", "幽糖巫喵", GiftBoxID, 40, 28081), offer("moon-cat", "绯月魅喵", GiftBoxID, 60, 28082), offer("night-cat", "霜月猫爵", GiftBoxID, 80, 28083)},
		},
		{ID: LuckyStarID, Title: "欢乐星", Kind: "lottery", Status: "published", DisplayEnabled: true, ClaimEnabled: true,
			StartsAt: at(time.October, 24), EarnEndsAt: at(time.November, 24), ClaimEndsAt: at(time.November, 24),
			Description: "每次5000糖币，29项奖品按固定权重展示（合计10000）。S奖夜幕猫爵卡自然概率0.5%，本期首次最多200次必得，提前抽中后保底完成，后续仍可自然重复获得；新S宠物缀夜星自然概率0.01%，不参与保底。宠物永久，外观和装备单抽30天、十连每份180天；糖币和消耗品按奖池数量发放。",
			Lottery:     &LotteryRule{Price: 5000, FirstRarePity: 200, RarePrizeID: "night-cat", Prizes: LuckyStarNovemberPrizes()}},
		{ID: "new-version-gift", Title: "新版本礼包", Kind: "gift", Status: "draft"},
	}
	configs[0].UpgradeHalloweenBossPools()
	return append(configs, StarfleeceActivity())
}
