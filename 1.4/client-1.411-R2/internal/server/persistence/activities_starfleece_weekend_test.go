package persistence

import (
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestStarfleeceWeekendMigrationHistoryAndAccountPreservation(t *testing.T) {
	s := activityTestStore(t, 100000, game.NewPermanentItemInfo(activities.StarfleeceStarID, 200))
	ctx := t.Context()
	cfg, err := s.GetActivityConfig(ctx, activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	for bi := range cfg.BossDrops.Bosses {
		for di := range cfg.BossDrops.Bosses[bi].Drops {
			cfg.BossDrops.Bosses[bi].Drops[di].WeekendQuantities = activities.WeekendQuantities{}
		}
	}
	zero := uint32(0)
	cfg.BossDrops.Bosses[0].Drops[0].SaturdayQuantity = &zero
	cfg.Title, cfg.Description = "GM title", "GM preserved description"
	cfg, err = s.SaveActivityConfig(ctx, cfg, "test:legacy-weekday-only")
	if err != nil {
		t.Fatal(err)
	}
	// OpenPlayerStore has already marked a new default as migrated in the 1.4
	// profile. This fixture represents an old database that never ran that
	// startup migration, before testing preservation of its GM/account state.
	if _, err = s.db.ExecContext(ctx, `DELETE FROM activity_config_migrations WHERE name=?`, starfleeceWeekendMigration); err != nil {
		t.Fatal(err)
	}
	at := cfg.StartsAt.Add(48 * time.Hour)
	request := activities.Request{ActivityID: cfg.ID, RequestID: "before-migration", Action: "buy", Quantity: 2}
	if _, err = s.ApplyActivityAction(ctx, 101, request, at); err != nil {
		t.Fatal(err)
	}
	before, err := s.ActivityState(ctx, 101, cfg.ID, at)
	if err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = migrateStarfleeceWeekendQuantitiesTx(ctx, tx); err != nil {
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
	expected := cfg
	if !expected.AddStarfleeceWeekendQuantities() {
		t.Fatal("expected missing weekend fields")
	}
	expected.Revision++
	if !reflect.DeepEqual(after, expected) {
		t.Fatalf("migration changed unrelated configuration: got %+v want %+v", after, expected)
	}
	state, err := s.ActivityState(ctx, 101, cfg.ID, at)
	if err != nil || state.Revision != before.Revision+1 {
		t.Fatalf("configuration revision not advanced: %+v %v", state, err)
	}
	before.Revision = state.Revision // Only configuration metadata should change.
	if !reflect.DeepEqual(before, state) {
		t.Fatalf("account state changed: %+v %+v %v", before, state, err)
	}
	if replay, err := s.ApplyActivityAction(ctx, 101, request, at); err != nil || !replay.Replayed {
		t.Fatalf("receipt lost: %+v %v", replay, err)
	}
	run()
	again, err := s.GetActivityConfig(ctx, cfg.ID)
	if err != nil || !reflect.DeepEqual(after, again) {
		t.Fatal("migration repeated", err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM activity_config_history WHERE activity_id=? AND actor=?`, cfg.ID, starfleeceWeekendMigrationActor).Scan(&count); err != nil || count != 1 {
		t.Fatalf("history=%d err=%v", count, err)
	}
	// A later GM removal is a deliberate override, not an invitation to reseed.
	after.BossDrops.Bosses[1].Drops[1].SundayQuantity = nil
	after, err = s.SaveActivityConfig(ctx, after, "test:GM-remove-weekend")
	if err != nil {
		t.Fatal(err)
	}
	run()
	again, err = s.GetActivityConfig(ctx, cfg.ID)
	if err != nil || !reflect.DeepEqual(after, again) {
		t.Fatal("later GM override replaced", err)
	}
}

func TestStarfleeceWeekendMigrationMarksUnchangedDefaultOnce(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := t.Context()
	run := func() {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = migrateStarfleeceWeekendQuantitiesTx(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.GetActivityConfig(ctx, activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	run()
	after, err := s.GetActivityConfig(ctx, before.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("new default unnecessarily revised", err)
	}
	after.BossDrops.Bosses[0].Drops[0].SundayQuantity = nil
	after, err = s.SaveActivityConfig(ctx, after, "test:GM-inherit-base")
	if err != nil {
		t.Fatal(err)
	}
	run()
	again, err := s.GetActivityConfig(ctx, after.ID)
	if err != nil || !reflect.DeepEqual(after, again) {
		t.Fatal("unchanged default was not marked once", err)
	}
}
