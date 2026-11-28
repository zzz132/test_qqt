package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"reflect"
	"testing"
)

func configureRoundLottery(t *testing.T, s *PlayerStore) activities.Config {
	t.Helper()
	c, err := s.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	c.Lottery.Prizes = []activities.Prize{
		{ID: "a", Title: "A", Grade: "A", Weight: 4000, UniquePerRound: true, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 20055, Quantity: 1}}}},
		{ID: "b", Title: "B", Grade: "B", Weight: 4000, UniquePerRound: true, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 20056, Quantity: 1}}}},
		{ID: "s", Title: "S", Grade: "S", Weight: 1000, UniquePerRound: true, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 28083, Quantity: 1}}}},
		{ID: "coins", Title: "糖币", Grade: "D", Weight: 1000, Reward: activities.Reward{Money: 5000}},
	}
	c.Lottery.RarePrizeID = "s"
	c, err = s.SaveActivityConfig(t.Context(), c, "round-test")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLotteryRoundsCrossTenAndSurviveReplayRestartAndConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "round.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 200000
	p.Inventory = nil
	if _, err = s.LoadOrCreate(t.Context(), 101, p); err != nil {
		t.Fatal(err)
	}
	c := configureRoundLottery(t, s)
	req := tenRequest("round-ten")
	got, err := s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	if got.State.LotteryRound != 4 || got.State.DrawCount != 10 || !got.State.FirstRareObtained || !reflect.DeepEqual(got.State.RoundPrizes, []string{"a"}) {
		t.Fatal(got)
	}
	for i, d := range got.Draws {
		if d.PrizeID != []string{"a", "b", "s"}[i%3] || d.Round != uint64(i/3+1) || d.Guaranteed {
			t.Fatal(i, d)
		}
	}
	if got.State.Inventory[20055] != 4 || got.State.Inventory[20056] != 3 || got.State.Inventory[28083] != 3 || got.State.Balance != 150000 {
		t.Fatal(got.State)
	}
	c.Lottery.Price = 6000
	if _, err = s.SaveActivityConfig(t.Context(), c, "edit-price"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { t.Fatal("replay RNG"); return 0, nil })
	if err != nil || !again.Replayed || !reflect.DeepEqual(got.Draws, again.Draws) || again.State.LotteryRound != 4 || again.State.Balance != 150000 || !again.State.FirstRareObtained {
		t.Fatal(again, err)
	}
	// The saved price changes, but the round and the immutable original receipt do not.
	if again.MoneyCost != 50000 || again.State.DrawCount != 10 || !reflect.DeepEqual(again.State.RoundPrizes, []string{"a"}) {
		t.Fatal(again)
	}
	next := req
	next.RequestID = "after-restart"
	next.Quantity = 1
	r, err := s.applyActivityAction(t.Context(), 101, next, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || r.PrizeID != "b" || r.DrawRound != 4 || r.State.Balance != 144000 {
		t.Fatal(r, err)
	}
	if _, err = s.LoadOrCreate(t.Context(), 102, p); err != nil {
		t.Fatal(err)
	}
	other, err := s.applyActivityAction(t.Context(), 102, next, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || other.PrizeID != "a" || other.DrawRound != 1 {
		t.Fatal(other, err)
	}
	c, _ = s.GetActivityConfig(t.Context(), c.ID)
	c.ID = "new-round-period"
	c.Revision = 0
	if _, err = s.SaveActivityConfig(t.Context(), c, "new-period"); err != nil {
		t.Fatal(err)
	}
	next.ActivityID = c.ID
	other, err = s.applyActivityAction(t.Context(), 101, next, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || other.PrizeID != "a" || other.DrawRound != 1 || other.State.FirstRareObtained {
		t.Fatal(other, err)
	}
}

func TestLotteryRoundCoinsRepeatAndFirstPityStaysPeriodScoped(t *testing.T) {
	s := activityTestStore(t, 200000)
	configureRoundLottery(t, s)
	if _, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,195,0)`, activities.LuckyStarID); err != nil {
		t.Fatal(err)
	}
	values := []uint32{0, 5000, 5000, 5000, 0, 0, 0}
	want := []string{"a", "coins", "coins", "coins", "s", "b", "a"}
	for i, value := range values {
		r, err := s.applyActivityAction(t.Context(), 101, activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: fmt.Sprint("pity-", i), Quantity: 1}, activityTime(24), func() (uint32, error) { return value, nil })
		if err != nil || r.PrizeID != want[i] || r.Guaranteed != (i == 4) || r.State.DrawCount != uint64(196+i) {
			t.Fatal(i, r, err)
		}
		if i == 5 && r.State.LotteryRound != 2 {
			t.Fatal("did not advance after last unique", r)
		}
		if i == 6 && (r.DrawRound != 2 || !r.State.FirstRareObtained) {
			t.Fatal("new round reset period pity", r)
		}
	}
}

func TestLotteryRoundFailedBatchRollsBackRoundMoneyAndPrizes(t *testing.T) {
	s := activityTestStore(t, 200000)
	configureRoundLottery(t, s)
	before, _ := s.ActivityState(t.Context(), 101, activities.LuckyStarID, activityTime(24))
	calls := 0
	_, err := s.applyActivityAction(t.Context(), 101, tenRequest("round-rollback"), activityTime(24), func() (uint32, error) {
		calls++
		if calls == 6 {
			return 0, errors.New("injected")
		}
		return 0, nil
	})
	if err == nil {
		t.Fatal("expected failure")
	}
	after, e := s.ActivityState(context.Background(), 101, activities.LuckyStarID, activityTime(24))
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal(before, after, e)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER round_fail BEFORE INSERT ON activity_receipts BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.applyActivityAction(t.Context(), 101, tenRequest("round-commit-failure"), activityTime(24), func() (uint32, error) { return 0, nil }); err == nil {
		t.Fatal("expected receipt failure")
	}
	after, e = s.ActivityState(t.Context(), 101, activities.LuckyStarID, activityTime(24))
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("receipt failure leaked round state", after, e)
	}
}

func TestLotteryRoundExclusionIsNotBasedOnInventory(t *testing.T) {
	s := activityTestStore(t, 200000)
	configureRoundLottery(t, s)
	draw := func(id string) activities.Result {
		r, err := s.applyActivityAction(t.Context(), 101, activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: id, Quantity: 1}, activityTime(24), func() (uint32, error) { return 0, nil })
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := draw("first-a"); r.PrizeID != "a" {
		t.Fatal(r)
	}
	// A full stack of an excluded unique prize cannot block a single draw.
	if err := s.SetInventoryItem(t.Context(), 101, game.NewPermanentItemInfo(20055, ^uint32(0))); err != nil {
		t.Fatal(err)
	}
	if r := draw("next-b"); r.PrizeID != "b" || r.DrawRound != 1 {
		t.Fatal(r)
	}
	// Consuming/selling the item does not restore it in this round either.
	if err := s.SetInventoryItem(t.Context(), 101, game.NewPermanentItemInfo(20055, 0)); err != nil {
		t.Fatal(err)
	}
	if r := draw("next-s"); r.PrizeID != "s" || r.State.LotteryRound != 2 {
		t.Fatal(r)
	}
	if r := draw("round2-a"); r.PrizeID != "a" || r.DrawRound != 2 {
		t.Fatal(r)
	}
}

func TestLotteryRoundCreditsLegacySingleAndTenReceipts(t *testing.T) {
	s := activityTestStore(t, 200000)
	c := configureRoundLottery(t, s)
	// These pre-upgrade receipts have no round state. Both the single award
	// and every ten-draw entry must count, without changing period pity/fees.
	for i, receipt := range []activities.Result{
		{ActivityID: c.ID, Action: "draw", PrizeID: "a"},
		{ActivityID: c.ID, Action: "draw", PrizeID: "coins", Draws: []activities.DrawAward{{PrizeID: "b"}, {PrizeID: "coins"}}},
	} {
		b, _ := json.Marshal(receipt)
		if _, err := s.db.Exec(`INSERT INTO activity_receipts(activity_id,uin,request_id,fingerprint,request_json,result_json,created_at) VALUES(?,101,?,'legacy','{}',?,'2026-10-24')`, c.ID, fmt.Sprint("legacy-", i), string(b)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,11,0)`, c.ID); err != nil {
		t.Fatal(err)
	}
	state, err := s.ActivityState(t.Context(), 101, c.ID, activityTime(24))
	if err != nil || state.LotteryRound != 1 || state.DrawCount != 11 || state.FirstRareObtained || !reflect.DeepEqual(state.RoundPrizes, []string{"a", "b", "coins"}) {
		t.Fatal(state, err)
	}
	r, err := s.applyActivityAction(t.Context(), 101, activities.Request{ActivityID: c.ID, Action: "draw", RequestID: "first-after-upgrade", Quantity: 1}, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || r.PrizeID != "s" || r.DrawRound != 1 || r.State.LotteryRound != 2 || r.State.DrawCount != 12 || r.State.Balance != 195000 {
		t.Fatal(r, err)
	}
}

func TestLotteryRoundEnablingUniquenessCannotLeaveAnEmptyPool(t *testing.T) {
	s := activityTestStore(t, 200000)
	c := configureRoundLottery(t, s)
	for i := range c.Lottery.Prizes {
		c.Lottery.Prizes[i].UniquePerRound = false
	}
	var err error
	c, err = s.SaveActivityConfig(t.Context(), c, "repeatable-before")
	if err != nil {
		t.Fatal(err)
	}
	req := activities.Request{ActivityID: c.ID, Action: "draw", RequestID: "before-toggle", Quantity: 1}
	r, err := s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || r.PrizeID != "a" || r.DrawRound != 1 {
		t.Fatal(r, err)
	}
	c.Lottery.Prizes[0].UniquePerRound = true
	if _, err = s.SaveActivityConfig(t.Context(), c, "enable-unique"); err != nil {
		t.Fatal(err)
	}
	state, err := s.ActivityState(t.Context(), 101, c.ID, activityTime(24))
	if err != nil || state.LotteryRound != 2 || state.DrawCount != 1 || state.Balance != 195000 {
		t.Fatal(state, err)
	}
	req.RequestID = "after-toggle"
	r, err = s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || r.PrizeID != "a" || r.DrawRound != 2 || r.State.DrawCount != 2 {
		t.Fatal(r, err)
	}
}
