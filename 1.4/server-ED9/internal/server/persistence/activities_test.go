package persistence

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func activityTestStore(t *testing.T, money uint32, items ...game.ItemInfo) *PlayerStore {
	t.Helper()
	s, err := OpenPlayerStore(filepath.Join(t.TempDir(), "activities.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = money
	p.Inventory = items
	if _, err = s.LoadOrCreate(context.Background(), 101, p); err != nil {
		t.Fatal(err)
	}
	return s
}
func activityTime(day int) time.Time {
	return activities.DefaultConfigs()[0].StartsAt.AddDate(0, 0, day-24).Add(12 * time.Hour)
}
func activityReq(action, key string) activities.Request {
	return activities.Request{ActivityID: activities.HalloweenID, RequestID: key, Action: action, Quantity: 1}
}

// Select a named outcome from the configured pool, rather than assuming the
// rare prize remains the last weight unit when a new period adds prizes.
func activityPrizeRoll(t *testing.T, s *PlayerStore, activityID, prizeID string) uint32 {
	t.Helper()
	cfg, err := s.GetActivityConfig(t.Context(), activityID)
	if err != nil {
		t.Fatal(err)
	}
	var offset uint32
	for _, prize := range cfg.Lottery.Prizes {
		if prize.ID == prizeID {
			return offset
		}
		offset += prize.Weight
	}
	t.Fatalf("prize %q absent from %s", prizeID, activityID)
	return 0
}
func pickupReq(source, key string) activities.Request {
	id := activities.CandyID
	if source == activities.SourceBossHigh {
		id = activities.GiftBoxID
	}
	return activities.Request{ActivityID: activities.HalloweenID, RequestID: key, Action: "pickup", Quantity: 1, Source: source, PickupID: "scene:" + key, ExpectedItemID: id}
}
func TestActivityBuyDailyIdempotencyAndMidnight(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 100000)
	at := time.Date(2026, 10, 30, 15, 59, 59, 0, time.UTC)
	req := activityReq("buy", "buy1")
	got, err := s.ApplyActivityAction(ctx, 101, req, at)
	if err != nil {
		t.Fatal(err)
	}
	if got.State.Balance != 95000 || got.State.Inventory[activities.CandyID] != 1 {
		t.Fatal(got)
	}
	got, err = s.ApplyActivityAction(ctx, 101, req, at.Add(time.Second))
	if err != nil || !got.Replayed || got.State.Balance != 95000 || got.State.DailyCounts["buy"] != 0 {
		t.Fatalf("replay %+v %v", got, err)
	}
	bad := req
	bad.Quantity = 2
	if _, err = s.ApplyActivityAction(ctx, 101, bad, at); !errors.Is(err, activities.ErrRequestConflict) {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("buy", "buy2"), at); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("buy", "buy3"), at); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	got, err = s.ApplyActivityAction(ctx, 101, activityReq("buy", "tomorrow"), at.Add(time.Second))
	if err != nil || got.State.DailyCounts["buy"] != 1 || got.State.Inventory[activities.CandyID] != 3 {
		t.Fatalf("%+v %v", got, err)
	}
	transactions, err := s.ListActivityTransactions(ctx, 101, activities.HalloweenID, 100)
	if err != nil || len(transactions) != 3 {
		t.Fatalf("receipts %d %v", len(transactions), err)
	}
}
func TestActivityPickupGlobalDedupLimitsAndSwitches(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 10000)
	at := activityTime(24)
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	if _, err := s.LoadOrCreate(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	cfg.DisplayEnabled = false
	cfg.ClaimEnabled = false
	cfg.DropEnabled = false
	if _, err := s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	// Display and claim switches do not block already-landed valid pickups.
	for i := 0; i < 8; i++ {
		if _, err := s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceCompetitive, fmt.Sprintf("normal%d", i)), at); err != nil {
			t.Fatal(err)
		}
	}
	req := pickupReq(activities.SourceCompetitive, "quota-full")
	if _, err := s.PickupActivityItem(ctx, 101, req, at); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	if _, err := s.PickupActivityItem(ctx, 102, req, at); err != nil {
		t.Fatalf("full player consumed ground object: %v", err)
	}
	req.RequestID = "another-request"
	if _, err := s.PickupActivityItem(ctx, 102, req, at); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceBoss5, fmt.Sprintf("five%d", i)), at); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		if _, err := s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceBossHigh, fmt.Sprintf("high%d", i)), at); err != nil {
			t.Fatal(err)
		}
	}
	state, err := s.ActivityState(ctx, 101, cfg.ID, at)
	if err != nil || state.Inventory[activities.CandyID] != 14 || state.Inventory[activities.GiftBoxID] != 8 {
		t.Fatalf("%+v %v", state, err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, pickupReq(activities.SourceBoss5, "public-pickup"), at); !errors.Is(err, activities.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("login", "claim-off"), at); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	cfg, _ = s.GetActivityConfig(ctx, cfg.ID)
	cfg.ClaimEnabled = true
	if _, err = s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("login", "display-off"), at); err != nil {
		t.Fatal(err)
	}
	wrong := pickupReq(activities.SourceCompetitive, "wrong-item")
	wrong.ExpectedItemID = activities.GiftBoxID
	if _, err = s.PickupActivityItem(ctx, 102, wrong, at); !errors.Is(err, activities.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestActivityConcurrentGroundClaim(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 10000)
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	if _, err := s.LoadOrCreate(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, uin := range []uint32{101, 102} {
		wg.Add(1)
		go func(u uint32) {
			defer wg.Done()
			<-start
			req := pickupReq(activities.SourceCompetitive, "shared")
			_, err := s.PickupActivityItem(ctx, u, req, activityTime(24))
			results <- err
		}(uin)
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, activities.ErrPickupClaimed) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("awarded %d times", success)
	}
}
func TestActivityAtomicFailuresAndRetry(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 10000)
	at := activityTime(24)
	req := activityReq("buy", "retry")
	// Fail at the final receipt, after inventory/money/quota have been changed.
	if _, err := s.db.Exec(`CREATE TRIGGER activity_test_fail BEFORE INSERT ON activity_receipts BEGIN SELECT RAISE(ABORT,'injected receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req, at); err == nil {
		t.Fatal("expected transaction failure")
	}
	state, _ := s.ActivityState(ctx, 101, activities.HalloweenID, at)
	if state.Balance != 10000 || state.Inventory[activities.CandyID] != 0 || state.DailyCounts["buy"] != 0 {
		t.Fatal(state)
	}
	if _, err := s.db.Exec(`DROP TRIGGER activity_test_fail`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req, at); err != nil {
		t.Fatal(err)
	}
	// Reward overflow must also leave money and daily quota untouched.
	if err := s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(activities.CandyID, math.MaxUint32)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, activityReq("buy", "overflow"), at); !errors.Is(err, ErrRewardLimitReached) {
		t.Fatal(err)
	}
	state, _ = s.ActivityState(ctx, 101, activities.HalloweenID, at)
	if state.Balance != 5000 || state.DailyCounts["buy"] != 1 || state.Inventory[activities.CandyID] != math.MaxUint32 {
		t.Fatal(state)
	}
}
func TestActivityInventoryCapacityDoesNotConsumeQuota(t *testing.T) {
	items := make([]game.ItemInfo, game.MaxInventoryKindCount)
	for i := range items {
		items[i] = game.NewPermanentItemInfo(uint16(1000+i), 1)
	}
	ctx := context.Background()
	s := activityTestStore(t, 10000, items...)
	req := activityReq("buy", "full")
	if _, err := s.ApplyActivityAction(ctx, 101, req, activityTime(24)); !errors.Is(err, ErrInventoryKindLimitReached) {
		t.Fatal(err)
	}
	state, _ := s.ActivityState(ctx, 101, activities.HalloweenID, activityTime(24))
	if state.Balance != 10000 || state.DailyCounts["buy"] != 0 {
		t.Fatal(state)
	}
	if err := s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(1000, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req, activityTime(24)); err != nil {
		t.Fatal(err)
	}
}
func TestActivityRedeemOnceRevisionAndHistory(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 0, game.NewPermanentItemInfo(activities.CandyID, 40))
	at := activityTime(24)
	cfg, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	req := activityReq("redeem", "background")
	req.OfferID = "background"
	req.ConfigRevision = cfg.Revision
	got, err := s.ApplyActivityAction(ctx, 101, req, at)
	if err != nil || got.State.Inventory[32001] != 1 || got.State.Inventory[activities.CandyID] != 10 {
		t.Fatalf("%+v %v", got, err)
	}
	cfg.Title = "changed"
	newCfg, err := s.SaveActivityConfig(ctx, cfg, "tester")
	if err != nil || newCfg.Revision != 2 {
		t.Fatal(newCfg, err)
	}
	if _, err = s.SaveActivityConfig(ctx, cfg, "stale"); !errors.Is(err, activities.ErrRevisionConflict) {
		t.Fatal(err)
	}
	req.ConfigRevision = newCfg.Revision
	got, err = s.ApplyActivityAction(ctx, 101, req, at)
	if err != nil || !got.Replayed || got.State.Inventory[32001] != 1 {
		t.Fatalf("replay %+v %v", got, err)
	}
	req.RequestID = "new"
	req.ConfigRevision = 0
	if _, err = s.ApplyActivityAction(ctx, 101, req, at); !errors.Is(err, activities.ErrAlreadyClaimed) {
		t.Fatal(err)
	}
	req = activityReq("login", "stale")
	req.ConfigRevision = 1
	if _, err = s.ApplyActivityAction(ctx, 101, req, at); !errors.Is(err, activities.ErrRevisionConflict) {
		t.Fatal(err)
	}
	history, err := s.ListActivityConfigHistory(ctx, cfg.ID)
	if err != nil || len(history) != 2 || history[1].Config.Title == "changed" {
		t.Fatal(history, err)
	}
}
func TestActivityEndWindowsAndOfflineCleanup(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 10000, game.NewPermanentItemInfo(activities.CandyID, 3), game.NewPermanentItemInfo(activities.GiftBoxID, 4))
	nov := func(day int) time.Time { return time.Date(2026, 11, day+6, 0, 0, 0, 0, activities.Beijing) }
	if _, err := s.ApplyActivityAction(ctx, 101, activityReq("login", "late-login"), nov(14)); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, activityReq("buy", "extended-buy"), nov(16)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, activityReq("convert", "early-convert"), nov(15)); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	got, err := s.ApplyActivityAction(ctx, 101, activityReq("convert", "convert"), nov(16))
	if err != nil || got.State.Balance != 7000 || got.State.Inventory[activities.CandyID] != 3 {
		t.Fatal(got, err)
	}
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 10)}
	if _, err = s.LoadOrCreate(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	cfg.Status = "draft"
	cfg.CleanupItemIDs = nil
	if _, err = s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	cleaned, err := s.CleanupExpiredActivities(ctx, nov(17))
	if err != nil || len(cleaned.Accounts) != 2 || cleaned.ItemsRemoved != 17 {
		t.Fatal(cleaned, err)
	}
	state, err := s.ActivityState(ctx, 101, cfg.ID, nov(17))
	if err != nil || state.Inventory[activities.CandyID] != 0 || state.Inventory[activities.GiftBoxID] != 0 || state.Balance != 7000 {
		t.Fatal(state, err)
	}
	cleaned, err = s.CleanupExpiredActivities(ctx, nov(17))
	if err != nil || len(cleaned.Accounts) != 0 {
		t.Fatal(cleaned, err)
	}
	transactions, err := s.ListActivityTransactions(ctx, 101, cfg.ID, 100)
	if err != nil || len(transactions) != 2 {
		t.Fatal(transactions, err)
	}
}
func TestActivityCleanupProtectsConcurrentSharedMaterial(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 0, game.NewPermanentItemInfo(activities.CandyID, 3))
	cfg := activities.DefaultConfigs()[0]
	cfg.ID = "overlap"
	cfg.Revision = 0
	cfg.ClaimEndsAt = cfg.ClaimEndsAt.AddDate(0, 0, 2)
	cfg.CleanupAt = cfg.ClaimEndsAt
	if _, err := s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	cleaned, err := s.CleanupExpiredActivities(ctx, time.Date(2026, 11, 23, 0, 0, 0, 0, activities.Beijing))
	if err != nil || cleaned.ItemsRemoved != 0 {
		t.Fatal(cleaned, err)
	}
	cleaned, err = s.CleanupExpiredActivities(ctx, time.Date(2026, 11, 25, 0, 0, 0, 0, activities.Beijing))
	if err != nil || cleaned.ItemsRemoved != 3 {
		t.Fatal(cleaned, err)
	}
}
func TestActivityLotteryPityReplaysAndNaturalRepeat(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 2000000)
	at := activityTime(24)
	ordinary := func() (uint32, error) { return 2500, nil }
	rareRoll := activityPrizeRoll(t, s, activities.LuckyStarID, "night-cat")
	rare := func() (uint32, error) { return rareRoll, nil }
	request := func(i int) activities.Request {
		return activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: fmt.Sprintf("draw-%d", i)}
	}
	for i := 1; i <= 200; i++ {
		got, err := s.applyActivityAction(ctx, 101, request(i), at, ordinary)
		if err != nil {
			t.Fatalf("draw %d: %v", i, err)
		}
		if (i == 200) != got.Guaranteed {
			t.Fatalf("draw %d guaranteed=%v", i, got.Guaranteed)
		}
	}
	state, err := s.ActivityState(ctx, 101, activities.LuckyStarID, at)
	if err != nil || state.DrawCount != 200 || !state.FirstRareObtained || state.Inventory[28084] != 1 || state.Balance != 1000000 {
		t.Fatal(state, err)
	}
	got, err := s.applyActivityAction(ctx, 101, request(200), at, rare)
	if err != nil || !got.Replayed || got.State.DrawCount != 200 || got.State.Inventory[28084] != 1 {
		t.Fatal(got, err)
	}
	// Selling/removing the card does not reset progress.
	if err = s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(28084, 0)); err != nil {
		t.Fatal(err)
	}
	got, err = s.applyActivityAction(ctx, 101, request(201), at, ordinary)
	if err != nil || got.Guaranteed || got.State.Inventory[28084] != 0 {
		t.Fatal(got, err)
	}
	got, err = s.applyActivityAction(ctx, 101, request(202), at, rare)
	if err != nil || got.Guaranteed || got.State.Inventory[28084] != 1 {
		t.Fatal(got, err)
	}
	got, err = s.applyActivityAction(ctx, 101, request(203), at, rare)
	if err != nil || got.State.Inventory[28084] != 2 {
		t.Fatal(got, err)
	}
	// Early first hit completes pity immediately; even count 199 cannot restart it.
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 50000
	p.Inventory = nil
	if _, err = s.LoadOrCreate(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	got, err = s.applyActivityAction(ctx, 102, request(1), at, rare)
	if err != nil || !got.State.FirstRareObtained {
		t.Fatal(got, err)
	}
	if _, err = s.db.Exec(`UPDATE activity_progress SET draw_count=199 WHERE uin=102 AND activity_id=?`, activities.LuckyStarID); err != nil {
		t.Fatal(err)
	}
	got, err = s.applyActivityAction(ctx, 102, request(2), at, ordinary)
	if err != nil || got.Guaranteed || got.State.Inventory[28084] != 1 {
		t.Fatal(got, err)
	}
}
func TestActivityLotteryFailedGrantDoesNotCount(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 5000, game.NewPermanentItemInfo(28084, math.MaxUint32))
	at := activityTime(24)
	req := activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: "overflow"}
	if _, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 9999, nil }); !errors.Is(err, ErrRewardLimitReached) {
		t.Fatal(err)
	}
	state, _ := s.ActivityState(ctx, 101, activities.LuckyStarID, at)
	if state.Balance != 5000 || state.DrawCount != 0 || state.FirstRareObtained {
		t.Fatal(state)
	}
	if err := s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(28084, 0)); err != nil {
		t.Fatal(err)
	}
	// A 3333-coin prize still consumes a successful draw and records its receipt.
	got, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 0, nil })
	if err != nil || got.State.Balance != 3333 || got.State.DrawCount != 1 || got.PrizeID != "money-3333" {
		t.Fatal(got, err)
	}
}

func TestActivityRestartKeepsRevisionReceiptsAndProgress(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "restart.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 10000
	p.Inventory = nil
	if _, err = s.LoadOrCreate(ctx, 101, p); err != nil {
		t.Fatal(err)
	}
	req := activities.Request{ActivityID: activities.LuckyStarID, RequestID: "persistent", Action: "draw"}
	rareRoll := activityPrizeRoll(t, s, activities.LuckyStarID, "night-cat")
	if _, err = s.applyActivityAction(ctx, 101, req, activityTime(24), func() (uint32, error) { return rareRoll, nil }); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Title = "Saved revision"
	if _, err = s.SaveActivityConfig(ctx, cfg, "gm"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err = s.GetActivityConfig(ctx, cfg.ID)
	if err != nil || cfg.Revision != 2 || cfg.Title != "Saved revision" {
		t.Fatal(cfg, err)
	}
	got, err := s.ApplyActivityAction(ctx, 101, req, activityTime(25))
	if err != nil || !got.Replayed || got.State.DrawCount != 1 || !got.State.FirstRareObtained || got.State.Inventory[28084] != 1 || got.State.Balance != 5000 {
		t.Fatal(got, err)
	}
}
func TestActivityBundleAndConversionOverflow(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, game.MaxGameMoney, game.NewPermanentItemInfo(activities.CandyID, 20))
	at := activities.DefaultConfigs()[0].Convert.StartsAt.Add(12 * time.Hour)
	if _, err := s.ApplyActivityAction(ctx, 101, activityReq("convert", "overflow"), at); !errors.Is(err, ErrRewardLimitReached) {
		t.Fatal(err)
	}
	state, _ := s.ActivityState(ctx, 101, activities.HalloweenID, at)
	if state.Inventory[activities.CandyID] != 20 || state.Balance != game.MaxGameMoney {
		t.Fatal(state)
	}
	cfg := activities.Config{ID: "bundle-test", Kind: "gift", Title: "Bundle", Status: "published", DisplayEnabled: true, ClaimEnabled: true, StartsAt: activityTime(24), EarnEndsAt: activityTime(26), ClaimEndsAt: activityTime(26),
		Offers: []activities.Offer{{ID: "fixed-bundle", Title: "Fixed contents", OncePerPeriod: true, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 33001, Quantity: 2}, {ItemID: 33002, Quantity: 3}}}}}}
	if _, err := s.SaveActivityConfig(ctx, cfg, "gm"); err != nil {
		t.Fatal(err)
	}
	req := activities.Request{ActivityID: cfg.ID, RequestID: "bundle", Action: "redeem", OfferID: "fixed-bundle"}
	got, err := s.ApplyActivityAction(ctx, 101, req, activityTime(25))
	if err != nil || got.State.Inventory[33001] != 2 || got.State.Inventory[33002] != 3 || got.State.Balance != game.MaxGameMoney {
		t.Fatal(got, err)
	}
	req.RequestID = "again"
	if _, err = s.ApplyActivityAction(ctx, 101, req, activityTime(25)); !errors.Is(err, activities.ErrAlreadyClaimed) {
		t.Fatal(err)
	}
}

func TestActivityLotteryFullBagCannotFilterPrizesToFreePity(t *testing.T) {
	items := make([]game.ItemInfo, game.MaxInventoryKindCount)
	for i := range items {
		items[i] = game.NewPermanentItemInfo(uint16(1000+i), 1)
	}
	s := activityTestStore(t, 5000, items...)
	ctx := context.Background()
	at := activityTime(24)
	called := false
	req := activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: "full-bag"}
	_, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { called = true; return 0, nil })
	if !errors.Is(err, ErrInventoryKindLimitReached) || called {
		t.Fatalf("pool should fail before entropy: called=%v err=%v", called, err)
	}
	state, err := s.ActivityState(ctx, 101, activities.LuckyStarID, at)
	if err != nil || state.Balance != 5000 || state.DrawCount != 0 {
		t.Fatal(state, err)
	}
	// Every individual outcome can fit into one free slot. Do not demand space
	// for the whole thirteen-prize pool at once.
	if err = s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(1000, 0)); err != nil {
		t.Fatal(err)
	}
	got, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 0, nil })
	if err != nil || got.State.DrawCount != 1 || got.State.Balance != 3333 {
		t.Fatal(got, err)
	}
}

func TestActivityGuaranteedDrawOnlyRequiresGuaranteedPrizeCapacity(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 5000, game.NewPermanentItemInfo(20036, math.MaxUint32))
	if _, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,?,199,0)`, activities.LuckyStarID, 101); err != nil {
		t.Fatal(err)
	}
	req := activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: "guaranteed"}
	got, err := s.applyActivityAction(ctx, 101, req, activityTime(24), func() (uint32, error) { return 2500, nil })
	if err != nil || !got.Guaranteed || got.State.Inventory[28084] != 1 || got.State.Balance != 0 {
		t.Fatal(got, err)
	}
}
