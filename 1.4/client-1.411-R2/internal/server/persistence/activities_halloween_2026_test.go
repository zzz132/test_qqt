package persistence

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestHalloweenMigrationHistoryProgressAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.sqlite")
	s, e := OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.Close() }()
	c, _ := s.GetActivityConfig(t.Context(), activities.HalloweenID)
	c.StartsAt = c.StartsAt.AddDate(0, 0, -6)
	c.EarnEndsAt = c.EarnEndsAt.AddDate(0, 0, -6)
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, -6)
	c.CleanupAt = c.ClaimEndsAt
	c.Convert.StartsAt = c.Convert.StartsAt.AddDate(0, 0, -6)
	c.Convert.EndsAt = c.ClaimEndsAt
	c.Login.Quantity = 1
	c.Offers[0].Costs[0].Quantity = 20
	c.Offers[5].Reward.Items[0].ItemID = 28084
	c.Adventure = activities.DefaultAdventureRule()
	c.DropSources[2].DailyLimit = 11
	c.DropSources[2].ChanceBPS = 4321
	c, e = s.SaveActivityConfig(t.Context(), c, "legacy-gm")
	if e != nil {
		t.Fatal(e)
	}
	old, _ := json.Marshal(c)
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 40)}
	if e = s.Save(t.Context(), 101, p); e != nil {
		t.Fatal(e)
	}
	at := time.Date(2026, 10, 30, 12, 0, 0, 0, activities.Beijing)
	req := activities.Request{ActivityID: c.ID, RequestID: "existing-login", Action: "login", Quantity: 1}
	if _, e = s.ApplyActivityAction(t.Context(), 101, req, at); e != nil {
		t.Fatal(e)
	}
	req.Action = "redeem"
	req.OfferID = "background"
	req.RequestID = "existing-exchange"
	if _, e = s.ApplyActivityAction(t.Context(), 101, req, at); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(`DELETE FROM activity_config_migrations WHERE name=?`, halloween2026Migration); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	n, e := s.GetActivityConfig(t.Context(), c.ID)
	if e != nil || n.Revision != c.Revision+1 || n.Login.Quantity != 3 || n.Offers[0].Costs[0].Quantity != 30 || n.DropSources[2].DailyLimit != 11 || n.DropSources[2].ChanceBPS != 4321 {
		t.Fatal(n, e)
	}
	history, e := s.ListActivityConfigHistory(t.Context(), c.ID)
	if e != nil {
		t.Fatal(e)
	}
	previous, _ := json.Marshal(history[1].Config)
	if string(previous) != string(old) {
		t.Fatal("rewrote history")
	}
	state, e := s.ActivityState(t.Context(), 101, c.ID, at)
	if e != nil || state.DailyCounts["login"] != 1 || len(state.ClaimedOffers) != 1 || state.Inventory[32001] != 1 || state.Inventory[activities.CandyID] != 21 {
		t.Fatal(state, e)
	}
	req.RequestID = "cannot-repeat"
	if _, e = s.ApplyActivityAction(t.Context(), 101, req, at); !errors.Is(e, activities.ErrAlreadyClaimed) {
		t.Fatal(e)
	}
	var expiry int64
	if e = s.db.QueryRow(`SELECT cleanup_unix FROM activity_cleanup_schedule WHERE activity_id=? AND item_id=?`, c.ID, activities.CandyID).Scan(&expiry); e != nil || expiry != n.CleanupAt.Unix() {
		t.Fatal(expiry, e)
	}
	n.DropSources[2].DailyLimit = 12
	n.Offers[0].Costs[0].Quantity = 39
	n.Login.Quantity = 4
	n, e = s.SaveActivityConfig(t.Context(), n, "later-gm")
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	current, _ := s.GetActivityConfig(t.Context(), c.ID)
	if current.Revision != n.Revision || current.Login.Quantity != 4 || current.Offers[0].Costs[0].Quantity != 39 || current.DropSources[2].DailyLimit != 12 {
		t.Fatal("migration repeated", current)
	}
}
func TestHalloweenMigrationReschedulesPreviouslyPublishedDraft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "draft.sqlite")
	s, e := OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { s.Close() }()
	c, _ := s.GetActivityConfig(t.Context(), activities.HalloweenID)
	c.CleanupAt = time.Date(2026, 11, 17, 0, 0, 0, 0, activities.Beijing)
	c.ClaimEndsAt = c.CleanupAt
	c.EarnEndsAt = c.ClaimEndsAt.Add(-3 * 24 * time.Hour)
	c.Convert.StartsAt = c.ClaimEndsAt.Add(-24 * time.Hour)
	c.Convert.EndsAt = c.ClaimEndsAt
	c, e = s.SaveActivityConfig(t.Context(), c, "legacy")
	if e != nil {
		t.Fatal(e)
	}
	c.Status = "draft"
	c, e = s.SaveActivityConfig(t.Context(), c, "pause")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec(`DELETE FROM activity_config_migrations WHERE name=?`, halloween2026Migration); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s, e = OpenPlayerStore(path)
	if e != nil {
		t.Fatal(e)
	}
	updated, _ := s.GetActivityConfig(t.Context(), c.ID)
	if updated.Status != "draft" {
		t.Fatal("published a paused event")
	}
	var expiry int64
	if e = s.db.QueryRow(`SELECT cleanup_unix FROM activity_cleanup_schedule WHERE activity_id=? AND item_id=?`, c.ID, activities.CandyID).Scan(&expiry); e != nil || expiry != updated.CleanupAt.Unix() {
		t.Fatal("old cleanup still scheduled", expiry, e)
	}
}
func TestHalloweenNewClaimPurchaseAndDeadline(t *testing.T) {
	s := activityTestStore(t, 30000)
	c, _ := s.GetActivityConfig(t.Context(), activities.HalloweenID)
	req := activityReq("login", "signin")
	if _, e := s.ApplyActivityAction(t.Context(), 101, req, c.StartsAt.Add(-time.Nanosecond)); !errors.Is(e, activities.ErrClosed) {
		t.Fatal(e)
	}
	got, e := s.ApplyActivityAction(t.Context(), 101, req, c.StartsAt)
	if e != nil || got.State.Inventory[activities.CandyID] != 3 || got.State.DailyCounts["drop:competitive"] != 0 {
		t.Fatal(got, e)
	}
	for i, at := range []time.Time{c.StartsAt.Add(24 * time.Hour), c.EarnEndsAt.Add(-time.Nanosecond)} {
		req.RequestID = string(rune('a' + i))
		if _, e = s.ApplyActivityAction(t.Context(), 101, req, at); e != nil {
			t.Fatal(e)
		}
	}
	req.RequestID = "closed"
	if _, e = s.ApplyActivityAction(t.Context(), 101, req, c.EarnEndsAt); !errors.Is(e, activities.ErrClosed) {
		t.Fatal(e)
	}
	buy := activityReq("buy", "last-buy")
	buy.Quantity = 2
	got, e = s.ApplyActivityAction(t.Context(), 101, buy, c.ClaimEndsAt.Add(-time.Nanosecond))
	if e != nil || got.State.Balance != 20000 || got.State.DailyCounts["buy"] != 2 {
		t.Fatal(got, e)
	}
	buy.RequestID = "after-deadline"
	if _, e = s.ApplyActivityAction(t.Context(), 101, buy, c.ClaimEndsAt); !errors.Is(e, activities.ErrClosed) {
		t.Fatal(e)
	}
}
