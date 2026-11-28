package persistence

import (
	"errors"
	"fmt"
	"qqtang/internal/game/activities"
	"testing"
)

func TestActivityBossMigrationKeepsQuotaHistoryAndDedup(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := t.Context()
	at := activityTime(24)
	legacy, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	legacy.BossDrops = nil
	if _, err := s.SaveActivityConfig(ctx, legacy, "legacy-fixture"); err != nil {
		t.Fatal(err)
	}
	// Already earned using the legacy grouped rules before the GM conversion.
	for i := 0; i < 3; i++ {
		if _, err := s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceBoss5, fmt.Sprintf("legacy%d", i)), at); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	oldRev := c.Revision
	c.BossDrops = &activities.BossDropConfig{Bosses: []activities.BossDropRule{}}
	for _, id := range []string{"sailor", "hook"} {
		c.BossDrops.Bosses = append(c.BossDrops.Bosses, activities.BossDropRule{BossID: id, Enabled: true, MinRealPlayers: 1, Drops: []activities.BossDropItem{
			{ID: "candy", Enabled: true, QuotaSource: activities.SourceBoss5, ItemID: activities.CandyID, ChanceBPS: 10000, Quantity: 2},
			{ID: "box", Enabled: true, QuotaSource: activities.SourceBoss5, ItemID: activities.GiftBoxID, ChanceBPS: 10000, Quantity: 2},
		}})
	}
	c, err := s.SaveActivityConfig(ctx, c, "boss-gm")
	if err != nil {
		t.Fatal(err)
	}
	requests := []activities.Request{
		pickupReq(activities.BossDropSource("sailor", "candy"), "new-candy"),
		pickupReq(activities.BossDropSource("hook", "box"), "new-box"),
		pickupReq(activities.SourceAdventureCandy, "adventure"),
	}
	requests[1].ExpectedItemID = activities.GiftBoxID
	for i, req := range requests {
		r, err := s.PickupActivityItem(ctx, 101, req, at)
		if err != nil || r.State.DailyCounts["drop:boss5"] != uint32(4+i) {
			t.Fatal(r, err)
		}
	}
	replay, err := s.PickupActivityItem(ctx, 101, requests[0], at)
	if err != nil || !replay.Replayed || replay.State.DailyCounts["drop:boss5"] != 6 {
		t.Fatal(replay, err)
	}
	for _, source := range []string{activities.BossDropSource("sailor", "candy"), activities.BossDropSource("hook", "candy"), activities.SourceAdventureCandy} {
		if _, err = s.PickupActivityItem(ctx, 101, pickupReq(source, source+"-full"), at); !errors.Is(err, activities.ErrDailyLimit) {
			t.Fatal(source, err)
		}
	}
	if _, err = s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceCompetitive, "ordinary"), at); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PickupActivityItem(ctx, 101, pickupReq(activities.BossDropSource("hook", "candy"), "tomorrow"), activityTime(25)); err != nil {
		t.Fatal(err)
	}
	history, err := s.ListActivityConfigHistory(ctx, c.ID)
	if err != nil || len(history) < 2 {
		t.Fatal(err, history)
	}
	found := false
	for _, v := range history {
		if v.Config.Revision == oldRev {
			found = true
			if v.Config.BossDrops != nil {
				t.Fatal("old snapshot modified")
			}
		}
	}
	if !found {
		t.Fatal("old history missing")
	}
	// New materials are protected from another expired event's cleanup.
	c.BossDrops.Bosses[0].Drops[0].ItemID = 33001
	if !activityUsesItem(c, 33001) {
		t.Fatal("new drop missing from cleanup protection")
	}
}

func TestActivityBossPoolStartupUpgradePreservesState(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := t.Context()
	at := activityTime(24)
	c, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	c.BossDrops = nil
	c.DropSources[1].BossIDs = []string{"sailor"}
	c.DropSources[2].BossIDs = []string{"ghost_griffin"}
	c.DropSources[1].MinRealPlayers = 1
	c.DropSources[2].MinRealPlayers = 1
	old, err := s.SaveActivityConfig(ctx, c, "old-server")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err = s.PickupActivityItem(ctx, 101, pickupReq(activities.SourceBossHigh, fmt.Sprint("before", i)), at); err != nil {
			t.Fatal(err)
		}
	}
	var snapshot string
	if err = s.db.QueryRowContext(ctx, `SELECT config_json FROM activity_config_history WHERE activity_id=? AND revision=?`, c.ID, old.Revision).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	normalize := func() {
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
	normalize()
	c, err = s.GetActivityConfig(ctx, c.ID)
	if err != nil || c.Revision != old.Revision+1 || len(c.BossDrops.Bosses) != 10 {
		t.Fatal(c, err)
	}
	normalize()
	again, _ := s.GetActivityConfig(ctx, c.ID)
	if again.Revision != c.Revision {
		t.Fatal("migration repeated")
	}
	var after string
	s.db.QueryRowContext(ctx, `SELECT config_json FROM activity_config_history WHERE activity_id=? AND revision=?`, c.ID, old.Revision).Scan(&after)
	if after != snapshot {
		t.Fatal("old history changed")
	}
	// Every high Boss shares the old counter, including the newly enabled ones.
	for i, id := range []string{"first_mate", "hook", "rooney", "great_nian", "christmas_griffin"} {
		req := pickupReq(c.BossSources(id)[0], "after-"+id)
		req.ExpectedItemID = activities.GiftBoxID
		got, err := s.PickupActivityItem(ctx, 101, req, at)
		if err != nil || got.State.DailyCounts["drop:boss_high"] != uint32(4+i) {
			t.Fatal(got, err)
		}
	}
	for _, source := range []string{c.BossSources("ghost_griffin")[0], activities.SourceAdventureBox} {
		req := pickupReq(source, source+"-full")
		req.ExpectedItemID = activities.GiftBoxID
		if _, err = s.PickupActivityItem(ctx, 101, req, at); !errors.Is(err, activities.ErrDailyLimit) {
			t.Fatal(source, err)
		}
	}
}
