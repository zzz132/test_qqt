package application

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPetSkillFixedPricePurchaseDebitsAtomicallyAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bonus-prices.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1000001
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 10500
	if _, err = service.LoadOrCreate(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级", Description: "增加所获得的糖币6%"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 27001, PaymentGameMoney, false, 2)
	if err != nil || result.Status != PurchaseSuccess || result.Product.SugarPrice != 10000 || result.BalanceLeft != 500 || len(result.Profile.Inventory) != 1 || result.Profile.Inventory[0].NumOfItem != 2 {
		t.Fatalf("bonus purchase = %+v, error=%v", result, err)
	}
	rejected, err := service.PurchaseCommodity(t.Context(), uin, catalog, 27001, PaymentGameMoney, false)
	if err != nil || rejected.Status != PurchaseInsufficientFunds || rejected.Product.SugarPrice != 5000 || rejected.BalanceLeft != 500 {
		t.Fatalf("insufficient funds = %+v error=%v", rejected, err)
	}
	if _, err = service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 27001, PaymentGameMoney, false, math.MaxUint32); err == nil {
		t.Fatal("overflowing basket was accepted")
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reloaded, err := NewPlayerService(reopened, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := reloaded.Load(t.Context(), uin)
	if err != nil || profile.GameInfo.Money != 500 || len(profile.Inventory) != 1 || profile.Inventory[0].NumOfItem != 2 {
		t.Fatalf("persisted wallet/stock = %+v error=%v", profile, err)
	}
}

// Exercise the actual local-resource catalog, its published INI, purchases and
// pet-card sales against one temporary account across a genuine SQLite reopen.
func TestCandidateLocalShopBasketsAndPetSalePersistAcrossRestart(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit candidate resource root required")
	}
	version, items, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	commodityVersion, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil || commodityVersion != version {
		t.Fatalf("registry versions item=%d commodity=%d error=%v", version, commodityVersion, err)
	}
	if err = shopcatalog.ValidateCommodityINI(filepath.Join(root, "config", "Commodity.ini"), version, items, commodities, 0); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(version, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	for id, price := range map[uint32]uint32{4052: 6000, 4055: 10000, 4058: 15000, 9021: 80000, 9022: 130000, 9023: 180000, 9024: 240000, 9025: 320000, 9026: 520000} {
		product, ok := catalog.Lookup(id)
		if !ok || product.SugarPrice != price {
			t.Fatalf("tenth final resource price %d: %+v found=%v", id, product, ok)
		}
	}
	for id := uint32(28081); id <= 28084; id++ {
		if product, ok := catalog.Lookup(id); ok {
			t.Fatalf("GM preview card reached normal storefront: %+v", product)
		}
	}
	path := filepath.Join(t.TempDir(), "mixed-shop-sale.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 10000000
	// These five S cards represent pre-existing gameplay drops, not shop stock.
	profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(28047, 5)}
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	wantMoney := profile.GameInfo.Money
	wantStock := map[uint16]uint32{28047: 5}
	assertAccount := func() {
		t.Helper()
		persisted, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		stock := map[uint16]uint32{}
		for _, item := range persisted.Inventory {
			if _, duplicate := stock[item.ItemID]; duplicate || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("duplicate or non-permanent purchased stock: %+v", item)
			}
			stock[item.ItemID] = item.NumOfItem
		}
		if persisted.GameInfo.Money != wantMoney || !reflect.DeepEqual(stock, wantStock) {
			t.Fatalf("account money=%d want=%d stock=%v want=%v", persisted.GameInfo.Money, wantMoney, stock, wantStock)
		}
	}
	buy := func(id, bundles, price, units uint32) {
		t.Helper()
		result, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, id, PaymentGameMoney, false, bundles)
		wantMoney -= price * bundles
		wantStock[uint16(id)] += units * bundles
		if err != nil || result.Status != PurchaseSuccess || result.Product.SugarPrice != price*bundles || result.Product.Quantity != units*bundles || result.BalanceLeft != wantMoney {
			t.Fatalf("buy %d x%d: %+v error=%v", id, bundles, result, err)
		}
		assertAccount()
		unit, _ := catalog.Lookup(id)
		if unit.SugarPrice != price || unit.Quantity != units {
			t.Fatal("bulk purchase mutated shared unit offer", unit)
		}
	}
	buy(473, 3, 1000, 1)
	for id := uint32(27001); id <= 27080; id++ {
		buy(id, 2, 5000, 1)
	}
	quote, err := service.QuotePetCardSaleCount(t.Context(), uin, 28047, 3)
	if err != nil || quote.Price != 40000 || quote.Quantity != 5 || quote.Count != 3 {
		t.Fatalf("S-card quote=%+v error=%v", quote, err)
	}
	sale, _, err := service.SellPetCardCount(t.Context(), uin, 28047, 3, quote.Token)
	wantMoney += 120000
	wantStock[28047] = 2
	if err != nil || sale.Replayed || sale.Balance != wantMoney || sale.Count != 3 || sale.Item.NumOfItem != 2 {
		t.Fatalf("sale=%+v error=%v", sale, err)
	}
	assertAccount()
	buy(473, 2, 1000, 1)
	buy(27080, 3, 5000, 1)
	for _, count := range []uint32{0, math.MaxUint32} {
		if _, err = service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 473, PaymentGameMoney, false, count); err == nil {
			t.Fatalf("invalid feather basket count=%d accepted", count)
		}
		assertAccount()
	}
	rejected, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 27001, PaymentGameMoney, false, wantMoney/5000+1)
	if err != nil || rejected.Status != PurchaseInsufficientFunds || rejected.BalanceLeft != wantMoney {
		t.Fatalf("large basket partially committed or misquoted: %+v error=%v", rejected, err)
	}
	assertAccount()
	rejected, err = service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 473, PaymentQCoin, false, 2)
	if err != nil || rejected.Status != PurchaseExternalFunds {
		t.Fatalf("external funds rejection=%+v error=%v", rejected, err)
	}
	assertAccount()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	service, err = NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	assertAccount()
	replay, current, err := service.SellPetCardCount(t.Context(), uin, 28047, 3, quote.Token)
	if err != nil || !replay.Replayed || replay.Balance != wantMoney || current.GameInfo.Money != wantMoney || replay.Item.NumOfItem != 2 {
		t.Fatalf("restart replay rewound post-sale purchases: %+v error=%v", replay, err)
	}
	assertAccount()
	// Replayed sale notifications and two different bundle purchases all use
	// the same account. A stale sale receipt must not rewind either wallet or
	// stock while the two purchase streams are committing.
	var workers sync.WaitGroup
	failures := make(chan error, 30)
	for i := 0; i < 30; i++ {
		workers.Add(1)
		go func(operation int) {
			defer workers.Done()
			if operation%3 == 0 {
				sale, _, err := service.SellPetCardCount(t.Context(), uin, 28047, 3, quote.Token)
				if err != nil || !sale.Replayed || sale.Count != 3 || sale.Item.NumOfItem != 2 {
					failures <- fmt.Errorf("parallel sale replay=%+v error=%v", sale, err)
				}
				return
			}
			id, price, units := uint32(473), uint32(1000), uint32(1)
			if operation%3 == 2 {
				id, price, units = 27080, 5000, 1
			}
			bought, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, id, PaymentGameMoney, false, 1)
			if err != nil || bought.Status != PurchaseSuccess || bought.Product.SugarPrice != price || bought.Product.Quantity != units {
				failures <- fmt.Errorf("parallel purchase=%+v error=%v", bought, err)
			}
		}(i)
	}
	workers.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	wantMoney -= 60000
	wantStock[473] += 10
	wantStock[27080] += 10
	assertAccount()
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	assertAccount()
	t.Logf("actual candidate INI/catalog: all80 books bought, 30 concurrent buy/replay operations and two SQLite reopens; final feather units=%d level10 books=%d S-cards=%d money=%d", wantStock[473], wantStock[27080], wantStock[28047], wantMoney)
}
