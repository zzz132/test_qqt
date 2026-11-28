package activities

// November Lucky Star pool (29 prizes, total weight exactly 10000).
//
// Differences from the original 13-prize period are limited to:
//   - money-3333 2500 -> 1049 and money-6888 1000 -> 500 (fixed base weights)
//   - every prize uses fixed per-round weights (unique_per_round = false),
//     so the pool never shrinks and the S-pet natural weight stays 0.01%
//   - three legacy storefront bubbles and twelve new Boss appearances added;
//     SuperBomb bubbles 32014/32102 are paused, with their weight returned to money
//   - the new S pet (28086) is never a pity target; night-cat keeps 50/10000
//     natural weight and its first-rare pity target with FirstRarePity = 200
//
// Only appearance rewards carry a 30-day term. Pet cards remain permanent;
// appearance titles show their term in the existing prize rows and modal.

import (
	"strconv"
	"strings"
)

const (
	LuckyStarMoneyDedicatedPrizeID  = "money-3333"
	LuckyStarStarfleecePrizeID      = "starfleece-pet"
	LuckyStarMonthlyPoolRevisionTag = "lucky-monthly-31"
)

func luckyItemReward(id uint16, n uint32) Reward {
	return Reward{Items: []ItemAmount{{ItemID: id, Quantity: n}}}
}

// LuckyStarNovemberPrizes is the reviewed 29-item rule set. Order is stable so
// integer weight boundaries stay auditable and the first 9 rows keep the
// original presentation order.
func LuckyStarNovemberPrizes() []Prize {
	timed := func(id, title, grade string, weight uint32, itemID uint16) Prize {
		return Prize{ID: id, Grade: grade, Title: title, Weight: weight, DurationDays: 30, Reward: luckyItemReward(itemID, 1)}
	}
	money := func(id string, grade string, weight uint32, amount uint32) Prize {
		return Prize{ID: id, Grade: grade, Title: formatMoneyTitle(amount), Weight: weight, Reward: Reward{Money: amount}}
	}
	prizes := []Prize{
		money(LuckyStarMoneyDedicatedPrizeID, "D", 1049, 3333),
		{ID: "rescue-pack", Grade: "D", Title: "急救包×6", Weight: 2500, Reward: luckyItemReward(20036, 6)},
		{ID: "small-bugle", Grade: "C", Title: "小喇叭×2", Weight: 1000, Reward: luckyItemReward(294, 2)},
		{ID: "stamina-big", Grade: "C", Title: "大体力药水×2", Weight: 1000, Reward: luckyItemReward(20043, 2)},
		money("money-6888", "B", 500, 6888),
		{ID: "true-tome", Grade: "B", Title: "真·糖泡天书×1", Weight: 300, Reward: luckyItemReward(4055, 1)},
		// A VIP card keeps its own three-day term; it is never promoted to VIP.
		{ID: "vip-three-day", Grade: "B", Title: "VIP 3日卡×1", Weight: 300, Reward: luckyItemReward(30123, 1)},
		{ID: "stamina-large", Grade: "B", Title: "大体力药水×8", Weight: 300, Reward: luckyItemReward(20043, 8)},
		{ID: "hazelnut-chocolate", Grade: "B", Title: "榛子仁巧克力×1", Weight: 300, Reward: luckyItemReward(26010, 1)},
		timed("satan-bubble", "撒旦之链泡泡（30天）", "A", 250, 32010),
		timed("satan-background", "撒旦之链背景（30天）", "A", 250, 32011),
		timed("satan-namecard", "撒旦之链名片（30天）", "A", 250, 32012),
		// night-cat stays the only pity target and keeps its natural 0.5%.
		{ID: "night-cat", Grade: "S", Title: "夜幕猫爵卡", Weight: 50, Reward: luckyItemReward(28084, 1)},
		timed("bubble-4034", "水晶玫瑰（30天）", "A", 250, 4034),
		timed("bubble-1487", "圣诞精灵（30天）", "A", 250, 1487),
		timed("bubble-1365", "酷比糖泡（30天）", "A", 250, 1365),
		timed("boss-32990", "金红虎甲·头盔（30天）", "A", 100, 32990),
		timed("boss-32991", "银紫虎甲·头盔（30天）", "A", 100, 32991),
		timed("boss-32992", "金红虎甲·衣甲（30天）", "A", 100, 32992),
		timed("boss-32993", "银紫虎甲·衣甲（30天）", "A", 100, 32993),
		timed("boss-32994", "金红虎甲·白披风（30天）", "A", 100, 32994),
		timed("boss-32995", "银紫虎甲·白披风（30天）", "A", 100, 32995),
		timed("boss-32996", "金红虎甲·背负长枪（30天）", "A", 100, 32996),
		timed("boss-32997", "银紫虎甲·背负长枪（30天）", "A", 100, 32997),
		timed("boss-32998", "金红虎魂·游走雷电（30天）", "A", 100, 32998),
		timed("boss-32999", "银紫虎魂·游走雷电（30天）", "A", 100, 32999),
		timed("boss-34000", "金红虎魂殿（30天）", "A", 100, 34000),
		timed("boss-34001", "银紫虎魂殿（30天）", "A", 100, 34001),
		// 0.01%: the S pet is a natural-only prize with no pity shortcut.
		{ID: LuckyStarStarfleecePrizeID, Grade: "S", Title: "S宠物缀夜星", Weight: 1, Reward: luckyItemReward(28086, 1)},
	}
	return prizes
}

