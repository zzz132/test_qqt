package probe

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
	"qqtang/internal/server/persistence"
)

func sugarCacheFixture(t *testing.T) (*Server, *connectionSession, *connectionSession) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const uin = uint32(1_000_001)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 445839
	if err := store.Save(context.Background(), uin, profile); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 9013, Category: "platform", ResourceID: 9013, Name: "金锤"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 9013, Category: "platform", ResourceID: 9013, Name: "金锤"}},
		shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	primaryConnection, peer := net.Pipe()
	t.Cleanup(func() { primaryConnection.Close(); peer.Close() })
	primary := &connectionSession{UIN: uin, Profile: profile, remoteAddress: "192.0.2.10:40000"}
	primary.liveUIN.Store(uin)
	shop := &connectionSession{UIN: uin, Profile: profile, auxiliary: true, remoteAddress: "192.0.2.10:40001"}
	server := &Server{playerStore: store, shopCatalog: catalog, logWriter: io.Discard,
		liveSessions: map[net.Conn]*connectionSession{primaryConnection: primary}}
	return server, primary, shop
}

func TestSugarQueuedPurchaseDoesNotReplaceLaterReward(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	// An auxiliary purchase finishes while the hall actor is still handling
	// its current request. Its profile handoff must wait for that actor.
	primary.mu.Lock()
	response, outcome, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 444339 || outcome != "success_item_9013_money_444339" {
		primary.mu.Unlock()
		t.Fatalf("hammer purchase = %+v, %s, %v", response, outcome, err)
	}
	if primary.pendingProfile.Load() == nil {
		primary.mu.Unlock()
		t.Fatal("expected a queued profile while the primary actor is busy")
	}
	players, err := server.players()
	if err != nil {
		primary.mu.Unlock()
		t.Fatal(err)
	}
	updated, _, err := players.ApplyCompetitiveSettlement(context.Background(), primary.UIN, primary.Profile,
		application.CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: 20000})
	if err != nil {
		primary.mu.Unlock()
		t.Fatal(err)
	}
	primary.replaceProfile(updated)
	server.applyPendingSessionProfile(primary)
	primary.mu.Unlock()
	if primary.Profile.GameInfo.Money != 464339 {
		t.Fatalf("hall balance after queued purchase/reward = %d, want committed 464339", primary.Profile.GameInfo.Money)
	}
	testQuerySugarBalance(t, server, shop, shop.UIN, 464339)
}

func TestSugarDelayedAuxiliarySnapshotDoesNotRollBackHall(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 444339 {
		t.Fatalf("hammer purchase = %+v, %v", response, err)
	}
	oldPurchase := clonePlayerProfile(shop.Profile)
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	latest, _, err := players.ApplyCompetitiveSettlement(context.Background(), primary.UIN, primary.Profile,
		application.CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: 1000})
	if err != nil {
		t.Fatal(err)
	}
	primary.replaceProfile(latest)
	// A previously committed operation can publish after a newer operation;
	// publication order is not the database's account-transaction order.
	server.syncPrimarySessionProfile(shop, shop.UIN, oldPurchase)
	if primary.Profile.GameInfo.Money != 445339 {
		t.Fatalf("hall balance after delayed auxiliary handoff = %d, want committed 445339", primary.Profile.GameInfo.Money)
	}
	testQuerySugarBalance(t, server, shop, shop.UIN, 445339)
}
