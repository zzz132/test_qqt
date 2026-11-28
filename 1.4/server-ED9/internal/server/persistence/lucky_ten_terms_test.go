package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestLuckyTenTermsScopeAndStoredPool(t *testing.T) {
	for _, tc := range []struct {
		id                string
		days, count, want uint32
	}{
		{activities.LuckyStarID, 30, 1, 30},
		{activities.LuckyStarID, 30, 10, 180},
		{activities.LuckyStarID, 60, 10, 60},
		{activities.LuckyStarID, 0, 10, 0},
		{"another-period", 30, 10, 30},
	} {
		t.Run(fmt.Sprintf("%s-%d-%d", tc.id, tc.days, tc.count), func(t *testing.T) {
			s := activityTestStore(t, 1000000)
			cfg := twoDrawLucky(t, s, tc.days)
			if tc.id != cfg.ID {
				cfg.ID = tc.id
				cfg.Revision = 0
				var err error
				cfg, err = s.SaveActivityConfig(t.Context(), cfg, "test")
				if err != nil {
					t.Fatal(err)
				}
			}
			req := activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: tc.count, RequestID: "scope"}
			result, err := s.applyActivityAction(t.Context(), 101, req, activityTime(24), func() (uint32, error) { return 0, nil })
			if err != nil || result.DurationDays != tc.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			item, _ := timedInventoryTerm(t, s, 101, 32014)
			if tc.want != 0 && item.AvailPeriod != tc.want*tc.count*game.ItemPeriodSecondsPerDay {
				t.Fatalf("term=%d want=%d", item.AvailPeriod, tc.want*tc.count*game.ItemPeriodSecondsPerDay)
			}
			stored, err := s.GetActivityConfig(t.Context(), cfg.ID)
			if err != nil || stored.Lottery.Prizes[0].DurationDays != tc.days {
				t.Fatalf("shared pool mutated: %+v %v", stored, err)
			}
		})
	}
}

func TestLuckyTenPetStaysPermanent(t *testing.T) {
	s := activityTestStore(t, 1000000)
	cfg := twoDrawLucky(t, s, 0)
	cfg.Lottery.Prizes[0].Reward.Items[0].ItemID = 28086
	if _, err := s.SaveActivityConfig(t.Context(), cfg, "test"); err != nil {
		t.Fatal(err)
	}
	r, err := s.applyActivityAction(t.Context(), 101, tenRequest("ten-pet-term"), activityTime(24), func() (uint32, error) { return 0, nil })
	if err != nil || len(r.Draws) != 10 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, d := range r.Draws {
		if d.DurationDays != 0 {
			t.Fatal(d)
		}
	}
	item, found, err := s.InventoryItem(t.Context(), 101, 28086)
	if err != nil || !found || item.NumOfItem != 10 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
		t.Fatalf("%+v %v", item, err)
	}
}

func TestLuckyTenLegacyThirtyDayReceiptIsImmutable(t *testing.T) {
	s := activityTestStore(t, 1000000)
	cfg := twoDrawLucky(t, s, 30)
	at := activityTime(24)
	req := tenRequest("legacy-thirty")
	r, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { return 0, nil })
	if err != nil {
		t.Fatal(err)
	}
	// Seed the exact persisted shape of a ten-draw receipt awarded before the
	// rule change, with its matching old 300-day inventory grant.
	r.DurationDays = 30
	for i := range r.Draws {
		r.Draws[i].DurationDays = 30
	}
	blob, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE activity_receipts SET result_json=? WHERE activity_id=? AND uin=101 AND request_id=?`, string(blob), cfg.ID, req.RequestID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE player_inventory SET available_period=? WHERE uin=101 AND item_id=32014`, 300*game.ItemPeriodSecondsPerDay); err != nil {
		t.Fatal(err)
	}
	called := false
	replay, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { called = true; return 0, nil })
	if err != nil || called || replay.DurationDays != 30 || replay.Draws[0].DurationDays != 30 {
		t.Fatalf("replay=%+v called=%v err=%v", replay, called, err)
	}
	item, _ := timedInventoryTerm(t, s, 101, 32014)
	state, err := s.ActivityState(t.Context(), 101, cfg.ID, at)
	if err != nil || state.Balance != 950000 || item.AvailPeriod != 300*game.ItemPeriodSecondsPerDay {
		t.Fatalf("state=%+v item=%+v err=%v", state, item, err)
	}
}

func TestLuckyTenEffectiveTermPreflightRejectsOverflowBeforeRNG(t *testing.T) {
	s := activityTestStore(t, 1000000, game.NewPermanentItemInfo(32014, 1))
	cfg := twoDrawLucky(t, s, 30)
	at := activityTime(24)
	period := uint32(math.MaxUint32 - 700*game.ItemPeriodSecondsPerDay)
	_, err := s.db.Exec(`UPDATE player_inventory SET buy_time=?,available_period=? WHERE uin=101 AND item_id=32014`, at.Unix(), period)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	_, err = s.applyActivityAction(context.Background(), 101, tenRequest("term-overflow"), at, func() (uint32, error) { called = true; return 0, nil })
	if !errors.Is(err, ErrRewardLimitReached) || called {
		t.Fatalf("err=%v rng=%v", err, called)
	}
	state, e := s.ActivityState(t.Context(), 101, cfg.ID, at)
	item, _ := timedInventoryTerm(t, s, 101, 32014)
	var receipts int
	if er := s.db.QueryRow(`SELECT COUNT(*) FROM activity_receipts WHERE activity_id=? AND uin=101 AND request_id='term-overflow'`, cfg.ID).Scan(&receipts); er != nil {
		t.Fatal(er)
	}
	if e != nil || state.Balance != 1000000 || item.AvailPeriod != period || receipts != 0 {
		t.Fatalf("state=%+v item=%+v receipts=%d err=%v", state, item, receipts, e)
	}
}
