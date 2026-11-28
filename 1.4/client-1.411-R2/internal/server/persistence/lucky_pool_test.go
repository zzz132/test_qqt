package persistence

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestLuckyStarDailyFreeDrawAccountQuotaAndMidnight(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := t.Context()
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery.FirstRarePity = 1
	cfg, err = s.SaveActivityConfig(ctx, cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	other := cfg
	other.ID, other.Revision = "other-lucky-period", 0
	other, err = s.SaveActivityConfig(ctx, other, "test")
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 0
	if _, err = s.LoadOrCreate(ctx, 102, p); err != nil {
		t.Fatal(err)
	}
	before := activityTime(24).Add(12*time.Hour - time.Second).UTC()
	after := before.Add(time.Second)
	req := activities.Request{ActivityID: cfg.ID, Action: "free-draw", Quantity: 1, RequestID: "free-first"}
	failed := errors.New("test random failure")
	if _, err = s.applyActivityAction(ctx, 101, req, before, func() (uint32, error) { return 0, failed }); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	first, err := s.ApplyActivityAction(ctx, 101, req, before)
	if err != nil || first.MoneyCost != 0 || first.State.Balance != 0 || first.State.DrawCount != 1 || !first.Guaranteed || first.PrizeID != cfg.Lottery.RarePrizeID || !first.State.DailyFreeDrawUsed {
		t.Fatalf("first draw: %+v %v", first, err)
	}
	if state, err := s.ActivityState(ctx, 101, other.ID, before); err != nil || !state.DailyFreeDrawUsed {
		t.Fatal(state, err)
	}
	second := req
	second.ActivityID, second.RequestID = other.ID, "free-second"
	if _, err = s.ApplyActivityAction(ctx, 101, second, before); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 102, second, before); err != nil {
		t.Fatal(err)
	}
	if replay, err := s.ApplyActivityAction(ctx, 101, req, after); err != nil || !replay.Replayed || replay.State.DailyFreeDrawUsed || replay.State.DrawCount != 1 {
		t.Fatal(replay, err)
	}
	if next, err := s.ApplyActivityAction(ctx, 101, second, after); err != nil || next.Replayed || !next.State.DailyFreeDrawUsed || next.State.Balance != 0 || next.State.DrawCount != 1 {
		t.Fatal(next, err)
	}
	paid := req
	paid.Action, paid.RequestID = "draw", "paid"
	if _, err = s.ApplyActivityAction(ctx, 101, paid, after); !errors.Is(err, ErrInsufficientGameMoney) {
		t.Fatal(err)
	}
}

func TestLuckyDefaultEveryPrizeCreditAndThreeDayVIP(t *testing.T) {
	s := activityTestStore(t, 1000000)
	cfg, err := s.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	at := activityTime(24)
	var offset uint32
	for i, prize := range cfg.Lottery.Prizes {
		roll := offset
		offset += prize.Weight
		got, err := s.applyActivityAction(t.Context(), 101, activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 1, RequestID: fmt.Sprintf("all-prizes-%d", i)}, at, func() (uint32, error) { return roll, nil })
		if err != nil || got.PrizeID != prize.ID || got.MoneyCost != 5000 {
			t.Fatalf("prize %s: %+v %v", prize.ID, got, err)
		}
	}
	for id, quantity := range map[uint16]uint32{
		28084: 1, 32010: 1, 32011: 1, 32012: 1, 4055: 1, 30123: 1, 20043: 10, 26010: 1, 294: 2, 20036: 6,
		4034: 1, 1487: 1, 1365: 1, 28086: 1,
		32990: 1, 32991: 1, 32992: 1, 32993: 1, 32994: 1, 32995: 1, 32996: 1, 32997: 1, 32998: 1, 32999: 1, 34000: 1, 34001: 1,
	} {
		item, found, err := s.InventoryItem(t.Context(), 101, id)
		if err != nil || !found || item.NumOfItem != quantity {
			t.Fatalf("item %d: %+v %v", id, item, err)
		}
	}
	profile, err := s.Load(t.Context(), 101)
	if err != nil || profile.GameInfo.Money != 1000000-29*5000+3333+6888 {
		t.Fatal(profile.GameInfo.Money, err)
	}
	for _, id := range []uint16{32014, 32102} {
		if _, found, err := s.InventoryItem(t.Context(), 101, id); err != nil || found {
			t.Fatalf("paused prize %d still awarded: found=%t err=%v", id, found, err)
		}
	}
	changed, expires, err := s.ActivateVIPCard(t.Context(), 101, VIPThreeDayStockID, at)
	if err != nil || !expires.Equal(at.Add(72*time.Hour)) || len(changed) != 2 || changed[1].AvailPeriod != 3*24*60*60 {
		t.Fatal(changed, expires, err)
	}
	if _, _, err = s.ActivateVIPCard(t.Context(), 101, VIPThreeDayStockID, at); err != ErrVIPAlreadyActive {
		t.Fatal(err)
	}
}

func TestLuckyDefaultUpgradeKeepsExistingPoolHistoryAndPity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-period.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	p.GameInfo.Money = 100000
	if err = s.Save(t.Context(), 101, p); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lottery = &activities.LotteryRule{Price: 5000, FirstRarePity: 200, RarePrizeID: "frost-moon-cat", Prizes: []activities.Prize{
		{ID: "money", Grade: "D", Title: "旧糖币奖", Weight: 9950, Reward: activities.Reward{Money: 5000}},
		{ID: "frost-moon-cat", Grade: "S", Title: "旧霜月猫爵", Weight: 50, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 28083, Quantity: 1}}}},
	}}
	old, err := s.SaveActivityConfig(t.Context(), cfg, "old-gm")
	if err != nil {
		t.Fatal(err)
	}
	req := activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 1, RequestID: "old-pet-receipt"}
	if _, err = s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { return 9999, nil }); err != nil {
		t.Fatal(err)
	}
	history, err := s.ListActivityConfigHistory(t.Context(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	current, err := s.GetActivityConfig(t.Context(), cfg.ID)
	if err != nil || !reflect.DeepEqual(old, current) {
		t.Fatal("existing pool overwritten", err)
	}
	after, err := s.ListActivityConfigHistory(t.Context(), cfg.ID)
	if err != nil || !reflect.DeepEqual(history, after) {
		t.Fatal("history overwritten", err)
	}
	current.Lottery = activities.DefaultConfigs()[1].Lottery
	if _, err = s.SaveActivityConfig(t.Context(), current, "apply-default-template"); err != nil {
		t.Fatal(err)
	}
	state, err := s.ActivityState(t.Context(), 101, cfg.ID, activityTime(24))
	if err != nil || state.DrawCount != 1 || !state.FirstRareObtained || state.Inventory[28083] != 1 {
		t.Fatal("progress reset", state, err)
	}
	replay, err := s.ApplyActivityAction(t.Context(), 101, req, activityTime(24))
	if err != nil || !replay.Replayed || len(replay.Reward.Items) != 1 || replay.Reward.Items[0].ItemID != 28083 {
		t.Fatal("old receipt changed", replay, err)
	}
}
