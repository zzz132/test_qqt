package persistence

import (
	"context"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

// twoDrawLucky builds a two-prize pool where every draw returns the same timed
// prize, so the accumulated term is unambiguous.
func twoDrawLucky(t *testing.T, s *PlayerStore, days uint32) activities.Config {
	t.Helper()
	ctx := context.Background()
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery.FirstRarePity = 1000000
	cfg.Lottery.Prizes = []activities.Prize{
		{ID: "timed", Grade: "A", Title: "限时外观", Weight: 9999, DurationDays: days,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}},
		{ID: "night-cat", Grade: "S", Title: "夜幕猫爵卡", Weight: 1,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 28084, Quantity: 1}}}},
	}
	cfg, err = s.SaveActivityConfig(ctx, cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func timedInventoryTerm(t *testing.T, s *PlayerStore, uin uint32, itemID uint16) (game.ItemInfo, time.Duration) {
	t.Helper()
	item, found, err := s.InventoryItem(context.Background(), uin, itemID)
	if err != nil || !found {
		t.Fatalf("item %d missing: found=%t err=%v", itemID, found, err)
	}
	return item, time.Duration(item.AvailPeriod) * time.Second
}

// Two draws of the same 30-day prize must grant 60 days, not 30×quantity×quantity.
func TestActivityTimedPrizeStacksLinearlyNotSquared(t *testing.T) {
	s := activityTestStore(t, 1000000)
	ctx := context.Background()
	cfg := twoDrawLucky(t, s, 30)
	at := activityTime(24)
	term := int64(30) * int64(game.ItemPeriodSecondsPerDay)

	first, err := s.applyActivityAction(ctx, 101, activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 1, RequestID: "timed-1"}, at, func() (uint32, error) { return 0, nil })
	if err != nil || first.DurationDays != 30 || first.PrizeID != "timed" {
		t.Fatalf("first timed draw: %+v %v", first, err)
	}
	item, got := timedInventoryTerm(t, s, 101, 32014)
	if item.BuyTime != uint32(at.Unix()) || int64(got.Seconds()) != term {
		t.Fatalf("first term = %ds at %d, want %ds", int64(got.Seconds()), item.BuyTime, term)
	}
	// Same server timestamp: the accumulated term must be exactly two terms.
	second, err := s.applyActivityAction(ctx, 101, activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 1, RequestID: "timed-2"}, at, func() (uint32, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	item, got = timedInventoryTerm(t, s, 101, 32014)
	if item.NumOfItem != uint32(second.State.Inventory[32014]) {
		t.Fatalf("quantity mismatch %+v", item)
	}
	if int64(got.Seconds()) != 2*term {
		t.Fatalf("two timed draws granted %ds, want %ds (60 days)", int64(got.Seconds()), 2*term)
	}
}

// Lucky Star upgrades each 30-day outfit to 180 days in a ten-draw batch;
// repeated copies still stack linearly.
func TestActivityTenDrawTimedPrizeIsNotSquared(t *testing.T) {
	s := activityTestStore(t, 1000000)
	ctx := context.Background()
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery.FirstRarePity = 1000000
	cfg.Lottery.Prizes = []activities.Prize{
		{ID: "timed", Grade: "A", Title: "限时外观", Weight: 9999, DurationDays: 30,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}},
		{ID: "night-cat", Grade: "S", Title: "夜幕猫爵卡", Weight: 1,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 28084, Quantity: 1}}}},
	}
	if cfg, err = s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	at := activityTime(24)
	// Always sample the first weight unit: "timed" every time.
	got, err := s.applyActivityAction(ctx, 101, tenRequest("timed-ten"), at, func() (uint32, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Draws) != 10 {
		t.Fatalf("draws %d", len(got.Draws))
	}
	timed := 0
	for _, d := range got.Draws {
		if d.PrizeID != "timed" || d.DurationDays != 180 {
			t.Fatalf("unexpected draw %+v", d)
		}
		if d.Reward.Items[0].ItemID == 32014 {
			timed++
		}
	}
	if timed != 10 {
		t.Fatalf("only %d timed item awards", timed)
	}
	term := int64(180) * int64(game.ItemPeriodSecondsPerDay)
	item, duration := timedInventoryTerm(t, s, 101, 32014)
	if int64(duration.Seconds()) != term*10 {
		t.Fatalf("ten timed draws granted %ds, want %ds (1800 days)", int64(duration.Seconds()), term*10)
	}
	if item.NumOfItem != 10 {
		t.Fatalf("quantity %d, want 10", item.NumOfItem)
	}
}

