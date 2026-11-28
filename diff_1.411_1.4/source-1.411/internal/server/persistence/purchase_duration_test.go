package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
)

func TestPurchaseInventoryItemRentsRenewsAndExpiresCosmetic(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	const period uint32 = 180 * 24 * 60 * 60
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 5_000
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	item := game.NewPermanentItemInfo(2067, 1)
	item.AvailPeriod = period
	first, err := store.PurchaseInventoryItem(ctx, uin, item, 1_000, false)
	if err != nil {
		t.Fatal(err)
	}
	if first.GameInfo.Money != 4_000 || len(first.Inventory) != 1 || first.Inventory[0].AvailPeriod != period || first.Inventory[0].BuyTime == 0 {
		t.Fatalf("first purchase = %+v", first)
	}
	second, err := store.PurchaseInventoryItem(ctx, uin, item, 1_000, false)
	if err != nil {
		t.Fatal(err)
	}
	if second.GameInfo.Money != 3_000 || len(second.Inventory) != 1 || second.Inventory[0].NumOfItem != 1 {
		t.Fatalf("renewal = %+v", second)
	}
	if got := second.Inventory[0].AvailPeriod; got < 2*period-1 || got > 2*period {
		t.Fatalf("renewed duration = %d, want about %d", got, 2*period)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE player_inventory SET buy_time = ?, available_period = 1 WHERE uin = ? AND item_id = ?`, time.Now().Add(-time.Hour).Unix(), uin, item.ItemID); err != nil {
		t.Fatal(err)
	}
	expired, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if len(expired.Inventory) != 0 {
		t.Fatalf("expired cosmetic remains usable: %+v", expired.Inventory)
	}
	rebought, err := store.PurchaseInventoryItem(ctx, uin, item, 1_000, false)
	if err != nil {
		t.Fatal(err)
	}
	if rebought.GameInfo.Money != 2_000 || len(rebought.Inventory) != 1 || rebought.Inventory[0].AvailPeriod != period || rebought.Inventory[0].NumOfItem != 1 {
		t.Fatalf("rebought expired cosmetic = %+v", rebought)
	}
}

func TestPermanentInventoryItemRemainsPermanentAndBlocksRentalConversion(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 2_000
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	permanent := game.NewPermanentItemInfo(2067, 1)
	if _, err := store.PurchaseInventoryItem(ctx, uin, permanent, 500, false); err != nil {
		t.Fatal(err)
	}
	temporary := permanent
	temporary.AvailPeriod = 180 * 24 * 60 * 60
	if _, err := store.PurchaseInventoryItem(ctx, uin, temporary, 500, false); !errors.Is(err, ErrInventoryItemOwned) {
		t.Fatalf("permanent item's rental conversion error = %v", err)
	}
	stored, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if stored.GameInfo.Money != 1_500 || len(stored.Inventory) != 1 || stored.Inventory[0].AvailPeriod != game.LocalPermanentAvailablePeriod || stored.Inventory[0].BuyTime != 0 {
		t.Fatalf("permanent item changed = %+v", stored)
	}
}

func TestExpiredRentalsReleaseInventoryKindSlots(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 500
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	for itemID := 1000; itemID < 1500; itemID++ {
		if _, err := store.db.ExecContext(ctx, `INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period)
			VALUES(?,?,1,0,0,0,0,?,1)`, uin, itemID, time.Now().Add(-time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.PurchaseInventoryItem(ctx, uin, game.NewPermanentItemInfo(2067, 1), 100, false); err != nil {
		t.Fatalf("expired rentals still consume account inventory kind slots: %v", err)
	}
}

func TestMarriageRingPurchaseStaysPermanentWhileCosmeticRentalExpires(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const proposerUIN uint32 = 1_000_001
	const spouseUIN uint32 = 1_000_002
	for index, uin := range []uint32{proposerUIN, spouseUIN} {
		profile := game.DefaultPlayerProfile()
		profile.Nickname = []string{"租赁甲", "租赁乙"}[index]
		profile.Gender = byte(index)
		profile.GameInfo.Money = 1_000
		if _, err := store.LoadOrCreate(ctx, uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetInventoryItem(ctx, proposerUIN, game.NewPermanentItemInfo(MarriageProposalItemID, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateMarriageProposal(ctx, proposerUIN, spouseUIN, "租赁戒指测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AnswerMarriageProposal(ctx, spouseUIN, proposerUIN, true); err != nil {
		t.Fatal(err)
	}
	ring := game.NewPermanentItemInfo(MarriageRingItemFirst, 1)
	ring.AvailPeriod = 60
	if _, err := store.PurchaseInventoryItem(ctx, proposerUIN, ring, 100, false); err != nil {
		t.Fatal(err)
	}
	if got, err := store.EquippedMarriageRing(ctx, proposerUIN); err != nil || got != MarriageRingItemFirst {
		t.Fatalf("active ring = %d, err=%v", got, err)
	}
	if _, err := store.EquipMarriageRing(ctx, proposerUIN, MarriageRingItemFirst); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(ctx, proposerUIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, owned := range profile.Inventory {
		if owned.ItemID == MarriageRingItemFirst && (owned.BuyTime != 0 || owned.AvailPeriod != game.LocalPermanentAvailablePeriod) {
			t.Fatalf("marriage ring purchase was still temporary: %+v", owned)
		}
	}
	if got, err := store.EquippedMarriageRing(ctx, proposerUIN); err != nil || got != MarriageRingItemFirst {
		t.Fatalf("permanent ring lost selection = %d, err=%v", got, err)
	}
	appearance := game.NewPermanentItemInfo(2067, 1)
	appearance.AvailPeriod = 60
	if _, err := store.PurchaseInventoryItem(ctx, proposerUIN, appearance, 100, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE player_inventory SET buy_time = ? WHERE uin = ? AND item_id = ?`, time.Now().Add(-time.Hour).Unix(), proposerUIN, appearance.ItemID); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyEquipmentChanges(ctx, proposerUIN, []equipment.Change{{
		RoleID: 1, Slot: equipment.SlotClothAdornment, ItemID: appearance.ItemID, Equipped: true,
	}}); err == nil {
		t.Fatal("expired cosmetic could be equipped")
	}
}

