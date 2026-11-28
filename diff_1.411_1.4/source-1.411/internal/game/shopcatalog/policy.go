package shopcatalog

import (
	"strings"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/petplan"
)

type storefrontPolicy struct {
	Available   bool
	DisplayName string
	Quantity    uint32
	SugarPrice  uint32
	// PeriodSeconds overrides the default 180-day cosmetic rental. It is a
	// durable-profile term in seconds, not a native ITEM_INFO day count.
	PeriodSeconds uint32
	// FinalPrice marks SugarPrice as an already-reviewed final price. The
	// generic bonus-item multiplier is not applied a second time.
	FinalPrice bool
}

// These native shop categories are design-owned, closed lists. A row is
// published only when its exact commodity identity appears below. Using the
// commodity ID (rather than only the granted item ID) is essential because
// one canonical item can have several bundle sizes or durations.
var strictStorefrontCategories = map[string]bool{
	"platform": true,
	"card":     true,
	"forge":    true,
	"kubi":     true,
	"food":     true,
	"item":     true,
}

var explicitCommodityOffers = map[uint32]storefrontPolicy{
	// 功能 - 功能道具
	990:    {Available: true, DisplayName: "黄金甲入场券", Quantity: 1, SugarPrice: 1000},
	991:    {Available: true, DisplayName: "将军令", Quantity: 1, SugarPrice: 1000},
	402:    {Available: true, DisplayName: "雪山来信", Quantity: 1, SugarPrice: 1000},
	436:    {Available: true, DisplayName: "平安的祭品", Quantity: 1, SugarPrice: 1000},
	450:    {Available: true, DisplayName: "藏宝图碎片", Quantity: 1, SugarPrice: 350},
	460:    {Available: true, DisplayName: "藏宝图", Quantity: 1, SugarPrice: 1000},
	464:    {Available: true, DisplayName: "世界杯门票", Quantity: 1, SugarPrice: 1000},
	1077:   {Available: true, DisplayName: "盟约书", Quantity: 1, SugarPrice: 200},
	2235:   {Available: true, DisplayName: "超级盟约书", Quantity: 1, SugarPrice: 16000},
	9001:   {Available: true, DisplayName: "铁蛋", Quantity: 1, SugarPrice: 500},
	9003:   {Available: true, DisplayName: "金蛋", Quantity: 1, SugarPrice: 2500},
	9011:   {Available: true, DisplayName: "铁锤", Quantity: 1, SugarPrice: 400},
	9012:   {Available: true, DisplayName: "银锤", Quantity: 1, SugarPrice: 750},
	9013:   {Available: true, DisplayName: "金锤", Quantity: 1, SugarPrice: 1500},
	9020:   {Available: true, DisplayName: "水晶之恋", Quantity: 1, SugarPrice: 131400},
	100294: {Available: true, DisplayName: "小喇叭[20个", Quantity: 20, SugarPrice: 50000},
	200294: {Available: true, DisplayName: "小喇叭[100个", Quantity: 100, SugarPrice: 200000},

	// 功能 - 锻造水晶；20051..20057 是本地补出的单个商品。
	20051:  {Available: true, DisplayName: "赤水晶", Quantity: 1, SugarPrice: 200},
	20052:  {Available: true, DisplayName: "橙水晶", Quantity: 1, SugarPrice: 300},
	20053:  {Available: true, DisplayName: "黄水晶", Quantity: 1, SugarPrice: 400},
	20054:  {Available: true, DisplayName: "绿水晶", Quantity: 1, SugarPrice: 500},
	20055:  {Available: true, DisplayName: "青水晶", Quantity: 1, SugarPrice: 600},
	20056:  {Available: true, DisplayName: "蓝水晶", Quantity: 1, SugarPrice: 800},
	20057:  {Available: true, DisplayName: "紫水晶", Quantity: 1, SugarPrice: 1200},
	120051: {Available: true, DisplayName: "赤水晶[5个", Quantity: 5, SugarPrice: 900},
	120052: {Available: true, DisplayName: "橙水晶[5个", Quantity: 5, SugarPrice: 1350},
	120053: {Available: true, DisplayName: "黄水晶[5个", Quantity: 5, SugarPrice: 1800},
	120054: {Available: true, DisplayName: "绿水晶[5个", Quantity: 5, SugarPrice: 2250},
	120055: {Available: true, DisplayName: "青水晶[5个", Quantity: 5, SugarPrice: 2700},
	120056: {Available: true, DisplayName: "蓝水晶[5个", Quantity: 5, SugarPrice: 3600},
	120057: {Available: true, DisplayName: "紫水晶[5个", Quantity: 5, SugarPrice: 5400},

	// VIP 卡购买后只进仓库，手动使用时才开始计时；其余经验道具沿用现有规则。
	121:    {Available: true, DisplayName: "VIP卡[1日", Quantity: 1, SugarPrice: 1000},
	100121: {Available: true, DisplayName: "VIP卡[7日", Quantity: 1, SugarPrice: 5000},
	// 紫钻是普通经验道具：购买只发放仓库卡，使用后才开始/顺延身份时间。
	// 这两个价格是用户确认的最终价，不能再经过通用经验道具倍率。
	30124: {Available: true, DisplayName: "紫钻[7日", Quantity: 1, SugarPrice: 30000, FinalPrice: true},
	30125: {Available: true, DisplayName: "紫钻[30日", Quantity: 1, SugarPrice: 100000, FinalPrice: true},
	// The common bonus multiplier applies once: final tome prices are
	// 6000/10000/15000 sugar; these values are the corresponding bases.
	4052:   {Available: true, DisplayName: "糖泡天书[1日", Quantity: 1, SugarPrice: 600},
	4055:   {Available: true, DisplayName: "真·糖泡天书[1日", Quantity: 1, SugarPrice: 1000},
	4058:   {Available: true, DisplayName: "超·糖泡天书[1日", Quantity: 1, SugarPrice: 1500},
	4061:   {Available: true, DisplayName: "甜蜜爱情卡[1日", Quantity: 1, SugarPrice: 2000},
	104061: {Available: true, DisplayName: "甜蜜爱情卡[7日", Quantity: 1, SugarPrice: 10000},
	9021:   {Available: true, DisplayName: "水晶戒指", Quantity: 1, SugarPrice: 8000},
	9022:   {Available: true, DisplayName: "宝石戒指", Quantity: 1, SugarPrice: 13000},
	9023:   {Available: true, DisplayName: "铂金戒指", Quantity: 1, SugarPrice: 18000},
	9024:   {Available: true, DisplayName: "钻石戒指", Quantity: 1, SugarPrice: 24000},
	9025:   {Available: true, DisplayName: "真爱戒指", Quantity: 1, SugarPrice: 32000},
	9026:   {Available: true, DisplayName: "永恒爱神之戒", Quantity: 1, SugarPrice: 52000},

	// 宠物 - 宠物食品
	26001:  {Available: true, DisplayName: "宠物体力药水[5个", Quantity: 5, SugarPrice: 3500},
	126001: {Available: true, DisplayName: "宠物体力药水[25个", Quantity: 25, SugarPrice: 16500},
	26002:  {Available: true, DisplayName: "宠物粮食小[6个", Quantity: 6, SugarPrice: 9900},
	26003:  {Available: true, DisplayName: "宠物粮食中[20个", Quantity: 20, SugarPrice: 63000},
	26004:  {Available: true, DisplayName: "宠物粮食大", Quantity: 1, SugarPrice: 7000},
	26005:  {Available: true, DisplayName: "心情棒棒糖小[20个", Quantity: 20, SugarPrice: 18000},
	126005: {Available: true, DisplayName: "心情棒棒糖小[100个", Quantity: 100, SugarPrice: 88000},
	26006:  {Available: true, DisplayName: "心情棒棒糖中[5个", Quantity: 5, SugarPrice: 14000},
	126006: {Available: true, DisplayName: "心情棒棒糖中[25个", Quantity: 25, SugarPrice: 68000},
	26007:  {Available: true, DisplayName: "心情棒棒糖大", Quantity: 1, SugarPrice: 7000},
	26008:  {Available: true, DisplayName: "花生仁巧克力[2个", Quantity: 2, SugarPrice: 8500},
	126008: {Available: true, DisplayName: "花生仁巧克力[10个", Quantity: 10, SugarPrice: 40000},
	26009:  {Available: true, DisplayName: "松子仁巧克力", Quantity: 1, SugarPrice: 9000},
	26010:  {Available: true, DisplayName: "榛子仁巧克力[2个", Quantity: 2, SugarPrice: 42000},
	126010: {Available: true, DisplayName: "榛子仁巧克力[10个", Quantity: 10, SugarPrice: 200000},

	// 功能 - 酷比宝石；601800 是本地补出的单个商品。
	601800: {Available: true, DisplayName: "酷比宝石", Quantity: 1, SugarPrice: 10},
	1800:   {Available: true, DisplayName: "酷比宝石[200个", Quantity: 200, SugarPrice: 1800},
	101800: {Available: true, DisplayName: "酷比宝石[500个", Quantity: 500, SugarPrice: 4400},
	301800: {Available: true, DisplayName: "酷比宝石[2000个", Quantity: 2000, SugarPrice: 8000},

	// Map access and non-consumable adventure materials keep their existing offers.
	99:    {Available: true, DisplayName: "单人探险卡[1日", Quantity: 1, SugarPrice: LocalSugarPrice},
	30098: {Available: true, DisplayName: "单人BOSS卡", Quantity: 1, SugarPrice: 1},
	473:   {Available: true, DisplayName: "精灵之羽", Quantity: 1, SugarPrice: LocalSugarPrice},
	477:   {Available: true, DisplayName: "时空之沙[4个", Quantity: 4, SugarPrice: LocalSugarPrice},
}

