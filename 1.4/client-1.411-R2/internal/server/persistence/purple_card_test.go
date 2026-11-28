package persistence

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestPurpleDiamondStockCardsStartAndExtendTimedIdentity(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "purple-card.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_101
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = PurpleSevenDayPrice + PurpleThirtyDayPrice
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	for _, purchase := range []struct {
		id    uint16
		price uint32
	}{
		{PurpleSevenDayStockItemID, PurpleSevenDayPrice},
		{PurpleThirtyDayStockItemID, PurpleThirtyDayPrice},
	} {
		if _, err := store.PurchaseInventoryItem(ctx, uin, game.NewPermanentItemInfo(purchase.id, 1), purchase.price, true); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.GameInfo.Money != 0 {
		t.Fatalf("balance after stock purchase = %d", loaded.GameInfo.Money)
	}
	for _, itemID := range []uint16{PurpleSevenDayStockItemID, PurpleThirtyDayStockItemID} {
		item, found, err := store.InventoryItem(ctx, uin, itemID)
		if err != nil || !found || item.NumOfItem != 1 || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("stock item %d = %+v found=%t err=%v", itemID, item, found, err)
		}
	}

	now := time.Unix(1_800_000_000, 0)
	receipt, changed, err := store.ActivatePurpleDiamondCard(ctx, uin, PurpleSevenDayStockItemID, "seven-day-token", now)
	if err != nil {
		t.Fatal(err)
	}
	sevenExpiry := now.Add(7 * 24 * time.Hour).Unix()
	if receipt.Days != 7 || receipt.ExpiresUnix != sevenExpiry || receipt.Remaining != 0 || receipt.Replayed {
		t.Fatalf("seven-day receipt = %+v", receipt)
	}
	if len(changed) != 1 || changed[0].ItemID != PurpleSevenDayStockItemID || changed[0].NumOfItem != 0 {
		t.Fatalf("seven-day inventory change = %+v", changed)
	}
	if _, found, err := store.InventoryItem(ctx, uin, PurpleSevenDayStockItemID); err != nil || found {
		t.Fatalf("seven-day card remained after use: found=%t err=%v", found, err)
	}

	replay, replayChanged, err := store.ActivatePurpleDiamondCard(ctx, uin, PurpleSevenDayStockItemID, "seven-day-token", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || replay.ExpiresUnix != sevenExpiry || replay.Remaining != 0 {
		t.Fatalf("seven-day replay = %+v", replay)
	}
	if len(replayChanged) != 1 || replayChanged[0].NumOfItem != 0 {
		t.Fatalf("replay changed inventory = %+v", replayChanged)
	}

	thirty, changedThirty, err := store.ActivatePurpleDiamondCard(ctx, uin, PurpleThirtyDayStockItemID, "seven-day-token", now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	thirtyExpiry := now.Add(7*24*time.Hour + 30*24*time.Hour).Unix()
	if thirty.Days != 30 || thirty.ExpiresUnix != thirtyExpiry || thirty.Remaining != 0 || thirty.Replayed {
		t.Fatalf("thirty-day receipt = %+v", thirty)
	}
	if len(changedThirty) != 1 || changedThirty[0].NumOfItem != 0 {
		t.Fatalf("thirty-day inventory change = %+v", changedThirty)
	}

	active, err := store.EffectiveIdentity(ctx, uin, 0, time.Unix(thirtyExpiry-1, 0))
	if err != nil || active&uint32(game.IdentityPurpleDiamond) == 0 {
		t.Fatalf("identity was not active before expiry: 0x%X err=%v", active, err)
	}
	expired, err := store.EffectiveIdentity(ctx, uin, 0, time.Unix(thirtyExpiry, 0))
	if err != nil || expired&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatalf("identity remained active at expiry: 0x%X err=%v", expired, err)
	}
}

func TestPurpleDiamondCardUseStartsFromNowWhenExpired(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "purple-expired.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1_000_102
	profile := game.DefaultPlayerProfile()
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(PurpleSevenDayStockItemID, 1)}
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	if _, err := store.db.ExecContext(ctx, `INSERT INTO player_timed_purple_diamond(uin, expires_unix) VALUES(?, ?)`, uin, now.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	receipt, _, err := store.ActivatePurpleDiamondCard(ctx, uin, PurpleSevenDayStockItemID, "expired-token", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(7 * 24 * time.Hour).Unix(); receipt.ExpiresUnix != want {
		t.Fatalf("expired card expiry = %d, want %d", receipt.ExpiresUnix, want)
	}
}

func TestPurpleDiamondPurchaseRejectsFundsAndFullInventory(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "purple-reject.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const poorUIN uint32 = 1_000_103
	poor := game.DefaultPlayerProfile()
	poor.GameInfo.Money = PurpleSevenDayPrice - 1
	if err := store.Save(ctx, poorUIN, poor); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurchaseInventoryItem(ctx, poorUIN, game.NewPermanentItemInfo(PurpleSevenDayStockItemID, 1), PurpleSevenDayPrice, true); !errors.Is(err, ErrInsufficientGameMoney) {
		t.Fatalf("insufficient funds error = %v", err)
	}
	afterPoor, err := store.Load(ctx, poorUIN)
	if err != nil || afterPoor.GameInfo.Money != PurpleSevenDayPrice-1 {
		t.Fatalf("insufficient purchase changed money: %+v err=%v", afterPoor.GameInfo, err)
	}
	if _, found, err := store.InventoryItem(ctx, poorUIN, PurpleSevenDayStockItemID); err != nil || found {
		t.Fatalf("insufficient purchase granted a card: found=%t err=%v", found, err)
	}

	const fullUIN uint32 = 1_000_104
	full := game.DefaultPlayerProfile()
	full.GameInfo.Money = PurpleSevenDayPrice
	if err := store.Save(ctx, fullUIN, full); err != nil {
		t.Fatal(err)
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for itemID := 1; itemID <= game.MaxInventoryKindCount; itemID++ {
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_inventory(
			uin, item_id, quantity, item_status, item_role_id, item_effect, item_color, buy_time, available_period
		) VALUES(?, ?, 1, 0, 0, 0, 0, 0, 0)`, fullUIN, itemID); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PurchaseInventoryItem(ctx, fullUIN, game.NewPermanentItemInfo(PurpleSevenDayStockItemID, 1), PurpleSevenDayPrice, true); !errors.Is(err, ErrInventoryKindLimitReached) {
		t.Fatalf("full inventory error = %v", err)
	}
	afterFull, err := store.Load(ctx, fullUIN)
	if err != nil || afterFull.GameInfo.Money != PurpleSevenDayPrice {
		t.Fatalf("full inventory purchase changed money: %+v err=%v", afterFull.GameInfo, err)
	}
	if _, found, err := store.InventoryItem(ctx, fullUIN, PurpleSevenDayStockItemID); err != nil || found {
		t.Fatalf("full inventory purchase granted a card: found=%t err=%v", found, err)
	}
}
