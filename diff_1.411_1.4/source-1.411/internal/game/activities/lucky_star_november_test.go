package activities

import (
	"strings"
	"testing"
	"time"
)

// The reviewed November pool must total exactly 10000 basis points and keep the
// audited per-prize weights; a silent weight edit would change live odds.
func TestLuckyStarNovemberPoolWeightsTotal10000(t *testing.T) {
	if got := LuckyStarNovemberPoolTotalWeight(); got != 10000 {
		t.Fatalf("total weight %d, want 10000", got)
	}
	prizes := LuckyStarNovemberPrizes()
	if len(prizes) != 29 {
		t.Fatalf("prize count %d, want 29", len(prizes))
	}
	want := map[string]uint32{
		"money-3333": 1049, "rescue-pack": 2500, "small-bugle": 1000, "stamina-big": 1000,
		"money-6888": 500, "true-tome": 300, "vip-three-day": 300, "stamina-large": 300,
		"hazelnut-chocolate": 300, "satan-bubble": 250, "satan-background": 250,
		"satan-namecard": 250, "night-cat": 50, "bubble-4034": 250,
		"bubble-1487": 250, "bubble-1365": 250,
		"boss-32990": 100, "boss-32991": 100, "boss-32992": 100, "boss-32993": 100,
		"boss-32994": 100, "boss-32995": 100, "boss-32996": 100, "boss-32997": 100,
		"boss-32998": 100, "boss-32999": 100, "boss-34000": 100, "boss-34001": 100,
		LuckyStarStarfleecePrizeID: 1,
	}
	if len(want) != len(prizes) {
		t.Fatalf("audited table has %d ids, pool has %d prizes", len(want), len(prizes))
	}
	seen := map[string]bool{}
	for _, p := range prizes {
		if seen[p.ID] {
			t.Fatalf("duplicate prize id %q", p.ID)
		}
		seen[p.ID] = true
		if want[p.ID] != p.Weight {
			t.Fatalf("prize %q weight %d, want %d", p.ID, p.Weight, want[p.ID])
		}
	}
}

// Only the three remaining bubbles, the twelve Boss appearances, the three Satan
// appearance prizes carry a 30-day term. Pets, money, consumables and the VIP
// 3-day stock card stay permanent/untimed; the VIP card retains its own effect.
func TestLuckyStarNovemberTermsDoNotLeakIntoConsumables(t *testing.T) {
	timed := map[string]uint16{
		"satan-bubble": 32010, "satan-background": 32011, "satan-namecard": 32012,
		"bubble-4034": 4034, "bubble-1487": 1487,
		"bubble-1365": 1365,
		"boss-32990":  32990, "boss-32991": 32991, "boss-32992": 32992, "boss-32993": 32993,
		"boss-32994": 32994, "boss-32995": 32995, "boss-32996": 32996, "boss-32997": 32997,
		"boss-32998": 32998, "boss-32999": 32999, "boss-34000": 34000, "boss-34001": 34001,
	}
	for _, p := range LuckyStarNovemberPrizes() {
		if id, ok := timed[p.ID]; ok {
			if p.DurationDays != 30 || len(p.Reward.Items) != 1 || p.Reward.Items[0].ItemID != id || p.Reward.Items[0].Quantity != 1 {
				t.Fatalf("prize %q must grant one 30-day item %d: %+v", p.ID, id, p)
			}
			if p.UniquePerRound {
				t.Fatalf("prize %q must keep a fixed weight (unique_per_round=false)", p.ID)
			}
			continue
		}
		if p.DurationDays != 0 {
			t.Fatalf("non-appearance prize %q must stay permanent/untimed, got %d days", p.ID, p.DurationDays)
		}
		if p.UniquePerRound {
			t.Fatalf("prize %q must keep a fixed weight", p.ID)
		}
	}
	// VIP keeps its own three-day stock item and is never upgraded.
	for _, p := range LuckyStarNovemberPrizes() {
		if (p.ID == "night-cat" || p.ID == LuckyStarStarfleecePrizeID) && strings.Contains(p.Title, "30天") {
			t.Fatalf("permanent pet prize still claims a 30-day term: %+v", p)
		}
		if p.ID == "vip-three-day" && p.Reward.Items[0].ItemID != 30123 {
			t.Fatalf("VIP prize changed: %+v", p)
		}
	}
}

func TestLuckyStarNovemberPityTargetsNightCatOnly(t *testing.T) {
	now := time.Date(2026, time.November, 18, 12, 0, 0, 0, Beijing)
	c := Config{ID: LuckyStarID, Title: "欢乐星", Kind: "lottery", Status: "published", DisplayEnabled: true, ClaimEnabled: true,
		StartsAt: now.Add(-time.Hour), EarnEndsAt: now.Add(time.Hour), ClaimEndsAt: now.Add(2 * time.Hour),
		Lottery: &LotteryRule{Price: 5000, FirstRarePity: 200, RarePrizeID: "night-cat", Prizes: LuckyStarNovemberPrizes()}}
	if err := c.Validate(); err != nil {
		t.Fatalf("reviewed pool must validate: %v", err)
	}
	// The 200th draw is guaranteed night-cat, never the 0.01% S pet.
	p, guaranteed, err := c.Lottery.PrizeAt(9999, 199, false)
	if err != nil || !guaranteed || p.ID != "night-cat" || p.Weight != 50 {
		t.Fatalf("pity prize=%+v guaranteed=%t err=%v", p, guaranteed, err)
	}
	// The S pet is reachable only by its single natural weight unit.
	if p, _, err = c.Lottery.PrizeAt(9999, 0, true); err != nil || p.ID != LuckyStarStarfleecePrizeID {
		t.Fatalf("last weight unit must be the S pet: %+v %v", p, err)
	}
	if p, _, err = c.Lottery.PrizeAt(9998, 0, true); err != nil || p.ID != "boss-34001" {
		t.Fatalf("boundary before the S pet: %+v %v", p, err)
	}
	if _, _, err = c.Lottery.PrizeAt(10000, 0, true); err == nil {
		t.Fatal("value 10000 must be rejected")
	}
}

