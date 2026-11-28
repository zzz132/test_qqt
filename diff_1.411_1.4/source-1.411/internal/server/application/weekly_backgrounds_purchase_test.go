package application

import (
	"path/filepath"
	"sync"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// weeklyBackgroundPurchaseFixture publishes the retired weekly-background
// definitions with their shared background artwork but without the closed
// commodity rows, matching the patched Python 2.3 client tables in 1.4.
func weeklyBackgroundPurchaseFixture(t *testing.T) (*persistence.PlayerStore, *shopcatalog.Catalog, uint32) {
	t.Helper()
	options := shopcatalog.MustLoadWeeklyBackgroundOptions()
	items := make([]itemcatalog.RegistryEntry, 0, len(options.Items))
	for _, item := range options.Items {
		items = append(items, itemcatalog.RegistryEntry{ItemID: item.ItemID, Category: item.Category,
			ResourceID: item.ResourceID, Name: item.Name, Description: item.Description})
	}
	catalog, err := shopcatalog.NewCatalog(848, items, nil, shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "weekly-purchases.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const uin uint32 = 1_000_431
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	profile.GameInfo.Money = 1_000_000
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	return store, catalog, uin
}

// 1.4 closed both weekly-background offers. Every legacy purchase path must be
// a normal business rejection that neither debits sugar nor grants an item.
func TestWeeklyBackgroundClosedOffersRejectWithoutDebitOrGrant(t *testing.T) {
	store, catalog, uin := weeklyBackgroundPurchaseFixture(t)
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	options := shopcatalog.MustLoadWeeklyBackgroundOptions()
	for _, reviewed := range options.Items {
		result, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, reviewed.CommodityID,
			PaymentGameMoney, false, 1)
		if err != nil || result.Status != PurchaseUnknownCommodity {
			t.Fatalf("weekly background %d purchase = %+v err=%v", reviewed.ItemID, result, err)
		}
	}
	after, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	if after.GameInfo.Money != 1_000_000 {
		t.Fatalf("closed offer debited money: %d", after.GameInfo.Money)
	}
	if len(after.Inventory) != 0 {
		t.Fatalf("closed offer granted inventory: %+v", after.Inventory)
	}
	// A replay of the same request has no target to charge twice either.
	basic := options.Items[0]
	for attempt := 0; attempt < 2; attempt++ {
		result, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, basic.CommodityID,
			PaymentGameMoney, false, 1)
		if err != nil || result.Status != PurchaseUnknownCommodity {
			t.Fatalf("repeated closed purchase %d = %+v err=%v", attempt, result, err)
		}
	}
	final, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	if final.GameInfo.Money != 1_000_000 || len(final.Inventory) != 0 {
		t.Fatalf("repeated closed purchase changed state: money:%d inventory:%+v", final.GameInfo.Money, final.Inventory)
	}
}

// The original TCP path has no ClientTime replay cache and both requests used
// to commit. With the offer retired, concurrent legacy requests must all be
// rejected, and the wallet must stay untouched.
func TestWeeklyBackgroundConcurrentClosedPurchasesAllRejected(t *testing.T) {
	store, catalog, uin := weeklyBackgroundPurchaseFixture(t)
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	basic := shopcatalog.MustLoadWeeklyBackgroundOptions().Items[0]
	const purchases = 2
	var wait sync.WaitGroup
	results := make([]PurchaseResult, purchases)
	failures := make([]error, purchases)
	for index := 0; index < purchases; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			results[index], failures[index] = service.PurchaseCommodityQuantity(
				t.Context(), uin, catalog, basic.CommodityID, PaymentGameMoney, false, 1)
		}(index)
	}
	wait.Wait()
	for index := 0; index < purchases; index++ {
		if failures[index] != nil || results[index].Status != PurchaseUnknownCommodity {
			t.Fatalf("purchase %d = %+v err=%v", index, results[index], failures[index])
		}
	}
	persisted, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.GameInfo.Money != 1_000_000 || len(persisted.Inventory) != 0 {
		t.Fatalf("concurrent closed purchases changed state: money:%d inventory:%+v",
			persisted.GameInfo.Money, persisted.Inventory)
	}
}

// An existing seven-day copy keeps its durable term: closing the offer must
// not delete the owned item, and the store still reports its remaining term.
func TestWeeklyBackgroundOwnedCopySurvivesRetirement(t *testing.T) {
	store, _, uin := weeklyBackgroundPurchaseFixture(t)
	options := shopcatalog.MustLoadWeeklyBackgroundOptions()
	basic := options.Items[0]
	item := game.NewPermanentItemInfo(uint16(basic.ItemID), 1)
	item.AvailPeriod = options.RentalSeconds()
	if _, err := store.PurchaseInventoryItem(t.Context(), uin, item, basic.SugarPrice, false); err != nil {
		t.Fatal(err)
	}
	owned, found, err := store.InventoryItem(t.Context(), uin, uint16(basic.ItemID))
	if err != nil || !found || owned.NumOfItem != 1 || owned.AvailPeriod != options.RentalSeconds() || owned.BuyTime == 0 {
		t.Fatalf("owned weekly background = %+v found=%t err=%v", owned, found, err)
	}
	// No second copy can be bought through the shop, so the owned row is the
	// only durable record for that identity.
	if len(options.Items) != 2 {
		t.Fatalf("reviewed plan entries = %d", len(options.Items))
	}
}