// Canonical adventure prepared consumables, reviewed against qqt_function_items.json.
// Each offer grants one item except the reviewed 500-small-potion bundle.
// This explicit set excludes map-entry cards,
// crafting/task materials, pet consumables, and unreviewed legacy bundle offers.
var adventureConsumableOffers = map[uint32]storefrontPolicy{
	20020: {Available: true, DisplayName: "万能药水", Quantity: 1, SugarPrice: 3000},
	20027: {Available: true, DisplayName: "超强的泻药", Quantity: 1, SugarPrice: 3000},
	20028: {Available: true, DisplayName: "嘲笑药水", Quantity: 1, SugarPrice: 3000},
	20030: {Available: true, DisplayName: "盖亚之种", Quantity: 1, SugarPrice: 3000},
	20032: {Available: true, DisplayName: "过期的牛奶", Quantity: 1, SugarPrice: 3000},
	20033: {Available: true, DisplayName: "寒冰抵抗药剂", Quantity: 1, SugarPrice: 3000},
	20034: {Available: true, DisplayName: "黑萎草", Quantity: 1, SugarPrice: 3000},
	20035: {Available: true, DisplayName: "火焰抵抗药剂", Quantity: 1, SugarPrice: 3000},
	20036: {Available: true, DisplayName: "急救包", Quantity: 1, SugarPrice: 500},
	20037: {Available: true, DisplayName: "解毒药", Quantity: 1, SugarPrice: 3000},
	20038: {Available: true, DisplayName: "酷比的力量", Quantity: 1, SugarPrice: 3000},
	20039: {Available: true, DisplayName: "力量药水", Quantity: 1, SugarPrice: 3000},
	20040: {Available: true, DisplayName: "玫瑰药水", Quantity: 1, SugarPrice: 3000},
	20042: {Available: true, DisplayName: "闪电抵抗药剂", Quantity: 1, SugarPrice: 3000},
	20043: {Available: true, DisplayName: "大体力药水", Quantity: 1, SugarPrice: 3000},
	20044: {Available: true, DisplayName: "小体力药水[500瓶", Quantity: 500, SugarPrice: 10000},
	20045: {Available: true, DisplayName: "中体力药水", Quantity: 1, SugarPrice: 1000},
	20047: {Available: true, DisplayName: "无敌药剂", Quantity: 1, SugarPrice: 6000},
	20048: {Available: true, DisplayName: "无限的糖浆", Quantity: 1, SugarPrice: 3000},
	20050: {Available: true, DisplayName: "医疗包", Quantity: 1, SugarPrice: 250},
	20058: {Available: true, DisplayName: "红色结婚礼花", Quantity: 1, SugarPrice: 3000},
	20059: {Available: true, DisplayName: "蓝色结婚礼花", Quantity: 1, SugarPrice: 3000},
	20060: {Available: true, DisplayName: "紫色结婚礼花", Quantity: 1, SugarPrice: 3000},
	20061: {Available: true, DisplayName: "黄色结婚礼花", Quantity: 1, SugarPrice: 3000},
	20062: {Available: true, DisplayName: "绿色结婚礼花", Quantity: 1, SugarPrice: 3000},
	20063: {Available: true, DisplayName: "心型结婚礼花", Quantity: 1, SugarPrice: 3000},
	20064: {Available: true, DisplayName: "QQ堂礼花", Quantity: 1, SugarPrice: 3000},
	20100: {Available: true, DisplayName: "小复活卡", Quantity: 1, SugarPrice: 5000},
	20101: {Available: true, DisplayName: "大复活卡", Quantity: 1, SugarPrice: 7000},
}

