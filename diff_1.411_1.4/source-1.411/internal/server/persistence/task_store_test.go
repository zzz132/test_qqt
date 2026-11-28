package persistence

import (
	"context"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestDailyTasksPersistAndUpdate(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	if err = store.CreateAccount(context.Background(), 1_000_001, profile, "test-password"); err != nil {
		t.Fatal(err)
	}
	seeds := []TaskSeed{{TaskID: 1, ProgressSlots: 1}, {TaskID: 5003, ProgressSlots: 2}}
	records, err := store.EnsureDailyTasks(context.Background(), 1_000_001, "2026-09-16", seeds)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || len(records[1].Progress) != 2 || records[0].State != TaskStateAvailable {
		t.Fatalf("records=%+v", records)
	}
	accepted, err := store.AcceptTask(context.Background(), 1_000_001, "2026-09-16", 1, 100, 200)
	if err != nil || accepted.State != TaskStateActive || accepted.AcceptedUnix != 100 || accepted.Deadline != 200 {
		t.Fatalf("accepted=%+v err=%v", accepted, err)
	}
	records, err = store.UpdateDailyTasks(context.Background(), 1_000_001, "2026-09-16", func(rows []TaskRecord) error { rows[0].Progress[0] = 5; rows[0].State = TaskStateCompleted; return nil })
	if err != nil {
		t.Fatal(err)
	}
	records, err = store.EnsureDailyTasks(context.Background(), 1_000_001, "2026-09-16", seeds)
	if err != nil {
		t.Fatal(err)
	}
	if records[0].Progress[0] != 5 || records[0].State != TaskStateCompleted {
		t.Fatalf("not persisted: %+v", records)
	}
}

func TestClaimTaskIsAtomicAndOneShot(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = 10
	if err = store.CreateAccount(context.Background(), uin, profile, "test-password"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.EnsureDailyTasks(context.Background(), uin, "2026-09-16", []TaskSeed{{TaskID: 1, ProgressSlots: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcceptTask(context.Background(), uin, "2026-09-16", 1, 100, 200); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateDailyTasks(context.Background(), uin, "2026-09-16", func(rows []TaskRecord) error {
		rows[0].State = TaskStateCompleted
		rows[0].Progress[0] = 5
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	reward := TaskReward{Points: 100, Honor: 7, Items: []game.ItemInfo{game.NewPermanentItemInfo(294, 5)}}
	updated, err := store.ClaimTask(context.Background(), uin, "2026-09-16", 1, reward)
	if err != nil {
		t.Fatal(err)
	}
	if updated.GameInfo.Point != 110 || updated.Honor != 7 || len(updated.Inventory) != 1 || updated.Inventory[0].NumOfItem != 5 {
		t.Fatalf("updated=%+v", updated)
	}
	if _, err = store.ClaimTask(context.Background(), uin, "2026-09-16", 1, reward); err == nil {
		t.Fatal("duplicate task claim succeeded")
	}
	unchanged, err := store.Load(context.Background(), uin)
	if err != nil || unchanged.GameInfo.Point != 110 || unchanged.Inventory[0].NumOfItem != 5 {
		t.Fatalf("duplicate claim changed profile: %+v err=%v", unchanged, err)
	}
}
