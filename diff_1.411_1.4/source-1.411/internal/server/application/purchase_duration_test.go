package application

import (
	"path/filepath"
	"testing"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPurchaseCommodityUsesCatalogDurationOnlyForOnePieceCosmetic(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	equipmentCatalog, err := equipment.NewCatalog([]itemcatalog.Entry{
		{ID: 2067, RegistryCategory: "cladorn", Name: "中山装"},
		{ID: 4121, RegistryCategory: "bomb", Name: "福袋糖泡"},
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(store, equipmentCatalog)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_001
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 10_000
	if _, err := service.LoadOrCreate(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(849,
		[]itemcatalog.RegistryEntry{
			{ItemID: 2067, Category: "cladorn", ResourceID: 1, Name: "中山装"},
			{ItemID: 4121, Category: "bomb", ResourceID: 3, Name: "福袋糖泡"},
			{ItemID: 26001, Category: "food", ResourceID: 2, Name: "宠物体力药水"},
		},
		[]itemcatalog.CommodityEntry{
			{CommodityID: 2067, Category: "cladorn", ResourceID: 1, Name: "中山装[1月"},
			{CommodityID: 4121, Category: "bomb", ResourceID: 3, Name: "福袋糖泡[100个"},
			{CommodityID: 26001, Category: "food", ResourceID: 2, Name: "宠物体力药水[5个"},
		}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cosmetic, err := service.PurchaseCommodity(t.Context(), uin, catalog, 2067, PaymentGameMoney, false)
	if err != nil || cosmetic.Status != PurchaseSuccess {
		t.Fatalf("cosmetic purchase = %+v, err %v", cosmetic, err)
	}
	if len(cosmetic.Profile.Inventory) != 1 || cosmetic.Profile.Inventory[0].AvailPeriod != shopcatalog.CosmeticPurchasePeriodSeconds || cosmetic.Profile.Inventory[0].BuyTime == 0 {
		t.Fatalf("cosmetic inventory = %+v", cosmetic.Profile.Inventory)
	}
	food, err := service.PurchaseCommodity(t.Context(), uin, catalog, 26001, PaymentGameMoney, false)
	if err != nil || food.Status != PurchaseSuccess {
		t.Fatalf("food purchase = %+v, err %v", food, err)
	}
	for _, item := range food.Profile.Inventory {
		if item.ItemID == 26001 && (item.AvailPeriod != game.LocalPermanentAvailablePeriod || item.BuyTime != 0 || item.NumOfItem != 5) {
			t.Fatalf("consumable inventory = %+v", item)
		}
	}
	for repeat := 0; repeat < 2; repeat++ {
		bomb, err := service.PurchaseCommodity(t.Context(), uin, catalog, 4121, PaymentGameMoney, false)
		if err != nil || bomb.Status != PurchaseSuccess {
			t.Fatalf("consumable bubble pack %d = %+v, err %v", repeat, bomb, err)
		}
		found := false
		for _, item := range bomb.Profile.Inventory {
			if item.ItemID == 4121 {
				found = true
				if item.AvailPeriod != game.LocalPermanentAvailablePeriod || item.BuyTime != 0 || item.NumOfItem != uint32((repeat+1)*100) {
					t.Fatalf("consumable bubble pack %d inventory = %+v", repeat, item)
				}
			}
		}
		if !found {
			t.Fatalf("consumable bubble pack %d missing from inventory", repeat)
		}
	}
}

func TestVIPOneAndSevenDayOffersPurchaseDistinctUnstartedStock(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "vip.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	const uin uint32 = 1_000_001
	seed := game.DefaultPlayerProfile()
	seed.GameInfo.Money = 100_000
	if _, err := service.LoadOrCreate(t.Context(), uin, seed); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(849,
		[]itemcatalog.RegistryEntry{{ItemID: 121, Category: "card", ResourceID: 1, Name: "VIP卡"}},
		[]itemcatalog.CommodityEntry{
			{CommodityID: 121, Category: "card", ResourceID: 1, Name: "VIP卡[1日"},
			{CommodityID: 100121, Category: "card", ResourceID: 1, Name: "VIP卡[7日"},
		}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, offer := range []uint32{121, 100121, 121} {
		purchase, err := service.PurchaseCommodity(t.Context(), uin, catalog, offer, PaymentGameMoney, false)
		if err != nil || purchase.Status != PurchaseSuccess {
			t.Fatalf("VIP offer %d purchase = %+v, err=%v", offer, purchase, err)
		}
	}
	profile, err := service.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	if profile.GameInfo.Money != 30000 {
		t.Fatalf("VIP checkout balance = %d, want 30000", profile.GameInfo.Money)
	}
	stock := make(map[uint16]game.ItemInfo)
	for _, item := range profile.Inventory {
		stock[item.ItemID] = item
	}
	if len(stock) != 2 || stock[uint16(shopcatalog.VIPOneDayStockItemID)].NumOfItem != 2 || stock[uint16(shopcatalog.VIPSevenDayStockItemID)].NumOfItem != 1 {
		t.Fatalf("VIP checkout stock = %+v", stock)
	}
	for _, item := range stock {
		if item.BuyTime != 0 || item.AvailPeriod != game.LocalPermanentAvailablePeriod {
			t.Fatalf("unused VIP stock already timing: %+v", item)
		}
	}
}
