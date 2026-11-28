package persistence

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func newBubbleLotteryTest(t *testing.T, stock uint32, items ...game.ItemInfo) (*PlayerStore, activities.Config, time.Time) {
	t.Helper()
	s, err := OpenPlayerStore(filepath.Join(t.TempDir(), "bubble.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	at := time.Now().Truncate(time.Second)
	cfg := activities.BubbleLotteryTemplate()
	cfg.ID, cfg.Status, cfg.DisplayEnabled, cfg.ClaimEnabled = "bubble-test", "published", true, true
	cfg.StartsAt, cfg.EarnEndsAt, cfg.ClaimEndsAt = at.Add(-time.Hour), at.Add(time.Hour), at.Add(time.Hour)
	cfg.Lottery.FirstRarePity = 3
	cfg.Lottery.Prizes = []activities.Prize{cfg.Lottery.Prizes[0], cfg.Lottery.Prizes[1], cfg.Lottery.Prizes[10]}
	cfg.Lottery.Prizes[2].Weight, cfg.Lottery.Prizes[2].DurationDays = 9000, 60
	cfg, err = s.SaveActivityConfig(t.Context(), cfg, "gm")
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = append(items, game.NewPermanentItemInfo(activities.BubbleLotteryCardID, stock))
	if err = s.Save(t.Context(), 101, profile); err != nil {
		t.Fatal(err)
	}
	return s, cfg, at
}

func TestBubbleLotteryTenDrawPityTermAndReplay(t *testing.T) {
	const day = game.ItemPeriodSecondsPerDay
	item := game.NewPermanentItemInfo(1698, 1)
	item.BuyTime, item.AvailPeriod = uint32(time.Now().Unix()), 30*day
	s, cfg, at := newBubbleLotteryTest(t, 12, item)
	req := activities.Request{ActivityID: cfg.ID, Action: "draw", RequestID: "batch", Quantity: 10, ConfigRevision: cfg.Revision}
	got, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { return 9000, nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Draws) != 10 || got.ItemCost.Quantity != 10 || got.State.Inventory[4237] != 2 || got.State.DrawCount != 10 || got.State.Balance != game.DefaultPlayerProfile().GameInfo.Money {
		t.Fatal(got)
	}
	for i, award := range got.Draws {
		if i == 2 {
			if award.Grade != "S" || !award.Guaranteed || award.DurationDays != 180 {
				t.Fatal(i, award)
			}
		} else if award.Grade != "D" || award.Guaranteed || award.DurationDays != 60 {
			t.Fatal(i, award)
		}
	}
	profile, err := s.Load(t.Context(), 101)
	if err != nil {
		t.Fatal(err)
	}
	for _, stored := range profile.Inventory {
		if stored.ItemID == 1621 && (stored.NumOfItem != 1 || stored.AvailPeriod != 180*day) {
			t.Fatal(stored)
		}
		if stored.ItemID == 1698 && (stored.NumOfItem != 1 || stored.AvailPeriod != item.BuyTime+570*day-uint32(at.Unix())) {
			t.Fatal(stored)
		}
	}
	cfg.Lottery.Prizes[0].DurationDays = 90
	cfg.DisplayEnabled = false
	if _, err = s.SaveActivityConfig(t.Context(), cfg, "edit"); err != nil {
		t.Fatal(err)
	}
	replay, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { t.Fatal("replay drew again"); return 0, nil })
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Draws, got.Draws) || replay.State.DrawCount != 10 {
		t.Fatal(replay, err)
	}
}

func TestBubbleLotteryPermanentExclusionAndBatchRollback(t *testing.T) {
	s, cfg, at := newBubbleLotteryTest(t, 12, game.NewPermanentItemInfo(1621, 1))
	req := activities.Request{ActivityID: cfg.ID, Action: "draw", RequestID: "failed", Quantity: 10}
	state, err := s.ActivityState(t.Context(), 101, cfg.ID, at)
	if err != nil || !state.BubbleLottery.HasS || state.BubbleLottery.Weights[cfg.Lottery.RarePrizeID] != 0 {
		t.Fatal(state, err)
	}
	rolls := 0
	injected := errors.New("rng failed")
	_, err = s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) {
		rolls++
		if rolls == 2 {
			return 0, injected
		}
		return 0, nil
	})
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	state, err = s.ActivityState(t.Context(), 101, cfg.ID, at)
	if err != nil || state.DrawCount != 0 || state.Inventory[4237] != 12 || state.Inventory[1138] != 0 {
		t.Fatal(state, err)
	}
	// With only A eligible among the unique prizes, winning A completes
	// this round. A fresh round has its own progress while S stays excluded.
	req.RequestID, req.Quantity = "single", 1
	got, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { return 0, nil })
	if err != nil || got.Draws[0].Grade != "A" || got.State.LotteryRound != 2 || got.State.BubbleLottery.RoundDraws != 0 {
		t.Fatal(got, err)
	}
}