func TestOpeningStoreConvertsLegacyRentedMarriageRing(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_001
	if _, err = store.LoadOrCreate(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if err = store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(MarriageRingItemLast, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE player_inventory SET buy_time = ?, available_period = 60
		WHERE uin = ? AND item_id = ?`, time.Now().Add(-time.Hour).Unix(), uin, MarriageRingItemLast); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range profile.Inventory {
		if item.ItemID == MarriageRingItemLast {
			if item.NumOfItem != 1 || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("legacy marriage ring was not made permanent: %+v", item)
			}
			return
		}
	}
	t.Fatal("legacy marriage ring disappeared during migration")
}

func TestExpiredBlastWaveRequiresReequipAfterRepurchase(t *testing.T) {
	ctx := t.Context()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const uin = uint32(1_000_001)
	const itemID = uint16(34008)
	const price uint32 = 100_000
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 3 * price
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	grant := game.NewPermanentItemInfo(itemID, 1)
	grant.AvailPeriod = 180 * game.ItemPeriodSecondsPerDay
	if _, err := store.PurchaseInventoryItem(ctx, uin, grant, price, false); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyEquipmentChanges(ctx, uin, []equipment.Change{
		{ItemID: itemID, Slot: equipment.SlotBlastWave, RoleID: 7, Equipped: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurchaseInventoryItem(ctx, uin, grant, price, false); err != nil {
		t.Fatal(err)
	}
	if assignments, err := store.LoadEquipment(ctx, uin); err != nil || len(assignments) != 1 || assignments[0].ItemID != itemID {
		t.Fatalf("early renewal lost equipped color: %v, %v", assignments, err)
	}

	if _, err := store.db.ExecContext(ctx, "UPDATE player_inventory SET buy_time=?,available_period=1 WHERE uin=? AND item_id=?", time.Now().Add(-time.Hour).Unix(), uin, itemID); err != nil {
		t.Fatal(err)
	}
	bought, err := store.PurchaseInventoryItem(ctx, uin, grant, price, false)
	if err != nil || len(bought.Inventory) != 1 || bought.Inventory[0].AvailPeriod != grant.AvailPeriod {
		t.Fatalf("repurchase did not give a new 180-day term: %+v, %v", bought.Inventory, err)
	}
	if bought.GameInfo.Money != 0 {
		t.Fatalf("three purchases should charge %d sugar, remaining %d", 3*price, bought.GameInfo.Money)
	}
	if assignments, err := store.LoadEquipment(ctx, uin); err != nil || len(assignments) != 0 {
		t.Fatalf("repurchase unexpectedly re-equipped color: %v, %v", assignments, err)
	}
}