func formatMoneyTitle(amount uint32) string {
	return strconv.FormatUint(uint64(amount), 10) + "糖币"
}

// LuckyStarNovemberPoolTotalWeight must always be 10000; the draw path samples
// integer weights and Validate rejects any other sum.
func LuckyStarNovemberPoolTotalWeight() uint32 {
	var total uint32
	for _, p := range LuckyStarNovemberPrizes() {
		total += p.Weight
	}
	return total
}

// luckyMonthlyCanonicalPrize is one entry of a known retired pool fingerprint.
// ID, weight, grade, full reward content, term and unique rule all participate:
// a GM edit to any of these makes the period non-canonical and therefore
// preserved.
type luckyMonthlyCanonicalPrize struct {
	id       string
	grade    string
	weight   uint32
	item     uint16
	quantity uint32
	money    uint32
	days     uint32
	unique   bool
}

// luckyMonthlyCanonical152 is the pool actually deployed as revision 9 on the
// 152 server. Note hazeInut (not hazelnut-chocolate), stamina-large at 8 and
// hazelnut at 1, and the four unique prizes.
func luckyMonthlyCanonical152() []luckyMonthlyCanonicalPrize {
	return []luckyMonthlyCanonicalPrize{
		{id: "money-3333", grade: "D", weight: 2500, money: 3333},
		{id: "rescue-pack", grade: "D", weight: 2500, item: 20036, quantity: 6},
		{id: "small-bugle", grade: "C", weight: 1000, item: 294, quantity: 2},
		{id: "stamina-big", grade: "C", weight: 1000, item: 20043, quantity: 2},
		{id: "money-6888", grade: "B", weight: 1000, money: 6888},
		{id: "true-tome", grade: "B", weight: 300, item: 4055, quantity: 1},
		{id: "vip-three-day", grade: "B", weight: 300, item: 30123, quantity: 1},
		{id: "stamina-large", grade: "B", weight: 300, item: 20043, quantity: 8},
		{id: "hazeInut", grade: "B", weight: 300, item: 26010, quantity: 1},
		{id: "satan-bubble", grade: "A", weight: 250, item: 32010, quantity: 1, unique: true},
		{id: "satan-background", grade: "A", weight: 250, item: 32011, quantity: 1, unique: true},
		{id: "satan-namecard", grade: "A", weight: 250, item: 32012, quantity: 1, unique: true},
		{id: "night-cat", grade: "S", weight: 50, item: 28084, quantity: 1, unique: true},
	}
}

