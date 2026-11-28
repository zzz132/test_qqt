package probe

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestEarnedSugarBalanceCanBeQueriedSpentAndReloaded(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	const uin uint32 = 1_000_001
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 575
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	catalog, err := shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 9020, Category: "platform", ResourceID: 9020, Name: "水晶之恋"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 9020, Category: "platform", ResourceID: 9020, Name: "水晶之恋"}},
		shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	writer, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	server := &Server{playerStore: store, shopCatalog: catalog, logWriter: io.Discard, capture: writer}
	primary := &connectionSession{UIN: uin, Profile: profile, CurrentGameID: 42, connection: serverSide}
	primary.notePacket(taskPacketForTest(t, game.TaskActionCommand, uin, 2, 2))
	notification := readChatPacket(clientSide)
	// A shop socket can outlive one round and still hold its initial snapshot.
	shop := &connectionSession{UIN: uin, Profile: profile, auxiliary: true}
	if err := server.commitCompetitiveSettlement(primary, competitiveSettlementCommit{
		Result: game.GameResultWin, MoneyReward: 50,
	}, "hall"); err != nil {
		t.Fatal(err)
	}
	if primary.Profile.GameInfo.Money != 625 {
		t.Fatalf("settled money = %d, want 625", primary.Profile.GameInfo.Money)
	}
	received := <-notification
	if received.err != nil {
		t.Fatal(received.err)
	}
	wire, err := game.InspectLocalPacket(received.packet)
	if err != nil {
		t.Fatal(err)
	}
	notice, err := game.ParseGameMoneyNotification(wire.Payload)
	if err != nil || wire.Command != game.GameMoneyNotifyCommand || notice.Money != 625 || notice.UIN != uin {
		t.Fatalf("settled money notification = %+v, %v", notice, err)
	}
	testQuerySugarBalance(t, server, shop, uin, 625)
	// A 131400-sugar purchase must report the committed 625, even when the
	// shop's cached value is the player's reported (misrendered) 49109.
	shop.Profile.GameInfo.Money = 49109
	response, outcome, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: uin, CommodityID: 9020, DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney,
	})
	if err != nil || outcome != "insufficient_game_money" || response.TicketLeft != 625 ||
		response.ResultString != "糖币不足：需要131400，当前625" {
		t.Fatalf("insufficient purchase = %+v, %s, %v", response, outcome, err)
	}
	// Use a real 200-sugar catalog item; only the new match reward makes the
	// third purchase affordable (575 + 50 - 3*200 = 25).
	catalog, err = shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 1077, Category: "platform", ResourceID: 1077, Name: "盟约书"}},
		[]itemcatalog.CommodityEntry{{CommodityID: 1077, Category: "platform", ResourceID: 1077, Name: "盟约书"}},
		shopcatalog.DefaultCommodityLimit)
	if err != nil {
		t.Fatal(err)
	}
	server.shopCatalog = catalog
	product, ok := catalog.Lookup(1077)
	if !ok || product.SugarPrice != 200 {
		t.Fatalf("test product = %+v, found=%t", product, ok)
	}
	response, outcome, err = settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: uin, CommodityID: 1077, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 3,
	})
	if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.TicketLeft != 25 {
		t.Fatalf("earned-sugar purchase = %+v, %s, %v", response, outcome, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reloaded, err := reopened.Load(ctx, uin)
	if err != nil || reloaded.GameInfo.Money != 25 {
		t.Fatalf("reloaded balance = %d, %v", reloaded.GameInfo.Money, err)
	}
	item, found, err := reopened.InventoryItem(ctx, uin, 1077)
	if err != nil || !found || item.NumOfItem != 3 {
		t.Fatalf("purchased stock = %+v, found=%t, %v", item, found, err)
	}
}

func testQuerySugarBalance(t *testing.T, server *Server, session *connectionSession, uin, want uint32) {
	t.Helper()
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, uin)
	request := testLocalRoutedPacketWithPayload(t, game.GetGameMoneyCommand, 4, 0xffff, 0, uin, payload)
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTShopType2Session: true}}
	outcome := tcpDispatchOutcome{}
	session.mu.Lock()
	server.dispatchMoneyStage(config, session, "shop", request, &outcome)
	session.mu.Unlock()
	inspection, err := game.InspectLocalPacket(outcome.response)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != game.GetGameMoneyCommand || len(inspection.Payload) != 10 ||
		binary.BigEndian.Uint32(inspection.Payload[2:6]) != want {
		t.Fatalf("queried balance command=0x%04X payload=%x, want %d", inspection.Command, inspection.Payload, want)
	}
}

func TestSugarQueryRejectsAnotherAccount(t *testing.T) {
	server := &Server{logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{}}
	session := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	payload := make([]byte, 8)
	binary.BigEndian.PutUint32(payload, 1_000_002)
	request := testLocalRoutedPacketWithPayload(t, game.GetGameMoneyCommand, 4, 0xffff, 0, 1_000_002, payload)
	outcome := tcpDispatchOutcome{}
	server.dispatchMoneyStage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}}, session, "hall", request, &outcome)
	if len(outcome.response) != 0 {
		t.Fatal("returned a balance for a request belonging to another account")
	}
}
