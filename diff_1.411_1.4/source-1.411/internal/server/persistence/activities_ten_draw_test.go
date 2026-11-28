package persistence

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"reflect"
	"testing"
)

func tenRequest(id string) activities.Request {
	return activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", RequestID: id, Quantity: 10}
}
func TestActivityTenDrawPityAndImmutableReplay(t *testing.T) {
	ctx := context.Background()
	s := activityTestStore(t, 100000)
	at := activityTime(24)
	_, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,195,0)`, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	ordinary := func() (uint32, error) { calls++; return 2500, nil }
	req := tenRequest("ten-pity")
	got, err := s.applyActivityAction(ctx, 101, req, at, ordinary)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 10 || len(got.Draws) != 10 || got.MoneyCost != 50000 || got.State.Balance != 50000 || got.State.DrawCount != 205 || !got.State.FirstRareObtained || got.State.Inventory[28084] != 1 || got.State.Inventory[20036] != 54 {
		t.Fatalf("%+v calls=%d", got, calls)
	}
	for i, d := range got.Draws {
		if d.Guaranteed != (i == 4) {
			t.Fatal(i, d)
		}
	}
	// GM edits after the committed draw cannot change the replay's ten outcomes/cost.
	cfg, _ := s.GetActivityConfig(ctx, activities.LuckyStarID)
	cfg.Lottery.Price = 6000
	cfg.Lottery.Prizes[1].Title = "changed"
	if _, err = s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
		t.Fatal(err)
	}
	again, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { t.Fatal("replay consumed RNG"); return 0, nil })
	if err != nil || !again.Replayed || !reflect.DeepEqual(got.Draws, again.Draws) || again.MoneyCost != 50000 || again.State.DrawCount != 205 || again.State.Balance != 50000 {
		t.Fatal(again, err)
	}
	req.Quantity = 1
	if _, err = s.ApplyActivityAction(ctx, 101, req, at); !errors.Is(err, activities.ErrRequestConflict) {
		t.Fatal(err)
	}
	req.RequestID = "next-single"
	one, err := s.applyActivityAction(ctx, 101, req, at, ordinary)
	if err != nil || one.State.DrawCount != 206 || one.State.Balance != 44000 || one.Guaranteed {
		t.Fatal(one, err)
	}
}

func TestActivityTenDrawEarlyRareAndRepeat(t *testing.T) {
	s := activityTestStore(t, 100000)
	ctx := context.Background()
	at := activityTime(24)
	_, err := s.db.Exec(`INSERT INTO activity_progress(activity_id,uin,draw_count,first_rare_obtained) VALUES(?,101,195,0)`, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	rareRoll := activityPrizeRoll(t, s, activities.LuckyStarID, "night-cat")
	n := 0
	got, err := s.applyActivityAction(ctx, 101, tenRequest("early"), at, func() (uint32, error) {
		n++
		if n == 1 || n == 7 {
			return rareRoll, nil
		}
		return 2500, nil
	})
	if err != nil || got.State.Inventory[28084] != 2 || got.State.DrawCount != 205 {
		t.Fatal(got, err)
	}
	for _, d := range got.Draws {
		if d.Guaranteed {
			t.Fatal("early rare must finish pity", d)
		}
	}
}

func TestActivityTenDrawAtomicFailureAndValidation(t *testing.T) {
	ctx := context.Background()
	at := activityTime(24)
	for _, kind := range []string{"funds", "rng", "capacity", "closed", "revision", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			balance := uint32(50000)
			if kind == "funds" {
				balance = 49999
			}
			s := activityTestStore(t, balance)
			req := tenRequest("atomic")
			switch kind {
			case "capacity":
				if err := s.SetInventoryItem(ctx, 101, game.NewPermanentItemInfo(20036, math.MaxUint32-59)); err != nil {
					t.Fatal(err)
				}
			case "closed":
				cfg, _ := s.GetActivityConfig(ctx, req.ActivityID)
				cfg.ClaimEnabled = false
				if _, err := s.SaveActivityConfig(ctx, cfg, "test"); err != nil {
					t.Fatal(err)
				}
			case "revision":
				req.ConfigRevision = 99999
			case "invalid":
				req.Quantity = 9
			}
			before, _ := s.ActivityState(ctx, 101, req.ActivityID, at)
			calls := 0
			_, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) {
				calls++
				if kind == "rng" && calls == 6 {
					return 0, errors.New("rng unavailable")
				}
				return 2500, nil
			})
			if err == nil {
				t.Fatal("expected failure")
			}
			if kind != "rng" && calls != 0 {
				t.Fatal("failure after RNG", calls)
			}
			after, e := s.ActivityState(ctx, 101, req.ActivityID, at)
			if e != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("partial commit", before, after, e)
			}
			var count int
			if e = s.db.QueryRow(`SELECT count(*) FROM activity_receipts WHERE request_id='atomic'`).Scan(&count); e != nil || count != 0 {
				t.Fatal(count, e)
			}
		})
	}
}

func TestActivityTenDrawCoinRewardsNeedFullUpfrontBalance(t *testing.T) {
	s := activityTestStore(t, 50000)
	ctx := context.Background()
	at := activityTime(24)
	got, err := s.applyActivityAction(ctx, 101, tenRequest("coins"), at, func() (uint32, error) { return 0, nil })
	if err != nil || got.State.Balance != 33330 || got.State.DrawCount != 10 || got.Reward.Money != 33330 || len(got.Draws) != 10 {
		t.Fatal(got, err)
	}
}

func TestActivityTenDrawReceiptFailureRollsBackAllTen(t *testing.T) {
	s := activityTestStore(t, 100000)
	ctx := context.Background()
	at := activityTime(24)
	if _, err := s.db.Exec(`CREATE TRIGGER fail_ten BEFORE INSERT ON activity_receipts BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	calls := 0
	if _, err := s.applyActivityAction(ctx, 101, tenRequest("commit-failure"), at, func() (uint32, error) { calls++; return 9999, nil }); err == nil {
		t.Fatal("expected injected failure")
	}
	state, err := s.ActivityState(ctx, 101, activities.LuckyStarID, at)
	if err != nil || calls != 10 || state.Balance != 100000 || state.DrawCount != 0 || state.FirstRareObtained || state.Inventory[28084] != 0 {
		t.Fatal(state, calls, err)
	}
}

func TestActivityTenDrawConcurrentRetryAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ten.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	p := game.DefaultPlayerProfile()
	p.GameInfo.Money = 100000
	p.Inventory = nil
	ctx := context.Background()
	at := activityTime(24)
	if _, err = s.LoadOrCreate(ctx, 101, p); err != nil {
		t.Fatal(err)
	}
	req := tenRequest("concurrent")
	type answer struct {
		result activities.Result
		err    error
	}
	ch := make(chan answer, 2)
	start := make(chan struct{})
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			r, e := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 2500, nil })
			ch <- answer{r, e}
		}()
	}
	close(start)
	a, b := <-ch, <-ch
	if a.err != nil || b.err != nil || a.result.Replayed == b.result.Replayed || !reflect.DeepEqual(a.result.Draws, b.result.Draws) {
		t.Fatal(a, b)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ApplyActivityAction(ctx, 101, req, at)
	if err != nil || !got.Replayed || got.State.Balance != 50000 || got.State.DrawCount != 10 || got.State.Inventory[20036] != 60 || !reflect.DeepEqual(got.Draws, a.result.Draws) {
		t.Fatal(got, err)
	}
}