// A permanent prize for the same item ID must win over a timed one: the reward
// can never shorten real permanent ownership.
func TestActivityMixedTermAndPermanentKeepsPermanent(t *testing.T) {
	s := activityTestStore(t, 1000000)
	ctx := context.Background()
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery.FirstRarePity = 1000000
	cfg.Lottery.RarePrizeID = "permanent"
	cfg.Lottery.Prizes = []activities.Prize{
		{ID: "timed", Grade: "A", Title: "限时", Weight: 5000, DurationDays: 30,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}},
		{ID: "permanent", Grade: "A", Title: "永久", Weight: 5000,
			Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}},
	}
	if cfg, err = s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	at := activityTime(24)
	// First draw: timed (value 0). Second draw: permanent (value 5000).
	draw := func(id string, value uint32) {
		t.Helper()
		if _, err := s.applyActivityAction(ctx, 101, activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 1, RequestID: id}, at, func() (uint32, error) { return value, nil }); err != nil {
			t.Fatal(err)
		}
	}
	draw("timed-then-permanent-1", 0)
	if _, duration := timedInventoryTerm(t, s, 101, 32014); int64(duration.Seconds()) != int64(30*game.ItemPeriodSecondsPerDay) {
		t.Fatalf("timed draw must be 30 days, got %ds", int64(duration.Seconds()))
	}
	draw("timed-then-permanent-2", 5000)
	item, duration := timedInventoryTerm(t, s, 101, 32014)
	if item.AvailPeriod != game.LocalPermanentAvailablePeriod || item.BuyTime != 0 {
		t.Fatalf("permanent reward must restore permanent ownership: %+v %s", item, duration)
	}
}

