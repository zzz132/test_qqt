package persistence

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestVIPCardsRemainUnstartedUntilUsedAndExpireNaturally(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "vip.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 20_000
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	for _, purchase := range []struct {
		id    uint16
		price uint32
	}{{VIPOneDayStockID, 1000}, {VIPSevenDayStockID, 5000}} {
		if _, err := store.PurchaseInventoryItem(ctx, uin, game.NewPermanentItemInfo(purchase.id, 2), purchase.price*2, true); err != nil {
			t.Fatal(err)
		}
	}
	before, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if before.GameInfo.Money != 8_000 {
		t.Fatalf("balance after stock purchases = %d", before.GameInfo.Money)
	}
	for _, item := range before.Inventory {
		if item.ItemID == VIPActiveItemID || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("stock unexpectedly started timing: %+v", item)
		}
	}
	now := time.Unix(1_800_000_000, 0)
	changed, expires, err := store.ActivateVIPCard(ctx, uin, VIPOneDayStockID, now)
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(now.Add(24*time.Hour)) || len(changed) != 2 || changed[0].NumOfItem != 1 || changed[1].ItemID != VIPActiveItemID || !changed[1].ActiveAt(now) || changed[1].ActiveAt(expires) {
		t.Fatalf("one-day activation changed=%+v expires=%s", changed, expires)
	}
	if _, _, err := store.ActivateVIPCard(ctx, uin, VIPSevenDayStockID, now.Add(time.Hour)); err == nil {
		t.Fatal("overlapping activation was accepted")
	}
	stock, found, err := store.InventoryItem(ctx, uin, VIPSevenDayStockID)
	if err != nil || !found || stock.NumOfItem != 2 {
		t.Fatalf("rejected activation consumed stock: %+v found=%t err=%v", stock, found, err)
	}
	changed, expires, err = store.ActivateVIPCard(ctx, uin, VIPSevenDayStockID, now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !expires.Equal(now.Add(8*24*time.Hour)) || changed[1].AvailPeriod != uint32((7*24*time.Hour)/time.Second) {
		t.Fatalf("seven-day activation changed=%+v expires=%s", changed, expires)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE player_inventory SET buy_time = ? WHERE uin = ? AND item_id = ?`, time.Now().Add(-8*24*time.Hour).Unix(), uin, VIPActiveItemID); err != nil {
		t.Fatal(err)
	}
	after, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range after.Inventory {
		if item.ItemID == VIPActiveItemID {
			t.Fatalf("expired VIP still loaded as active: %+v", item)
		}
	}
}

func TestVIPCardUseDoesNotReplacePermanentLegacyVIP(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "vip.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_001
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	if err := store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(VIPActiveItemID, 1)); err != nil {
		t.Fatal(err)
	}
	if err := store.SetInventoryItem(ctx, uin, game.NewPermanentItemInfo(VIPOneDayStockID, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ActivateVIPCard(ctx, uin, VIPOneDayStockID, time.Now()); err == nil {
		t.Fatal("permanent VIP was overwritten")
	}
	stock, found, err := store.InventoryItem(ctx, uin, VIPOneDayStockID)
	if err != nil || !found || stock.NumOfItem != 1 {
		t.Fatalf("VIP stock lost on rejected activation: %+v found=%t err=%v", stock, found, err)
	}
}
