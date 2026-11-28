package application

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/protocol/game"
)

func TestProfileSnapshotPublishesUnderAccountLockWithoutSavingView(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	ctx := context.Background()
	before, err := store.Load(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("publisher rejected")
	err = service.ReadProfileSnapshot(ctx, 1, func(profile game.PlayerProfile) error {
		value, ok := service.playerMu.Load(uint32(1))
		if !ok {
			t.Fatal("account mutex missing")
		}
		mutex := value.(*sync.Mutex)
		if mutex.TryLock() {
			mutex.Unlock()
			t.Fatal("publication is outside account mutation lock")
		}
		profile.GameInfo.Money = 0
		profile.GameInfo.Point = 0
		profile.GameInfo.ExtPoint = 0
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("publisher error = %v", err)
	}
	after, err := store.Load(ctx, 1)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("view persisted: %v", err)
	}
	// A failed publication releases the mutex and the next read sees a later commit.
	_, err = service.UpdateProfile(ctx, 1, func(profile *game.PlayerProfile) error {
		profile.GameInfo.Money = 1075
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = service.ReadProfileSnapshot(ctx, 1, func(profile game.PlayerProfile) error {
		if profile.GameInfo.Money != 1075 {
			t.Fatalf("stale snapshot: %d", profile.GameInfo.Money)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestProfileSnapshotLoadFailureDoesNotPublish(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 0)
	called := false
	err := service.ReadProfileSnapshot(context.Background(), 1000001, func(game.PlayerProfile) error { called = true; return nil })
	if err == nil || called {
		t.Fatalf("missing account published: called=%v err=%v", called, err)
	}
}

func TestProfileSnapshotKeepsNormalizedEquipmentAndAccountPreferences(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	ctx := context.Background()
	catalog, err := equipment.NewCatalog([]itemcatalog.Entry{{ID: 468, RegistryCategory: "platform", Name: "fixture effect"}})
	if err != nil {
		t.Fatal(err)
	}
	service.equipment = catalog
	tier := byte(9)
	_, err = service.UpdateProfile(ctx, 1, func(profile *game.PlayerProfile) error {
		profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(468, 1)}
		profile.AdventureTierOverride = &tier
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyEquipmentChanges(ctx, 1, []equipment.Change{{RoleID: 13, Slot: equipment.SlotPlatformEffect, ItemID: 468, Equipped: true}}); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	err = service.ReadProfileSnapshot(ctx, 1, func(profile game.PlayerProfile) error {
		if len(profile.Inventory) != 1 || profile.Inventory[0].ItemStatus != game.ItemStatusActive || profile.Inventory[0].ItemRoleID != 13 {
			t.Fatalf("lost projected equipment: %+v", profile.Inventory)
		}
		if profile.AdventureTierOverride == nil || *profile.AdventureTierOverride != tier {
			t.Fatal("lost tier preference")
		}
		profile.Inventory[0].NumOfItem = 0
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := store.Load(ctx, 1)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("projection saved over account: %v", err)
	}
	assignments, err := store.LoadEquipment(ctx, 1)
	if err != nil || len(assignments) != 1 || assignments[0].ItemID != 468 {
		t.Fatalf("equipment changed: %+v %v", assignments, err)
	}
}
