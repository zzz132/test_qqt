package application

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func purpleDiamondCatalog(t *testing.T) *shopcatalog.Catalog {
	t.Helper()
	catalog, err := shopcatalog.NewCatalog(848, []itemcatalog.RegistryEntry{
		{ItemID: uint32(persistence.PurpleSevenDayStockItemID), Category: "card", ResourceID: 1, Name: "紫钻[7日", Description: "购买后存放仓库；点击使用时开始计时，持续7日。"},
		{ItemID: uint32(persistence.PurpleThirtyDayStockItemID), Category: "card", ResourceID: 1, Name: "紫钻[30日", Description: "购买后存放仓库；点击使用时开始计时，持续30日。"},
	}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestPurpleDiamondCardsAreFinalPricedExperienceStock(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "purple-shop.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_201
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = persistence.PurpleSevenDayPrice + persistence.PurpleThirtyDayPrice
	if err := store.Save(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	catalog := purpleDiamondCatalog(t)
	for _, want := range []struct {
		id    uint32
		name  string
		price uint32
	}{
		{uint32(persistence.PurpleSevenDayStockItemID), "紫钻[7日", persistence.PurpleSevenDayPrice},
		{uint32(persistence.PurpleThirtyDayStockItemID), "紫钻[30日", persistence.PurpleThirtyDayPrice},
	} {
		product, found := catalog.Lookup(want.id)
		if !found || product.ItemID != uint16(want.id) || product.Type != 0x0202 || product.Name != want.name || product.Quantity != 1 || product.AvailablePeriod != 0 || product.SugarPrice != want.price || product.QPrice != shopcatalog.LocalQPrice || product.QQPointPrice != shopcatalog.LocalQQPointPrice {
			t.Fatalf("purple product %d = %+v found=%t", want.id, product, found)
		}
	}
	seven, err := service.PurchaseCommodity(t.Context(), uin, catalog, uint32(persistence.PurpleSevenDayStockItemID), PaymentGameMoney, false)
	if err != nil || seven.Status != PurchaseSuccess || seven.BalanceLeft != persistence.PurpleThirtyDayPrice || seven.Product.SugarPrice != persistence.PurpleSevenDayPrice {
		t.Fatalf("seven-day purchase = %+v err=%v", seven, err)
	}
	thirty, err := service.PurchaseCommodity(t.Context(), uin, catalog, uint32(persistence.PurpleThirtyDayStockItemID), PaymentGameMoney, false)
	if err != nil || thirty.Status != PurchaseSuccess || thirty.BalanceLeft != 0 {
		t.Fatalf("thirty-day purchase = %+v err=%v", thirty, err)
	}
	for _, itemID := range []uint16{persistence.PurpleSevenDayStockItemID, persistence.PurpleThirtyDayStockItemID} {
		item, found, err := store.InventoryItem(t.Context(), uin, itemID)
		if err != nil || !found || item.NumOfItem != 1 || item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("purple stock %d = %+v found=%t err=%v", itemID, item, found, err)
		}
	}
	again, err := service.PurchaseCommodity(t.Context(), uin, catalog, uint32(persistence.PurpleSevenDayStockItemID), PaymentGameMoney, false)
	if err != nil || again.Status != PurchaseInsufficientFunds || again.BalanceLeft != 0 {
		t.Fatalf("empty-wallet purchase = %+v err=%v", again, err)
	}
}

func TestPurpleDiamondCardUseExtendsTimedIdentity(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "purple-use.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_202
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 0
	seed.Inventory = []game.ItemInfo{
		game.NewPermanentItemInfo(persistence.PurpleSevenDayStockItemID, 1),
		game.NewPermanentItemInfo(persistence.PurpleThirtyDayStockItemID, 1),
	}
	if err := store.Save(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	profile, receipt, changed, err := service.ActivatePurpleDiamondCard(t.Context(), uin, persistence.PurpleSevenDayStockItemID, "application-seven", now)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Days != 7 || receipt.Remaining != 0 || receipt.Replayed || len(changed) != 1 {
		t.Fatalf("seven-day application receipt = %+v changed=%+v", receipt, changed)
	}
	if profile.GameInfo.Money != 0 {
		t.Fatalf("card use changed wallet: %+v", profile.GameInfo)
	}
	_, receipt, _, err = service.ActivatePurpleDiamondCard(t.Context(), uin, persistence.PurpleThirtyDayStockItemID, "application-thirty", now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := now.Add(7*24*time.Hour + 30*24*time.Hour).Unix(); receipt.ExpiresUnix != want {
		t.Fatalf("thirty-day application expiry = %d, want %d", receipt.ExpiresUnix, want)
	}
	_, replay, _, err := service.ActivatePurpleDiamondCard(t.Context(), uin, persistence.PurpleThirtyDayStockItemID, "application-thirty", now.Add(2*time.Hour))
	if err != nil || !replay.Replayed || replay.ExpiresUnix != receipt.ExpiresUnix {
		t.Fatalf("application replay = %+v err=%v", replay, err)
	}
}
