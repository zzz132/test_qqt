package persistence

import (
	"errors"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func TestSceneActivityPickupCommitsWithoutReadingUnrelatedInventory(t *testing.T) {
	ctx := t.Context()
	const uin = 101
	const unrelatedItem = 9013
	store := activityTestStore(t, 20000, game.NewPermanentItemInfo(unrelatedItem, 1))
	store.db.SetMaxOpenConns(1)
	cfg, err := store.GetActivityConfig(ctx, activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	at := cfg.EarnEndsAt.Add(-time.Second)
	req := activities.Request{ActivityID: cfg.ID, RequestID: "scene-pickup", Action: "pickup", Quantity: 1,
		Source: activities.SourceAdventureCandy, PickupID: "scene-instance", ExpectedItemID: activities.StarfleeceStarID}
	// An unrelated row that the full-inventory projection cannot decode.
	// Keep it in the fixture only long enough to exercise the scene transaction.
	if _, err := store.db.ExecContext(ctx, "PRAGMA ignore_check_constraints=ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE player_inventory SET quantity=4294967296 WHERE uin=? AND item_id=?", uin, unrelatedItem); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ActivityState(ctx, uin, cfg.ID, at); err == nil {
		t.Fatal("control: a complete inventory projection should fail on the fixture")
	}
	if err := store.CommitSceneActivityPickup(ctx, uin, req, at); err != nil {
		t.Fatalf("scene pickup used the unrelated row: %v", err)
	}
	if err := store.CommitSceneActivityPickup(ctx, uin, req, cfg.EarnEndsAt); err != nil {
		t.Fatalf("same receipt should remain replayable after earning closes: %v", err)
	}
	conflict := req
	conflict.PickupID = "different-instance"
	if err := store.CommitSceneActivityPickup(ctx, uin, conflict, at); !errors.Is(err, activities.ErrRequestConflict) {
		t.Fatalf("changed request should conflict with its receipt: %v", err)
	}
	duplicate := req
	duplicate.RequestID = "different-request"
	if err := store.CommitSceneActivityPickup(ctx, uin, duplicate, at); !errors.Is(err, activities.ErrPickupClaimed) {
		t.Fatalf("duplicate physical pickup should fail: %v", err)
	}
	if _, err := store.db.ExecContext(ctx, "UPDATE player_inventory SET quantity=1 WHERE uin=? AND item_id=?", uin, unrelatedItem); err != nil {
		t.Fatal(err)
	}
	replay, err := store.PickupActivityItem(ctx, uin, req, at)
	if err != nil || !replay.Replayed || replay.State.Inventory[activities.StarfleeceStarID] != 1 ||
		replay.State.DailyCounts["drop:"+cfg.QuotaSource(req.Source)] != 1 ||
		replay.State.Inventory[unrelatedItem] != 1 || len(replay.Reward.Items) != 1 {
		t.Fatalf("receipt reconciliation failed: %+v, %v", replay, err)
	}
}