// This is the complete permanent/scene reward set currently configured for
// competitive Bosses. Reviewed exact commodity offers above take precedence.
var competitiveBossDropItems = map[uint32]struct{}{
	81: {}, 82: {}, 86: {}, 87: {},
	403: {}, 404: {}, 405: {}, 406: {}, 407: {}, 408: {},
	430: {}, 431: {}, 432: {}, 433: {}, 434: {}, 435: {},
	437: {}, 438: {}, 439: {}, 440: {},
	450: {}, 451: {}, 452: {}, 453: {}, 454: {}, 455: {}, 456: {}, 458: {}, 459: {},
	461: {}, 462: {}, 463: {}, 465: {}, 466: {}, 467: {}, 468: {}, 469: {},
}

// luckyMonthlyBubbleItems are the five legacy storefront bomb appearances that
// the November Lucky Star period now distributes as 30-day draws. Only the
// storefront sales entry is closed; already-owned copies are untouched and no
// other bomb, bundle or category is affected.
var luckyMonthlyBubbleItems = map[uint32]struct{}{
	32014: {}, // 玉兔灯笼 (resource 1007)
	4034:  {}, // 水晶玫瑰 (resource 278)
	1487:  {}, // 圣诞精灵 (resource 66)
	32102: {}, // 星空 (resource 1095)
	1365:  {}, // 酷比糖泡 (resource 51)
}

