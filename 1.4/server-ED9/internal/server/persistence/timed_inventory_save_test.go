package persistence

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
)

func TestSavingProfileDoesNotTurnTimedInventoryPermanent(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_019
	now := time.Now().UTC()
	want := game.ItemInfo{ItemID: 121, NumOfItem: 1, BuyTime: uint32(now.Unix()), AvailPeriod: 7 * 24 * 60 * 60}
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{want}
	for save := range 2 {
		if err := store.Save(ctx, uin, profile); err != nil {
			t.Fatalf("save %d: %v", save, err)
		}
		profile, err = store.Load(ctx, uin)
		if err != nil || len(profile.Inventory) != 1 || profile.Inventory[0] != want {
			t.Fatalf("load after save %d: items=%+v err=%v, want %+v", save, profile.Inventory, err, want)
		}
	}
}

func TestExpiredRentalIsNotProjectedAsEquipped(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_020
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{{ItemID: 22, NumOfItem: 1, BuyTime: uint32(time.Now().Unix()), AvailPeriod: 60}}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyEquipmentChanges(ctx, uin, []equipment.Change{{RoleID: 1, Slot: equipment.SlotHeadFront, ItemID: 22, Equipped: true}}); err != nil {
		t.Fatal(err)
	}
	if assignments, err := store.LoadEquipment(ctx, uin); err != nil || len(assignments) != 1 {
		t.Fatalf("active rental loadout = %+v, %v", assignments, err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE player_inventory SET buy_time = ? WHERE uin = ? AND item_id = 22`, time.Now().Add(-time.Hour).Unix(), uin); err != nil {
		t.Fatal(err)
	}
	if assignments, err := store.LoadEquipment(ctx, uin); err != nil || len(assignments) != 0 {
		t.Fatalf("expired rental still visible as equipped: %+v, %v", assignments, err)
	}
}