// luckyMonthlyCanonicalSource is the retired source-default spelling of the same
// period. It uses different prize IDs and slightly different bundle sizes.
func luckyMonthlyCanonicalSource() []luckyMonthlyCanonicalPrize {
	return []luckyMonthlyCanonicalPrize{
		{id: "money", grade: "D", weight: 2500, money: 3333},
		{id: "rescue-pack", grade: "D", weight: 2500, item: 20036, quantity: 6},
		{id: "small-bugle", grade: "C", weight: 1000, item: 294, quantity: 2},
		{id: "money-6888", grade: "C", weight: 1000, money: 6888},
		{id: "stamina-small", grade: "C", weight: 1000, item: 20043, quantity: 2},
		{id: "true-tome", grade: "B", weight: 300, item: 4055, quantity: 1},
		{id: "vip-three-day", grade: "B", weight: 300, item: 30123, quantity: 1},
		{id: "stamina-large", grade: "B", weight: 300, item: 20043, quantity: 10},
		{id: "hazelnut-chocolate", grade: "B", weight: 300, item: 26010, quantity: 10},
		{id: "satan-bubble", grade: "A", weight: 250, item: 32010, quantity: 1},
		{id: "satan-background", grade: "A", weight: 250, item: 32011, quantity: 1},
		{id: "satan-namecard", grade: "A", weight: 250, item: 32012, quantity: 1},
		{id: "night-cat", grade: "S", weight: 50, item: 28084, quantity: 1},
	}
}

// matchesLuckyMonthlyCanonical compares a stored pool against one full
// fingerprint. Duplicate IDs, any reward difference or a term/unique change
// makes the stored pool non-canonical.
func matchesLuckyMonthlyCanonical(l *LotteryRule, want []luckyMonthlyCanonicalPrize) bool {
	if l == nil || len(l.Prizes) != len(want) || l.RarePrizeID != "night-cat" || l.FirstRarePity != 200 {
		return false
	}
	byID := make(map[string]luckyMonthlyCanonicalPrize, len(want))
	for _, p := range want {
		byID[p.id] = p
	}
	seen := make(map[string]bool, len(l.Prizes))
	total := uint32(0)
	for _, p := range l.Prizes {
		if seen[p.ID] {
			return false // Duplicate IDs are never canonical.
		}
		seen[p.ID] = true
		expected, ok := byID[p.ID]
		if !ok || p.Weight != expected.weight || p.Grade != expected.grade || p.DurationDays != expected.days || p.UniquePerRound != expected.unique {
			return false
		}
		if p.Reward.Money != expected.money {
			return false
		}
		if expected.item == 0 {
			if len(p.Reward.Items) != 0 {
				return false
			}
		} else if len(p.Reward.Items) != 1 || p.Reward.Items[0].ItemID != expected.item || p.Reward.Items[0].Quantity != expected.quantity {
			return false
		}
		total += p.Weight
	}
	return total == 10000
}

// IsStandardLuckyStarPool recognises only the two shipped 13-prize spellings
// (deployed 152 revision 9 and the retired source default). Everything else,
// including a pool with the right weights but a changed reward or quantity, is
// treated as a deliberate GM/other-period decision and left untouched.
func IsStandardLuckyStarPool(l *LotteryRule) bool {
	return matchesLuckyMonthlyCanonical(l, luckyMonthlyCanonical152()) ||
		matchesLuckyMonthlyCanonical(l, luckyMonthlyCanonicalSource())
}

// ApplyLuckyStarNovemberPool upgrades only the canonical period in place.
// IDs, dates, price, pity state and account progress are untouched.
func (c *Config) ApplyLuckyStarNovemberPool() bool {
	if c == nil || c.ID != LuckyStarID || c.Kind != "lottery" || c.Lottery == nil {
		return false
	}
	if !IsStandardLuckyStarPool(c.Lottery) {
		return false
	}
	c.Lottery.Prizes = LuckyStarNovemberPrizes()
	c.Description = strings.Replace(c.Description, "31项奖品按固定权重展示", "29项奖品按固定权重展示", 1)
	return true
}