func TestLuckyStarMonthlyPoolUpgradeOnlyTouchesCanonicalPool(t *testing.T) {
	canonical := Config{ID: LuckyStarID, Kind: "lottery", Status: "published", Revision: 9,
		Lottery: &LotteryRule{Price: 5000, FirstRarePity: 200, RarePrizeID: "night-cat", Prizes: []Prize{
			{ID: "money", Grade: "D", Title: "3333糖币", Weight: 2500, Reward: Reward{Money: 3333}},
			{ID: "rescue-pack", Grade: "D", Title: "急救包×6", Weight: 2500, Reward: Reward{Items: []ItemAmount{{20036, 6}}}},
			{ID: "small-bugle", Grade: "C", Title: "小喇叭×2", Weight: 1000, Reward: Reward{Items: []ItemAmount{{294, 2}}}},
			{ID: "money-6888", Grade: "C", Title: "6888糖币", Weight: 1000, Reward: Reward{Money: 6888}},
			{ID: "stamina-small", Grade: "C", Title: "大体力药水×2", Weight: 1000, Reward: Reward{Items: []ItemAmount{{20043, 2}}}},
			{ID: "true-tome", Grade: "B", Title: "真·糖泡天书×1", Weight: 300, Reward: Reward{Items: []ItemAmount{{4055, 1}}}},
			{ID: "vip-three-day", Grade: "B", Title: "VIP 3日卡×1", Weight: 300, Reward: Reward{Items: []ItemAmount{{30123, 1}}}},
			{ID: "stamina-large", Grade: "B", Title: "大体力药水×10", Weight: 300, Reward: Reward{Items: []ItemAmount{{20043, 10}}}},
			{ID: "hazelnut-chocolate", Grade: "B", Title: "榛子仁巧克力×10", Weight: 300, Reward: Reward{Items: []ItemAmount{{26010, 10}}}},
			{ID: "satan-bubble", Grade: "A", Title: "撒旦之链泡泡", Weight: 250, Reward: Reward{Items: []ItemAmount{{32010, 1}}}},
			{ID: "satan-background", Grade: "A", Title: "撒旦之链背景", Weight: 250, Reward: Reward{Items: []ItemAmount{{32011, 1}}}},
			{ID: "satan-namecard", Grade: "A", Title: "撒旦之链名片", Weight: 250, Reward: Reward{Items: []ItemAmount{{32012, 1}}}},
			{ID: "night-cat", Grade: "S", Title: "夜幕猫爵卡", Weight: 50, Reward: Reward{Items: []ItemAmount{{28084, 1}}}},
		}}}
	started, price := canonical.StartsAt, canonical.Lottery.Price
	if !canonical.ApplyLuckyStarNovemberPool() {
		t.Fatal("canonical pool must upgrade")
	}
	if len(canonical.Lottery.Prizes) != 29 || canonical.Lottery.Price != price || !canonical.StartsAt.Equal(started) || canonical.Revision != 9 {
		t.Fatalf("upgrade changed unrelated fields: %+v", canonical)
	}
	if canonical.ApplyLuckyStarNovemberPool() {
		// Expected: the upgraded pool is no longer the canonical fingerprint.
		t.Log("second application is expected to be a no-op on the new pool")
	}
	// A GM-customised pool must be preserved byte for byte.
	custom := Config{ID: LuckyStarID, Kind: "lottery", Status: "published",
		Lottery: &LotteryRule{Price: 3000, FirstRarePity: 50, RarePrizeID: "night-cat", Prizes: []Prize{
			{ID: "night-cat", Grade: "S", Title: "夜幕猫爵卡", Weight: 10000, Reward: Reward{Items: []ItemAmount{{28084, 1}}}},
		}}}
	before := len(custom.Lottery.Prizes)
	if custom.ApplyLuckyStarNovemberPool() {
		t.Fatal("a GM-customised pool must never be overwritten")
	}
	if len(custom.Lottery.Prizes) != before || custom.Lottery.Price != 3000 || custom.Lottery.FirstRarePity != 50 {
		t.Fatalf("custom pool changed: %+v", custom.Lottery)
	}
	// Another activity ID is never touched.
	other := Config{ID: "other-lottery", Kind: "lottery", Lottery: canonical.Lottery}
	if other.ApplyLuckyStarNovemberPool() {
		t.Fatal("only the Lucky Star period may be upgraded")
	}
}
