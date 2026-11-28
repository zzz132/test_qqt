package persistence

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func fixedTimedLucky(t *testing.T, s *PlayerStore) activities.Config {
	t.Helper()
	cfg, err := s.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	// A valid single-outcome GM pool makes the public draw method deterministic
	// without replacing its RNG or persistence implementation.
	cfg.Lottery.Prizes = []activities.Prize{{ID: "night-cat", Grade: "A", Title: "30天外观", Weight: 10000, DurationDays: 30,
		Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: 32014, Quantity: 1}}}}}
	cfg, err = s.SaveActivityConfig(t.Context(), cfg, "synthetic-test")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLuckyTimedPublicSingleAndTenDrawReplayIsAtomic(t *testing.T) {
	for _, quantity := range []uint32{1, 10} {
		t.Run(map[uint32]string{1: "single", 10: "ten"}[quantity], func(t *testing.T) {
			s := activityTestStore(t, 1000000)
			cfg := fixedTimedLucky(t, s)
			at := activityTime(24)
			days := uint32(30)
			if quantity == 10 {
				days = 180
			}
			req := activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: quantity, RequestID: "timed-replay"}
			first, err := s.ApplyActivityAction(t.Context(), 101, req, at)
			if err != nil || first.Replayed || first.DurationDays != days {
				t.Fatalf("draw: %+v %v", first, err)
			}
			if quantity == 10 {
				if len(first.Draws) != 10 {
					t.Fatal(len(first.Draws))
				}
				for _, draw := range first.Draws {
					if draw.DurationDays != days {
						t.Fatalf("per-prize term missing: %+v", draw)
					}
				}
			}
			item, found, err := s.InventoryItem(t.Context(), 101, 32014)
			if err != nil || !found || item.NumOfItem != quantity || item.AvailPeriod != days*quantity*game.ItemPeriodSecondsPerDay {
				t.Fatalf("linear term: %+v %v", item, err)
			}
			// Receipts win over a changed timestamp/window and never reroll,
			// recharge money, advance progress or extend the rental a second time.
			replay, err := s.ApplyActivityAction(t.Context(), 101, req, at.Add(24*time.Hour))
			if err != nil || !replay.Replayed || replay.State.DrawCount != uint64(quantity) || replay.State.Balance != 1000000-quantity*5000 {
				t.Fatalf("replay: %+v %v", replay, err)
			}
			after, _, err := s.InventoryItem(t.Context(), 101, 32014)
			if err != nil || after != item {
				t.Fatalf("replay changed timed inventory: before=%+v after=%+v err=%v", item, after, err)
			}
			req.Quantity = map[uint32]uint32{1: 10, 10: 1}[quantity]
			if _, err = s.ApplyActivityAction(t.Context(), 101, req, at); !errors.Is(err, activities.ErrRequestConflict) {
				t.Fatalf("conflicting replay accepted: %v", err)
			}
			receipts, err := s.ListActivityTransactions(t.Context(), 101, cfg.ID, 20)
			if err != nil || len(receipts) != 1 {
				t.Fatalf("duplicate receipts: %d %v", len(receipts), err)
			}
		})
	}
}

func TestLuckyTimedGrantFailureRollsBackMoneyProgressAndReceipt(t *testing.T) {
	s := activityTestStore(t, 1000000)
	cfg := fixedTimedLucky(t, s)
	at := activityTime(24)
	req := activities.Request{ActivityID: cfg.ID, Action: "draw", Quantity: 10, RequestID: "timed-rollback"}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_timed_reward BEFORE INSERT ON player_inventory
		WHEN NEW.item_id=32014 BEGIN SELECT RAISE(ABORT,'synthetic grant failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(t.Context(), 101, req, at); err == nil {
		t.Fatal("reward failure was ignored")
	}
	state, err := s.ActivityState(t.Context(), 101, cfg.ID, at)
	if err != nil || state.Balance != 1000000 || state.DrawCount != 0 || state.Inventory[32014] != 0 {
		t.Fatalf("failed grant partly committed: %+v %v", state, err)
	}
	receipts, err := s.ListActivityTransactions(t.Context(), 101, cfg.ID, 20)
	if err != nil || len(receipts) != 0 {
		t.Fatalf("failed grant wrote receipt: %d %v", len(receipts), err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER reject_timed_reward`); err != nil {
		t.Fatal(err)
	}
	if result, err := s.ApplyActivityAction(t.Context(), 101, req, at); err != nil || result.Replayed || result.State.DrawCount != 10 || result.State.Balance != 950000 {
		t.Fatalf("retry after rollback: %+v %v", result, err)
	}
}