// LuckyMonthlyBubbleDelisted reports whether a storefront commodity grants one
// of the five legacy bubbles that moved to the Lucky Star pool.
func LuckyMonthlyBubbleDelisted(itemID, commodityID uint32) bool {
	// The old 1.2 release retains its storefront. The 1.4 integration owns
	// extending this gate with its explicit activity build flag.
	if activities.ReleaseNoHalloween && !activities.ReleaseActivity14 {
		return false
	}
	if _, found := luckyMonthlyBubbleItems[itemID]; found {
		return true
	}
	_, found := luckyMonthlyBubbleItems[commodityID]
	return found
}

// retiredStorefrontIDs retain usable definitions while closing their offers.
// The two weekly background artworks belong to the original bg7/bg9 items.
var retiredStorefrontIDs = map[uint32]struct{}{
	32810: {},
	32811: {},
}

// StorefrontDelisted reports whether an item or commodity identity keeps its
// definition but must not appear in the shop.
func StorefrontDelisted(itemID, commodityID uint32) bool {
	if _, found := retiredStorefrontIDs[itemID]; found {
		return true
	}
	_, found := retiredStorefrontIDs[commodityID]
	return found
}

func storefrontPolicyFor(itemID, commodityID uint32, category, legacyName string) storefrontPolicy {
	if itemID == 20065 || commodityID == 120065 || (itemID >= 33000 && itemID <= 33999) {
		return storefrontPolicy{} // Event rewards are distributed through GM/events.
	}
	if LuckyMonthlyBubbleDelisted(itemID, commodityID) {
		return storefrontPolicy{} // 30-day Lucky Star prize; keep existing ownerships.
	}
	if StorefrontDelisted(itemID, commodityID) {
		return storefrontPolicy{} // Item stays usable; only its shop offer is closed.
	}
	if authoreditems.GMOnly(itemID) || authoreditems.GMOnly(commodityID) {
		return storefrontPolicy{}
	}
	category = strings.ToLower(strings.TrimSpace(category))
	if category == "blastwave" {
		return storefrontPolicy{} // Blast waves are distributed through GM/events.
	}
	if category == "item" && commodityID == itemID {
		if recipeBookItems[itemID] {
			return storefrontPolicy{Available: true, DisplayName: legacyName, Quantity: 1, SugarPrice: LocalSugarPrice}
		}
		if policy, explicit := adventureConsumableOffers[commodityID]; explicit {
			return policy
		}
	}
	if policy, explicit := explicitCommodityOffers[commodityID]; explicit {
		return policy
	}
	if category == "skill" {
		return storefrontPolicy{Available: true, DisplayName: legacyName, Quantity: 1, SugarPrice: 500}
	}
	if strictStorefrontCategories[category] {
		return storefrontPolicy{}
	}
	if _, dropped := competitiveBossDropItems[itemID]; dropped || petplan.IsPlanCard(itemID) {
		return storefrontPolicy{}
	}
	return storefrontPolicy{
		Available: true, DisplayName: legacyName,
		Quantity: commodityBundleQuantity(legacyName), SugarPrice: LocalSugarPrice,
	}
}
