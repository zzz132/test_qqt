package application

import (
	"math"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestBulkPurchaseMultipliesBundlesAndRejectsWithoutPartialDebit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 5000
	const uin = 1000001
	if _, err = service.LoadOrCreate(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 20043, Category: "bomb", ResourceID: 1, Name: "测试泡泡"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 90001, Category: "bomb", ResourceID: 1, Name: "测试泡泡[5个"}}, 10)
	if err != nil {
		t.Fatal(err)
	}
	bought, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 90001, PaymentGameMoney, false, 3)
	if err != nil || bought.Status != PurchaseSuccess {
		t.Fatalf("purchase: %+v, %v", bought, err)
	}
	if bought.BalanceLeft != 2000 || bought.Product.Quantity != 15 || bought.Product.SugarPrice != 3000 {
		t.Fatalf("wrong basket totals: %+v", bought)
	}
	for _, count := range []uint32{0, 3, math.MaxUint32} {
		result, err := service.PurchaseCommodityQuantity(t.Context(), uin, catalog, 90001, PaymentGameMoney, false, count)
		if err == nil && result.Status == PurchaseSuccess {
			t.Fatalf("accepted invalid basket %d", count)
		}
		stored, err := store.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		if stored.GameInfo.Money != 2000 || len(stored.Inventory) != 1 || stored.Inventory[0].NumOfItem != 15 {
			t.Fatalf("failed basket %d changed account: %+v", count, stored)
		}
	}
	product, _ := catalog.Lookup(90001)
	if product.Quantity != 5 || product.SugarPrice != 1000 {
		t.Fatalf("shared catalog mutated: %+v", product)
	}
}
