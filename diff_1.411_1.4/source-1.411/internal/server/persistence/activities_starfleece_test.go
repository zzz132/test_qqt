package persistence

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestStarfleeceActivityClaimsDeadlinesAndTimedAward(t *testing.T) {
	ctx := t.Context()
	c := activities.StarfleeceActivity()
	s := activityTestStore(t, 20000, game.NewPermanentItemInfo(activities.StarfleeceStarID, 280))
	req := func(action, id string) activities.Request {
		return activities.Request{ActivityID: c.ID, RequestID: id, Action: action, Quantity: 1}
	}
	later := c.EarnEndsAt
	login := req("login", "free")
	if result, err := s.ApplyActivityAction(ctx, 101, login, later.Add(-time.Second)); err != nil || result.State.Inventory[activities.StarfleeceStarID] != 285 {
		t.Fatalf("daily %+v %v", result, err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req("login", "too-late"), later); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	buy := req("buy", "buy-three")
	buy.Quantity = 3
	if result, err := s.ApplyActivityAction(ctx, 101, buy, later); err != nil || result.State.Balance != 5000 || result.State.DailyCounts["buy"] != 3 {
		t.Fatalf("buy %+v %v", result, err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req("buy", "buy-four"), later); !errors.Is(err, activities.ErrDailyLimit) {
		t.Fatal(err)
	}
	for i, id := range []string{"pet-one", "pet-two", "pet-three"} {
		pet := req("redeem", id)
		pet.OfferID = "starfleece-pet"
		result, err := s.ApplyActivityAction(ctx, 101, pet, later)
		if i == 2 {
			if !errors.Is(err, activities.ErrAlreadyClaimed) {
				t.Fatal(err)
			}
			continue
		}
		if err != nil || result.State.OfferClaims[pet.OfferID] != uint32(i+1) || result.State.Inventory[28086] != uint32(i+1) {
			t.Fatalf("pet %+v %v", result, err)
		}
		replay, err := s.ApplyActivityAction(ctx, 101, pet, later)
		if err != nil || !replay.Replayed || replay.State.Inventory[28086] != uint32(i+1) {
			t.Fatalf("duplicate %+v %v", replay, err)
		}
	}
	gear := req("redeem", "per-account-item")
	gear.OfferID = "gold-helmet"
	if _, err := s.ApplyActivityAction(ctx, 101, gear, later); err != nil {
		t.Fatal(err)
	}
	gear.RequestID = "gear-second"
	if _, err := s.ApplyActivityAction(ctx, 101, gear, later); !errors.Is(err, activities.ErrAlreadyClaimed) {
		t.Fatal(err)
	}
	if _, err := s.ApplyActivityAction(ctx, 101, req("buy", "after-close"), c.ClaimEndsAt); !errors.Is(err, activities.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := s.CleanupExpiredActivities(ctx, c.ClaimEndsAt); err != nil {
		t.Fatal(err)
	}
	profile, err := s.Load(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range profile.Inventory {
		if item.ItemID == activities.StarfleeceStarID {
			t.Fatal("expired star remained")
		}
		if item.ItemID == 32990 {
			found = true
			if item.BuyTime != uint32(later.Unix()) || item.AvailPeriod != 30*game.ItemPeriodSecondsPerDay || item.NumOfItem != 1 {
				t.Fatal(item)
			}
		}
	}
	if !found {
		t.Fatal("equipment missing")
	}
}

func TestStarfleeceActivityClaimSchemaPreservesLegacyRedemption(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "legacy-activity.sqlite")
	first, err := OpenPlayerStore(file)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	p := game.DefaultPlayerProfile()
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.CandyID, 90)}
	if _, err = first.LoadOrCreate(ctx, 101, p); err != nil {
		t.Fatal(err)
	}
	old := activityReq("redeem", "old-redeem")
	old.OfferID = "background"
	if _, err = first.ApplyActivityAction(ctx, 101, old, activityTime(24)); err != nil {
		t.Fatal(err)
	}
	if _, err = first.db.ExecContext(ctx, `ALTER TABLE activity_claims DROP COLUMN claim_count`); err != nil {
		t.Fatal(err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenPlayerStore(file)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	replay, err := restored.ApplyActivityAction(ctx, 101, old, activityTime(24))
	if err != nil || !replay.Replayed || replay.State.OfferClaims[old.OfferID] != 1 {
		t.Fatalf("legacy replay %+v %v", replay, err)
	}
	old.RequestID = "different-key"
	if _, err = restored.ApplyActivityAction(ctx, 101, old, activityTime(24)); !errors.Is(err, activities.ErrAlreadyClaimed) {
		t.Fatal(err)
	}
}
