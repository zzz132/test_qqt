package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"qqtang/internal/game/activities"
	"testing"
)

func TestActivityAdventureSharesBossQuotasAndSurvivesConfigSave(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := context.Background()
	at := activityTime(24)
	for _, pair := range []struct {
		boss, adventure string
		limit           int
		item            uint16
	}{
		{activities.SourceBoss5, activities.SourceAdventureCandy, 6, activities.CandyID},
		{activities.SourceBossHigh, activities.SourceAdventureBox, 8, activities.GiftBoxID},
	} {
		for i := 0; i < pair.limit; i++ {
			source := pair.boss
			if i%2 == 1 {
				source = pair.adventure
			}
			req := pickupReq(source, fmt.Sprintf("%s-%d", source, i))
			req.ExpectedItemID = pair.item
			got, err := s.PickupActivityItem(ctx, 101, req, at)
			if err != nil {
				t.Fatal(err)
			}
			if got.State.DailyCounts["drop:"+pair.boss] != uint32(i+1) || got.State.DailyCounts["drop:"+pair.adventure] != 0 {
				t.Fatal(got.State)
			}
		}
		cfg, err := s.GetActivityConfig(ctx, activities.HalloweenID)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Adventure.Routes[0].Candy.ChanceBPS = 1234
		if _, err = s.SaveActivityConfig(ctx, cfg, "gm-test"); err != nil {
			t.Fatal(err)
		}
		for _, source := range []string{pair.boss, pair.adventure} {
			req := pickupReq(source, source+"-capped")
			req.ExpectedItemID = pair.item
			if _, err = s.PickupActivityItem(ctx, 101, req, at); !errors.Is(err, activities.ErrDailyLimit) {
				t.Fatalf("%s cap: %v", source, err)
			}
		}
	}
	if _, err := s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceCompetitive, "separate"), at); err != nil {
		t.Fatal(err)
	}
	req := pickupReq(activities.SourceAdventureCandy, "next-day")
	if _, err := s.PickupActivityItem(ctx, 101, req, activityTime(25)); err != nil {
		t.Fatal(err)
	}
}

// Upgrade is a read adapter plus an explicit new revision, never an UPDATE of
// archived JSON. Both a normal edit and a historical copy retain custom level 0.
func TestActivityAdventureLegacyReadSaveAndHistory(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := context.Background()
	cfg, err := s.GetActivityConfig(ctx, activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	r := &cfg.Adventure.Routes[0]
	r.Candy = nil
	r.GiftBox = nil
	for i := 9; i >= 0; i-- {
		r.Levels = append(r.Levels, activities.AdventureLevel{Difficulty: uint32(i), Candy: activities.AdventureDropAmount{ChanceBPS: uint32(1700 + i), Quantity: uint32(2 + i)}, GiftBox: activities.AdventureDropAmount{ChanceBPS: uint32(4300 + i), Quantity: uint32(3 + i)}})
	}
	legacy, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{`UPDATE activity_configs SET config_json=? WHERE id=?`, `UPDATE activity_config_history SET config_json=? WHERE activity_id=?`} {
		if _, err = s.db.ExecContext(ctx, query, string(legacy), cfg.ID); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := s.GetActivityConfig(ctx, cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Adventure.Routes[0].Levels) != 0 || loaded.Adventure.Routes[0].Candy.ChanceBPS != 1700 || loaded.Adventure.Routes[0].GiftBox.Quantity != 3 {
		t.Fatal("legacy zero not loaded", loaded.Adventure.Routes[0])
	}
	listed, err := s.ListActivityConfigs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range listed {
		if c.ID == cfg.ID && len(c.Adventure.Routes[0].Levels) != 0 {
			t.Fatal("GM active view retains levels")
		}
	}
	loaded.Adventure.Routes[0].Candy.ChanceBPS = 2500
	saved, err := s.SaveActivityConfig(ctx, loaded, "route-upgrade")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != cfg.Revision+1 {
		t.Fatal("missing new revision")
	}
	var original string
	if err = s.db.QueryRowContext(ctx, `SELECT config_json FROM activity_config_history WHERE activity_id=? AND revision=?`, cfg.ID, cfg.Revision).Scan(&original); err != nil {
		t.Fatal(err)
	}
	if original != string(legacy) {
		t.Fatal("historical JSON rewritten")
	}
	history, err := s.ListActivityConfigHistory(ctx, cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || len(history[1].Config.Adventure.Routes[0].Levels) != 10 || history[1].Config.Adventure.Routes[0].Levels[0].Candy.ChanceBPS != 1709 {
		t.Fatal("legacy history lost")
	}
	copy := history[1].Config
	copy.ID = "route-copy"
	copy.Revision = 0
	copy.Status = "draft"
	copied, err := s.SaveActivityConfig(ctx, copy, "copy-legacy")
	if err != nil {
		t.Fatal(err)
	}
	if len(copied.Adventure.Routes[0].Levels) != 0 || copied.Adventure.Routes[0].Candy.ChanceBPS != 1700 {
		t.Fatal("historical copy did not convert")
	}
	originalAfter := history[1].Config.Adventure.Routes[0]
	if len(originalAfter.Levels) != 10 || originalAfter.Candy != nil {
		t.Fatal("caller history mutated")
	}
}
