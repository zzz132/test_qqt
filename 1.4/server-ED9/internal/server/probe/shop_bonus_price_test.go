package probe

import (
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestShopBonusPriceReplyMatchesActualDebit(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "shop-bonus.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 5500
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级", Description: "增加所获得的糖币6%"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 27001, Category: "skill", ResourceID: 1, Name: "糖币加加1级"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, shopCatalog: catalog}
	session := &connectionSession{UIN: uin, Profile: profile}
	request := game.ShopBuyRequest{UIN: uin, CommodityID: 27001, DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney}
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, session, request)
	if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.PayMoney != 5000 || response.TicketLeft != 500 || session.Profile.GameInfo.Money != 500 {
		t.Fatalf("price/balance response = %+v session=%d error=%v", response, session.Profile.GameInfo.Money, err)
	}
	response, _, err = settleShopPurchaseUnderConnectionLock(t, server, session, request)
	if err != nil || response.ResultString != "糖币不足：需要5000，当前500" || response.TicketLeft != 500 {
		t.Fatalf("insufficient response = %+v error=%v", response, err)
	}
	persisted, err := store.Load(t.Context(), uin)
	if err != nil || persisted.GameInfo.Money != 500 || len(persisted.Inventory) != 1 || persisted.Inventory[0].NumOfItem != 1 {
		t.Fatalf("persisted debit/stock = %+v error=%v", persisted, err)
	}
}

func TestShopSingleFeatherDebitsOneThousandAndStacksAcrossPurchases(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "shop-feathers.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin uint32 = 1000001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 2500
	profile.Inventory = nil
	if err = store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 473, Category: "item", ResourceID: 473, Name: "精灵之羽"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 473, Category: "item", ResourceID: 473, Name: "精灵之羽"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, shopCatalog: catalog}
	session := &connectionSession{UIN: uin, Profile: profile}
	request := game.ShopBuyRequest{UIN: uin, CommodityID: 473, DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney}
	for purchase := uint32(1); purchase <= 2; purchase++ {
		response, _, err := settleShopPurchaseUnderConnectionLock(t, server, session, request)
		if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.PayMoney != 1000 || response.TicketLeft != 2500-purchase*1000 {
			t.Fatalf("purchase %d response=%+v err=%v", purchase, response, err)
		}
		persisted, err := store.Load(t.Context(), uin)
		item, found := inventoryItemByID(persisted.Inventory, 473)
		if err != nil || !found || item.NumOfItem != purchase || persisted.GameInfo.Money != 2500-purchase*1000 {
			t.Fatalf("purchase %d stock=%+v money=%d err=%v", purchase, item, persisted.GameInfo.Money, err)
		}
	}
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, session, request)
	if err != nil || response.ResultID == game.ShopBuyResultSuccess || response.TicketLeft != 500 {
		t.Fatalf("insufficient purchase=%+v err=%v", response, err)
	}
	persisted, err := store.Load(t.Context(), uin)
	item, found := inventoryItemByID(persisted.Inventory, 473)
	if err != nil || !found || item.NumOfItem != 2 || persisted.GameInfo.Money != 500 {
		t.Fatalf("failed purchase changed account: stock=%+v money=%d err=%v", item, persisted.GameInfo.Money, err)
	}
}
