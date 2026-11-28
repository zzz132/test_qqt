package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func TestSugarContinuationConsumesQueuedPurchase(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	primary.temporaryPlayerID = 7
	primary.Profile.PlayerID = 7
	primary.Profile.SectionID = 2
	primary.setSelectedRoleID(9)
	// A navigation socket can bind immediately after the busy hall handler
	// unlocks, before that hall dispatches another packet to consume its queue.
	primary.mu.Lock()
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	primary.mu.Unlock()
	if err != nil || response.TicketLeft != 444339 {
		t.Fatalf("purchase = %+v, %v", response, err)
	}
	continuation := &connectionSession{remoteAddress: "192.0.2.10:41000"}
	if err := server.bindSessionContinuation(continuation, primary.UIN); err != nil {
		t.Fatal(err)
	}
	if got := continuation.Profile.GameInfo.Money; got != 444339 {
		t.Fatalf("continuation balance = %d, want committed 444339", got)
	}
	if continuation.Profile.PlayerID != 7 || continuation.Profile.SectionID != 2 || continuation.selectedRoleID() != 9 {
		t.Fatalf("continuation lost online identity: %+v", continuation.Profile)
	}
}

func TestSugarDelayedPurchaseCannotStaleReconnectLease(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	server.authenticationState = newAuthenticationState()
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 444339 {
		t.Fatalf("purchase = %+v, %v", response, err)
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
	server.rememberAuthenticatedSession(primary, primary.remoteAddress)
	uin := primary.UIN
	primary.liveUIN.Store(0)
	server.liveSessions = make(map[net.Conn]*connectionSession)
	// The older auxiliary transaction publishes after the primary detached.
	server.syncPrimarySessionProfile(shop, uin, oldPurchase)
	auxiliary := &connectionSession{remoteAddress: "192.0.2.10:41001"}
	if err := server.bindAuxiliaryShopConnection(auxiliary, uin); err != nil {
		t.Fatal(err)
	}
	if got := auxiliary.Profile.GameInfo.Money; got != 445339 {
		t.Fatalf("auxiliary lease balance = %d, want committed 445339", got)
	}
	continuation := &connectionSession{remoteAddress: "192.0.2.10:41000"}
	if err := server.bindSessionContinuation(continuation, uin); err != nil {
		t.Fatal(err)
	}
	if got := continuation.Profile.GameInfo.Money; got != 445339 {
		t.Fatalf("resumed balance = %d, want committed 445339", got)
	}
}

func TestSugarPromotionConsumesPurchaseAfterContinuationBound(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	continuation := &connectionSession{remoteAddress: "192.0.2.10:41000"}
	if err := server.bindSessionContinuation(continuation, primary.UIN); err != nil {
		t.Fatal(err)
	}
	connection, peer := net.Pipe()
	defer connection.Close()
	defer peer.Close()
	server.liveSessions[connection] = continuation
	// The new socket has already bound its old snapshot when the auxiliary
	// purchase completes. Promotion must consume the busy owner's invalidation.
	primary.mu.Lock()
	defer primary.mu.Unlock()
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 444339 {
		t.Fatalf("purchase = %+v, %v", response, err)
	}
	if !server.promoteSessionContinuation(primary, "departing") {
		t.Fatal("continuation was not promoted")
	}
	if continuation.Profile.GameInfo.Money != 444339 || continuation.liveUIN.Load() != shop.UIN || primary.liveUIN.Load() != 0 {
		t.Fatalf("promoted profile=%+v owner=%d previous=%d", continuation.Profile, continuation.liveUIN.Load(), primary.liveUIN.Load())
	}
}

func TestSugarReconnectRejectsUnavailableStore(t *testing.T) {
	for _, auxiliary := range []bool{false, true} {
		t.Run(map[bool]string{false: "continuation", true: "shop"}[auxiliary], func(t *testing.T) {
			server, primary, _ := sugarCacheFixture(t)
			server.authenticationState = newAuthenticationState()
			server.rememberAuthenticatedSession(primary, primary.remoteAddress)
			server.liveSessions = make(map[net.Conn]*connectionSession)
			if err := server.playerStore.Close(); err != nil {
				t.Fatal(err)
			}
			next := &connectionSession{remoteAddress: "192.0.2.10:41000"}
			var err error
			if auxiliary {
				err = server.bindAuxiliaryShopConnection(next, primary.UIN)
			} else {
				err = server.bindSessionContinuation(next, primary.UIN)
			}
			if err == nil || next.UIN != 0 || next.boundUIN.Load() != 0 || next.liveUIN.Load() != 0 {
				t.Fatalf("unavailable-store reconnect: err=%v uin=%d bound=%d live=%d", err, next.UIN, next.boundUIN.Load(), next.liveUIN.Load())
			}
		})
	}
}

func TestSugarConcurrentHammerPurchasesAndRewards(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	const rounds = 16
	errors := make(chan error, 2)
	start := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		<-start
		for range rounds {
			primary.mu.Lock()
			profile, _, err := players.ApplyCompetitiveSettlement(context.Background(), primary.UIN, primary.Profile,
				application.CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: 1000})
			if err == nil {
				primary.replaceProfile(profile)
				server.applyPendingSessionProfile(primary)
			}
			primary.mu.Unlock()
			if err != nil {
				errors <- err
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		<-start
		for range rounds {
			shop.mu.Lock()
			response, _, err := server.settleShopPurchaseLocked(shop, game.ShopBuyRequest{
				UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
				PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
			})
			shop.mu.Unlock()
			if err != nil {
				errors <- err
				return
			}
			if response.ResultID != game.ShopBuyResultSuccess || response.PayMoney != 1500 {
				errors <- fmt.Errorf("purchase result=%d price=%d", response.ResultID, response.PayMoney)
				return
			}
		}
	}()
	close(start)
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	primary.mu.Lock()
	server.applyPendingSessionProfile(primary)
	primary.mu.Unlock()
	const want = 445839 + rounds*(1000-1500)
	if primary.Profile.GameInfo.Money != want {
		t.Fatalf("concurrent hall balance = %d, want %d", primary.Profile.GameInfo.Money, want)
	}
	testQuerySugarBalance(t, server, shop, shop.UIN, want)
	stored, err := server.playerStore.Load(context.Background(), shop.UIN)
	if err != nil || stored.GameInfo.Money != want {
		t.Fatalf("concurrent durable balance = %d, %v", stored.GameInfo.Money, err)
	}
	item, found, err := server.playerStore.InventoryItem(context.Background(), shop.UIN, 9013)
	if err != nil || !found || item.NumOfItem != rounds {
		t.Fatalf("concurrent hammer stock = %+v found=%t err=%v", item, found, err)
	}
}

func TestSugarShopRefreshPublishesCurrentAbsoluteWallet(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	connection, peer := net.Pipe()
	defer connection.Close()
	defer peer.Close()
	primary.connection = connection
	server.liveSessions = map[net.Conn]*connectionSession{connection: primary}
	writer, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	server.capture = writer
	primary.notePacket(taskPacketForTest(t, game.TaskActionCommand, primary.UIN, 2, 2))
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 444339 {
		t.Fatalf("purchase = %+v, %v", response, err)
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = players.ApplyCompetitiveSettlement(context.Background(), primary.UIN, primary.Profile,
		application.CompetitiveSettlement{Result: game.GameResultWin, MoneyReward: 1000})
	if err != nil {
		t.Fatal(err)
	}
	// The profile is stale at the time the delayed purchase refresh runs.
	peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	received := readChatPacket(peer)
	server.sendPrimaryShopBalanceRefresh(primary.UIN)
	result := <-received
	if result.err != nil {
		t.Fatal(result.err)
	}
	wire, err := game.InspectLocalPacket(result.packet)
	if err != nil || wire.Command != game.PointsRefreshNotifyCommand || len(wire.Payload) < 36 ||
		binary.BigEndian.Uint32(wire.Payload[32:36]) != 445339 {
		t.Fatalf("absolute wallet refresh = %+v, %v", wire, err)
	}
}

func TestSugarRewardHammerAndDistrictRelogin(t *testing.T) {
	server, primary, shop := sugarCacheFixture(t)
	server.authenticationState = newAuthenticationState()
	if err := server.worldState().EnterLobby(primary.UIN, primary.Profile); err != nil {
		t.Fatal(err)
	}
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
	testQuerySugarBalance(t, server, shop, primary.UIN, 446839)
	response, _, err := settleShopPurchaseUnderConnectionLock(t, server, shop, game.ShopBuyRequest{
		UIN: shop.UIN, CommodityID: 9013, DealType: game.ShopDealTypePurchase,
		PayType: game.ShopPayTypeGameMoney, AgreeMixedPayment: 1,
	})
	if err != nil || response.TicketLeft != 445339 || response.PayMoney != 1500 {
		t.Fatalf("hammer after reward = %+v, %v", response, err)
	}
	uin := primary.UIN
	if err := server.logoutSession(primary, "hall"); err != nil {
		t.Fatal(err)
	}
	// This is a clean district entry using its one-time navigation grant,
	// followed by a completely fresh password-authenticated login.
	for _, fresh := range []bool{false, true} {
		if fresh {
			server.grantAccountAuth(primary.remoteAddress, uin)
		}
		next := &connectionSession{Profile: game.DefaultPlayerProfile(), remoteAddress: primary.remoteAddress}
		result := server.handleLoginRequest(next, "rejoin", next.remoteAddress, welcomeLoginRequestPacket(t, uin))
		if !result.handled || !result.keepConnection || len(result.response) == 0 {
			t.Fatalf("rejoin fresh=%t: handled=%t keep=%t bytes=%d", fresh, result.handled, result.keepConnection, len(result.response))
		}
		wire := welcomeLoginResponse(t, result.response)
		if wire.GameInfo.Money != 445339 || next.Profile.GameInfo.Money != 445339 {
			t.Fatalf("rejoin fresh=%t: wire=%d session=%d", fresh, wire.GameInfo.Money, next.Profile.GameInfo.Money)
		}
		testQuerySugarBalance(t, server, shop, uin, 445339)
		if err := server.logoutSession(next, "rejoin"); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := server.playerStore.Load(context.Background(), uin)
	if err != nil || stored.GameInfo.Money != 445339 {
		t.Fatalf("durable balance = %d, %v", stored.GameInfo.Money, err)
	}
}