func TestWingLotterySwitchAndDrawsAreIndependent(t *testing.T) {
	s, bubble, at := newBubbleLotteryTest(t, 2, game.NewPermanentItemInfo(activities.WingLotteryCardID, 13))
	ctx := t.Context()
	wing, err := s.GetActivityConfig(ctx, activities.WingLotteryDraft().ID)
	if err != nil || wing.Status != "draft" || len(wing.Lottery.Prizes) != 3 || wing.Lottery.FirstRarePity != 0 {
		t.Fatal(wing, err)
	}
	for i, id := range []uint16{1863, 2005, 84} {
		p := &wing.Lottery.Prizes[i]
		if p.Reward.Items[0].ItemID != id || p.Weight != 0 || p.DurationDays != 0 {
			t.Fatal(p)
		}
		p.Grade, p.Weight, p.DurationDays, p.UniquePerRound = []string{"S", "A", "D"}[i], []uint32{200, 800, 9000}[i], 30, i < 2
	}
	wing.Lottery.FirstRarePity, wing.Lottery.RarePrizeID = 3, "wing-1863"
	wing.Status, wing.DisplayEnabled, wing.ClaimEnabled = "published", true, true
	wing.StartsAt, wing.EarnEndsAt, wing.ClaimEndsAt = bubble.StartsAt, bubble.EarnEndsAt, bubble.ClaimEndsAt
	wing, err = s.SaveActivityConfig(ctx, wing, "gm")
	if err != nil {
		t.Fatal(err)
	}
	roll := func() (uint32, error) { return 9000, nil }
	single := activities.Request{ActivityID: wing.ID, Action: "draw", RequestID: "shared-token", Quantity: 1}
	if _, err = s.applyActivityAction(ctx, 101, single, at, roll); !errors.Is(err, activities.ErrCardLotteryClosed) {
		t.Fatal("wing default", err)
	}
	bubbleReq := single
	bubbleReq.ActivityID = bubble.ID
	if first, err := s.applyActivityAction(ctx, 101, bubbleReq, at, roll); err != nil || first.ItemCost.ItemID != 4237 {
		t.Fatal("bubble default", first, err)
	}
	if err = s.SetCardLotteryEnabled(ctx, wing.Kind, true); err != nil {
		t.Fatal(err)
	}
	first, err := s.applyActivityAction(ctx, 101, single, at, roll)
	if err != nil || first.ItemCost.ItemID != 4238 || first.State.Inventory[4238] != 12 || first.State.Inventory[4237] != 1 ||
		len(first.Draws) != 1 || first.Draws[0].PrizeID != "wing-84" || first.State.BubbleLottery.RoundDraws != 1 {
		t.Fatal(first, err)
	}
	if err = s.SetCardLotteryEnabled(ctx, wing.Kind, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ActivityState(ctx, 101, wing.ID, at); !errors.Is(err, activities.ErrCardLotteryClosed) {
		t.Fatal("closed view", err)
	}
	replay, err := s.applyActivityAction(ctx, 101, single, at, func() (uint32, error) { t.Fatal("replay drew again"); return 0, nil })
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Draws, first.Draws) || replay.State.Inventory[4238] != 12 {
		t.Fatal(replay, err)
	}
	batch := single
	batch.RequestID, batch.Quantity = "wing-batch", 10
	if _, err = s.applyActivityAction(ctx, 101, batch, at, roll); !errors.Is(err, activities.ErrCardLotteryClosed) {
		t.Fatal("closed ten-draw", err)
	}
	if err = s.SetCardLotteryEnabled(ctx, bubble.Kind, false); err != nil {
		t.Fatal(err)
	}
	if err = s.SetCardLotteryEnabled(ctx, wing.Kind, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.applyActivityAction(ctx, 101, batch, at, roll)
	if err != nil || got.ItemCost.ItemID != 4238 || got.ItemCost.Quantity != 10 || got.State.DrawCount != 11 ||
		got.State.Inventory[4238] != 2 || got.State.Inventory[4237] != 1 || len(got.Draws) != 10 ||
		!got.Draws[1].Guaranteed || got.Draws[1].PrizeID != "wing-1863" {
		t.Fatal(got, err)
	}
	if enabled, err := s.CardLotteryEnabled(ctx, bubble.Kind); err != nil || enabled {
		t.Fatal("wing reopened bubble", enabled, err)
	}
	for _, check := range []struct {
		id   string
		want int
	}{{bubble.ID, 1}, {wing.ID, 2}} {
		rows, err := s.ListActivityTransactions(ctx, 101, check.id, 10)
		if err != nil || len(rows) != check.want {
			t.Fatal(check, rows, err)
		}
	}
}
