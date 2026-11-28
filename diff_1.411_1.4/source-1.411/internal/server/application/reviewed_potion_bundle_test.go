package application

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func reviewedPriceCatalog(t *testing.T) *shopcatalog.Catalog {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "deployment", "9yue15", "runtime", "client-patched")
	}
	version, items, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	commodityVersion, commodities, err := itemcatalog.LoadCommodityRegistry(root)
	if err != nil || version != commodityVersion {
		t.Fatalf("registry version %d/%d: %v", version, commodityVersion, err)
	}
	if os.Getenv("QQT_TEST_CLIENT_ROOT") != "" {
		if err := shopcatalog.ValidateCommodityINI(filepath.Join(root, "config", "Commodity.ini"), version, items, commodities, 0); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := shopcatalog.NewCatalog(version, items, commodities, 0)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestReviewedNinetyOffersSettleAtPublishedFinalPrices(t *testing.T) {
	catalog := reviewedPriceCatalog(t)
	want := map[uint32]uint32{
		4052: 6000, 4055: 10000, 4058: 15000,
		9021: 80000, 9022: 130000, 9023: 180000, 9024: 240000, 9025: 320000, 9026: 520000,
		20044: 10000,
	}
	for id := uint32(27001); id <= 27080; id++ {
		want[id] = 5000
	}
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "ninety-offers.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = 1000001
	profile := game.DefaultPlayerProfile()
	profile.Inventory = nil
	profile.GameInfo.Money = 10000000
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	balance := profile.GameInfo.Money
	for id, price := range want {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			quantity := uint32(1)
			if id == 20044 {
				quantity = 500
			}
			product, ok := catalog.Lookup(id)
			if !ok || product.SugarPrice != price || product.Quantity != quantity {
				t.Fatalf("published unit %d=%+v found=%v", id, product, ok)
			}
			result, err := service.PurchaseCommodity(t.Context(), uin, catalog, id, PaymentGameMoney, false)
			balance -= price
			if err != nil || result.Status != PurchaseSuccess || result.BalanceLeft != balance || result.Product.SugarPrice != price || result.Product.Quantity != quantity {
				t.Fatalf("actual debit/grant=%+v error=%v", result, err)
			}
		})
	}
	stored, err := store.Load(t.Context(), uin)
	if err != nil || stored.GameInfo.Money != balance || len(stored.Inventory) != 90 {
		t.Fatalf("complete ninety-offer basket money=%d kinds=%d: %v", stored.GameInfo.Money, len(stored.Inventory), err)
	}
}

func TestSmallPotionBundlesPersistAndUseOneBottle(t *testing.T) {
	catalog := reviewedPriceCatalog(t)
	for _, bundles := range []uint32{1, 2, game.MaxGameMoney / 10000} {
		t.Run(fmt.Sprint(bundles), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "potion.sqlite")
			store, err := persistence.OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			service, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			const uin = 1000001
			seed := game.DefaultPlayerProfile()
			seed.GameInfo.Money = bundles*10000 + 123
			old := game.NewPermanentItemInfo(20044, 7)
			old.ItemStatus = game.ItemStatusActive
			seed.Inventory = []game.ItemInfo{old, game.NewPermanentItemInfo(20043, 5)}
			if err := store.Save(t.Context(), uin, seed); err != nil {
				t.Fatal(err)
			}
			bought, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 20044, PaymentGameMoney, false, bundles)
			if err != nil || bought.Status != PurchaseSuccess || bought.BalanceLeft != 123 || bought.Product.Quantity != bundles*500 || bought.Product.SugarPrice != bundles*10000 || bought.Product.Name != "小体力药水[500瓶" {
				t.Fatalf("500-bottle purchase=%+v: %v", bought, err)
			}
			before, err := store.Load(t.Context(), uin)
			if err != nil {
				t.Fatal(err)
			}
			for attempt := 0; attempt < 3; attempt++ {
				rejected, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 20044, PaymentGameMoney, false, bundles)
				if err != nil || rejected.Status != PurchaseInsufficientFunds || rejected.BalanceLeft != 123 {
					t.Fatalf("repeated unaffordable basket=%+v: %v", rejected, err)
				}
				after, err := store.Load(t.Context(), uin)
				if err != nil || !reflect.DeepEqual(after, before) {
					t.Fatalf("failed basket changed durable account: %v", err)
				}
			}
			if err := store.Close(); err != nil {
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
			updated, used, err := service.ConsumePreparedItem(t.Context(), uin, 0, before, 20044)
			if err != nil || used.NumOfItem != 7+bundles*500-1 || updated.GameInfo.Money != 123 {
				t.Fatalf("one bottle consumption=%+v money=%d: %v", used, updated.GameInfo.Money, err)
			}
			counts := map[uint16]uint32{}
			for _, item := range updated.Inventory {
				counts[item.ItemID] = item.NumOfItem
			}
			if counts[20044] != 7+bundles*500-1 || counts[20043] != 5 {
				t.Fatalf("old stock/large potion changed: %v", counts)
			}
			unit, _ := catalog.Lookup(20044)
			if unit.Quantity != 500 || unit.SugarPrice != 10000 {
				t.Fatalf("purchase mutated shared catalog=%+v", unit)
			}
		})
	}
}

func TestSmallPotionInvalidTotalsDoNotPartiallyDebit(t *testing.T) {
	catalog := reviewedPriceCatalog(t)
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "limits.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin = 1000001
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = game.MaxGameMoney
	seed.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(20044, math.MaxUint32-499)}
	if err := store.Save(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	for _, bundles := range []uint32{0, 1, game.MaxGameMoney/10000 + 1, math.MaxUint16, math.MaxUint32/10000 + 1, math.MaxUint32/500 + 1, math.MaxUint32} {
		bought, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 20044, PaymentGameMoney, false, bundles)
		if err == nil && bought.Status == PurchaseSuccess {
			t.Fatalf("invalid/overflowing basket %d succeeded: %+v", bundles, bought)
		}
		after, err := store.Load(t.Context(), uin)
		if err != nil || !reflect.DeepEqual(after, before) {
			t.Fatalf("overflow basket %d changed durable account: %v", bundles, err)
		}
	}
}
