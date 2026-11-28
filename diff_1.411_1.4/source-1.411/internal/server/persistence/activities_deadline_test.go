package persistence

import (
	"encoding/json"
	"errors"
	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestActivityDeadlineMovesActualCleanupAndConversion(t *testing.T) {
	s := activityTestStore(t, 0, game.NewPermanentItemInfo(activities.CandyID, 3), game.NewPermanentItemInfo(activities.GiftBoxID, 4))
	ctx := t.Context()
	c, err := s.GetActivityConfig(ctx, activities.HalloweenID)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(c)
	oldEnd := c.ClaimEndsAt
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, 2) // Deliberately leave dependent times stale.
	c, err = s.SaveActivityConfig(ctx, c, "GM")
	if err != nil {
		t.Fatal(err)
	}
	if !c.CleanupAt.Equal(c.ClaimEndsAt) || !c.Convert.StartsAt.Equal(c.ClaimEndsAt.AddDate(0, 0, -1)) {
		t.Fatal(c)
	}
	history, err := s.ListActivityConfigHistory(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := json.Marshal(history[1].Config)
	if string(before) != string(old) {
		t.Fatal("history rewritten")
	}
	cleaned, err := s.CleanupExpiredActivities(ctx, oldEnd)
	if err != nil || cleaned.ItemsRemoved != 0 {
		t.Fatal("old deadline cleaned inventory", cleaned, err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("convert", "old-window"), oldEnd.Add(-time.Hour)); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("convert", "early-window"), c.Convert.StartsAt.Add(-time.Second)); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	got, err := s.ApplyActivityAction(ctx, 101, activityReq("convert", "new-window"), c.Convert.StartsAt)
	if err != nil || got.State.Balance != 2000 || got.State.Inventory[activities.CandyID] != 2 {
		t.Fatal(got, err)
	}
	cleaned, err = s.CleanupExpiredActivities(ctx, c.CleanupAt.Add(-time.Second))
	if err != nil || cleaned.ItemsRemoved != 0 {
		t.Fatal(cleaned, err)
	}
	if _, err = s.ApplyActivityAction(ctx, 101, activityReq("convert", "after-window"), c.ClaimEndsAt); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	// Action rejection may itself perform expiry cleanup, so assert final inventory.
	if _, err = s.CleanupExpiredActivities(ctx, c.CleanupAt); err != nil {
		t.Fatal(err)
	}
	state, err := s.ActivityState(ctx, 101, c.ID, c.CleanupAt)
	if err != nil || state.Inventory[activities.CandyID] != 0 || state.Inventory[activities.GiftBoxID] != 0 || state.Balance != 2000 {
		t.Fatal(state, err)
	}
}

func TestActivityDeadlineDraftSchedulesConflictAndRollback(t *testing.T) {
	s := activityTestStore(t, 0)
	ctx := t.Context()
	c, _ := s.GetActivityConfig(ctx, activities.HalloweenID)
	original := c
	c.Status = "draft"
	c.CleanupItemIDs = []uint16{activities.CandyID} // Removed giftbox still has a published expiry.
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, 2)
	c, err := s.SaveActivityConfig(ctx, c, "GM")
	if err != nil {
		t.Fatal(err)
	}
	assertSchedules := func(want time.Time) {
		t.Helper()
		var count int
		err := s.db.QueryRow(`SELECT count(*) FROM activity_cleanup_schedule WHERE activity_id=? AND cleanup_unix=?`, c.ID, want.Unix()).Scan(&count)
		if err != nil || count != 2 {
			t.Fatal("published rows not synchronized", count, err)
		}
	}
	assertSchedules(c.ClaimEndsAt)
	original.ClaimEndsAt = original.ClaimEndsAt.AddDate(0, 0, 9)
	if _, err = s.SaveActivityConfig(ctx, original, "stale"); !errors.Is(err, activities.ErrRevisionConflict) {
		t.Fatal(err)
	}
	assertSchedules(c.ClaimEndsAt)
	bad := c
	bad.ClaimEndsAt = bad.ClaimEndsAt.AddDate(0, 0, 3)
	bad.Title = ""
	if _, err = s.SaveActivityConfig(ctx, bad, "invalid"); err == nil {
		t.Fatal("invalid accepted")
	}
	assertSchedules(c.ClaimEndsAt)
	bad = c
	bad.ClaimEndsAt = time.Time{}
	if _, err = s.SaveActivityConfig(ctx, bad, "zero"); err == nil {
		t.Fatal("zero deadline accepted")
	}
	assertSchedules(c.ClaimEndsAt)
	c.Status = "published"
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, -3) // Earlier deadline still after earn cutoff.
	c, err = s.SaveActivityConfig(ctx, c, "shorten")
	if err != nil {
		t.Fatal(err)
	}
	assertSchedules(c.ClaimEndsAt)
	c.ID = "never-published"
	c.Revision = 0
	c.Status = "draft"
	c, err = s.SaveActivityConfig(ctx, c, "create")
	if err != nil {
		t.Fatal(err)
	}
	c.ClaimEndsAt = c.ClaimEndsAt.AddDate(0, 0, 2)
	c, err = s.SaveActivityConfig(ctx, c, "draft-date")
	if err != nil {
		t.Fatal(err)
	}
	var count int
	err = s.db.QueryRow(`SELECT count(*) FROM activity_cleanup_schedule WHERE activity_id=?`, c.ID).Scan(&count)
	if err != nil || count != 0 {
		t.Fatal("draft scheduled destructive cleanup", count, err)
	}
}
