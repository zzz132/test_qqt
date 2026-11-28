package persistence

import (
	"fmt"
	"reflect"
	"testing"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestSuperBombRetirementPreservesAccountsAndFutureGMPrizes(t *testing.T) {
	if !LuckyMonthlyMigrationEnabled {
		t.Skip("Lucky Star is excluded by this release profile")
	}
	s := activityTestStore(t, 100000, game.NewPermanentItemInfo(32014, 1), game.NewPermanentItemInfo(32102, 1))
	ctx := t.Context()
	cfg, err := s.GetActivityConfig(ctx, activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate an existing 31-prize database with GM dates/title/price intact.
	cfg.Title, cfg.Lottery.Price = "GM title", 4321
	cfg.Lottery.Prizes[0].Weight -= 500
	for _, id := range []uint16{32014, 32102} {
		cfg.Lottery.Prizes = append(cfg.Lottery.Prizes, activities.Prize{ID: fmt.Sprintf("old-%d", id), Grade: "A", Title: "old imported prize", Weight: 250, DurationDays: 30, Reward: activities.Reward{Items: []activities.ItemAmount{{ItemID: id, Quantity: 1}}}})
	}
	cfg, err = s.SaveActivityConfig(ctx, cfg, "test:old-pool")
	if err != nil {
		t.Fatal(err)
	}
	at := cfg.StartsAt.AddDate(0, 0, 1)
	req := activities.Request{ActivityID: cfg.ID, RequestID: "before-pause", Action: "draw", Quantity: 1}
	if _, err := s.applyActivityAction(ctx, 101, req, at, func() (uint32, error) { return 0, nil }); err != nil {
		t.Fatal(err)
	}
	before, err := s.ActivityState(ctx, 101, cfg.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM activity_config_migrations WHERE name=?`, superbombRetirementMigration); err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = normalizeActivitiesTx(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	run()
	after, err := s.GetActivityConfig(ctx, cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := cfg
	want.Revision++
	want.Lottery = &activities.LotteryRule{}
	*want.Lottery = *cfg.Lottery
	want.Lottery.Prizes = activities.LuckyStarNovemberPrizes()
	if !reflect.DeepEqual(after, want) {
		t.Fatalf("unrelated configuration changed: got %+v want %+v", after, want)
	}
	state, err := s.ActivityState(ctx, 101, cfg.ID, at)
	before.Revision = after.Revision
	if err != nil || !reflect.DeepEqual(before, state) {
		t.Fatalf("account state changed: before %+v after %+v err %v", before, state, err)
	}
	if receipt, err := s.ApplyActivityAction(ctx, 101, req, at); err != nil || !receipt.Replayed {
		t.Fatalf("old receipt changed: %+v %v", receipt, err)
	}
	run()
	stable, _ := s.GetActivityConfig(ctx, cfg.ID)
	if !reflect.DeepEqual(after, stable) {
		t.Fatal("retirement ran twice")
	}
	// A later GM activity may deliberately reintroduce a paused appearance.
	after.Lottery.Prizes[0].Weight -= 250
	after.Lottery.Prizes = append(after.Lottery.Prizes, cfg.Lottery.Prizes[len(cfg.Lottery.Prizes)-1])
	after, err = s.SaveActivityConfig(ctx, after, "test:future-GM-prize")
	if err != nil {
		t.Fatal(err)
	}
	run()
	stable, _ = s.GetActivityConfig(ctx, cfg.ID)
	if !reflect.DeepEqual(after, stable) {
		t.Fatal("future GM prize was removed again")
	}
}