// The sticky 30-day pool must keep every unconsumed account state across the
// migration: progress, claims, inventory and balance.
func TestLuckyMonthlyMigrationPreservesAccountState(t *testing.T) {
	path := t.TempDir() + "/lucky-monthly.sqlite"
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	// Roll the stored config back to the canonical 152 pool, then write state.
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery.Prizes = canonical152PrizesForTest()
	if _, err = saveRawActivityConfig(t, s, cfg); err != nil {
		t.Fatal(err)
	}
	prof := game.DefaultPlayerProfile()
	prof.GameInfo.Money = 1000000
	if _, err = s.LoadOrCreate(ctx, 101, prof); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,137,0)`, activities.LuckyStarID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO activity_daily(activity_id,uin,day_key,counter,count) VALUES(?,101,?,'free-draw',1)`, "@lucky-star", activities.DayKey(activityTime(24))); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period) VALUES(101,32010,2,0,0,0,0,0,4294967295)`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	if len(upgraded.Lottery.Prizes) != 29 || upgraded.Lottery.TotalWeight() != 10000 {
		t.Fatalf("migration did not run: %d prizes", len(upgraded.Lottery.Prizes))
	}
	state, err := s.ActivityState(ctx, 101, activities.LuckyStarID, activityTime(24))
	if err != nil {
		t.Fatal(err)
	}
	if state.DrawCount != 137 || state.FirstRareObtained || !state.DailyFreeDrawUsed || state.Inventory[32010] != 2 {
		t.Fatalf("account state changed: %+v", state)
	}
	if upgraded.Lottery.Price != 5000 || upgraded.Lottery.FirstRarePity != 200 || upgraded.Lottery.RarePrizeID != "night-cat" {
		t.Fatalf("period rules changed: %+v", upgraded.Lottery)
	}
	history, err := s.ListActivityConfigHistory(ctx, activities.LuckyStarID)
	if err != nil || len(history) == 0 {
		t.Fatalf("history: %v %v", history, err)
	}
	if history[0].Actor != LuckyMonthlyMigrationActor {
		t.Fatalf("actor %q", history[0].Actor)
	}
	// Idempotent: reopening must not bump the revision again.
	before := upgraded.Revision
	s.Close()
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil || again.Revision != before {
		t.Fatalf("second start bumped revision %d -> %d (%v)", before, again.Revision, err)
	}
}

// A non-standard GM pool must be preserved even when its weights look right but
// a reward differs.
func TestLuckyMonthlyMigrationRejectsCustomAndRewardEditedPools(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]activities.Prize) []activities.Prize
	}{
		{"reward-item", func(p []activities.Prize) []activities.Prize {
			p[9].Reward.Items[0].ItemID = 32099
			return p
		}},
		{"reward-quantity", func(p []activities.Prize) []activities.Prize {
			p[2].Reward.Items[0].Quantity = 3
			return p
		}},
		{"money", func(p []activities.Prize) []activities.Prize {
			p[0].Reward.Money = 4000
			return p
		}},
		{"price", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !LuckyMonthlyMigrationEnabled {
				t.Skip("migration disabled in this build")
			}
			path := t.TempDir() + "/custom.sqlite"
			s, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			ctx := context.Background()
			cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
			if err != nil {
				t.Fatal(err)
			}
			prizes := canonical152PrizesForTest()
			if tc.mutate != nil {
				prizes = tc.mutate(prizes)
			}
			cfg.Lottery.Prizes = prizes
			if tc.name == "price" {
				// Price is not prize content: the pool may still upgrade, but the
				// reviewed draw price must be preserved afterwards.
				cfg.Lottery.Price = 1234
			}
			cfg, err = saveRawActivityConfig(t, s, cfg)
			if err != nil {
				t.Fatal(err)
			}
			before := cfg.Revision
			s.Close()
			s, err = OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			after, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "price" {
				if after.Lottery.Price != 1234 {
					t.Fatalf("draw price was overwritten: %d", after.Lottery.Price)
				}
				return
			}
			if after.Revision != before || len(after.Lottery.Prizes) != 13 {
				t.Fatalf("custom pool was overwritten: rev %d -> %d, %d prizes", before, after.Revision, len(after.Lottery.Prizes))
			}
		})
	}
}

// A pool whose duplicate IDs still sum to 10000 must not be treated as canonical.
func TestLuckyMonthlyCanonicalRejectsDuplicateIDs(t *testing.T) {
	prizes := canonical152PrizesForTest()
	prizes[1].ID = prizes[0].ID // duplicate ID, weights unchanged
	rule := &activities.LotteryRule{Price: 5000, FirstRarePity: 200, RarePrizeID: "night-cat", Prizes: prizes}
	if activities.IsStandardLuckyStarPool(rule) {
		t.Fatal("duplicate prize IDs must not match a canonical fingerprint")
	}
}

func canonical152PrizesForTest() []activities.Prize {
	item := func(id uint16, n uint32) activities.Reward {
		return activities.Reward{Items: []activities.ItemAmount{{ItemID: id, Quantity: n}}}
	}
	// Exactly the deployed 152 revision-9 pool, including its unique flags.
	prizes := []activities.Prize{
		{ID: "money-3333", Grade: "D", Title: "3333糖币", Weight: 2500, Reward: activities.Reward{Money: 3333}},
		{ID: "rescue-pack", Grade: "D", Title: "急救包×6", Weight: 2500, Reward: item(20036, 6)},
		{ID: "small-bugle", Grade: "C", Title: "小喇叭×2", Weight: 1000, Reward: item(294, 2)},
		{ID: "stamina-big", Grade: "C", Title: "大体力药水×2", Weight: 1000, Reward: item(20043, 2)},
		{ID: "money-6888", Grade: "B", Title: "6888糖币", Weight: 1000, Reward: activities.Reward{Money: 6888}},
		{ID: "true-tome", Grade: "B", Title: "真·糖泡天书x1", Weight: 300, Reward: item(4055, 1)},
		{ID: "vip-three-day", Grade: "B", Title: "VIP3日卡x1", Weight: 300, Reward: item(30123, 1)},
		{ID: "stamina-large", Grade: "B", Title: "大体力药水x8", Weight: 300, Reward: item(20043, 8)},
		{ID: "hazeInut", Grade: "B", Title: "榛子仁巧克力x1", Weight: 300, Reward: item(26010, 1)},
		{ID: "satan-bubble", Grade: "A", Title: "撒旦之链", Weight: 250, Reward: item(32010, 1), UniquePerRound: true},
		{ID: "satan-background", Grade: "A", Title: "撒旦之链背景", Weight: 250, Reward: item(32011, 1), UniquePerRound: true},
		{ID: "satan-namecard", Grade: "A", Title: "撒旦之链名片", Weight: 250, Reward: item(32012, 1), UniquePerRound: true},
		{ID: "night-cat", Grade: "S", Title: "夜幕猫爵", Weight: 50, Reward: item(28084, 1), UniquePerRound: true},
	}
	return prizes
}

func saveRawActivityConfig(t *testing.T, s *PlayerStore, cfg activities.Config) (activities.Config, error) {
	t.Helper()
	// Keep the revision read from the store: SaveActivityConfig is optimistic.
	return s.SaveActivityConfig(context.Background(), cfg, "test")
}
