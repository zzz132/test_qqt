package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/itemcatalog"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestChatTomePurchaseActivationAndIndividualIdleCredit(t *testing.T) {
	for _, tc := range []struct {
		id, price, multiplier uint32
	}{
		{4052, 6000, 2}, {4055, 10000, 3}, {4058, 15000, 5},
	} {
		t.Run(fmt.Sprint(tc.id), func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "synthetic.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			left, right := net.Pipe()
			t.Cleanup(func() { left.Close(); right.Close() })
			const uin uint32 = 1000001
			session := newChatSession(uin, 1, 1, 0, left, testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, uin))
			session.Profile.Identity = 0
			const initialMoney uint32 = 150000
			session.Profile.GameInfo.Money = initialMoney
			session.Profile.GameInfo.ExtPoint = 4_500_097_925 // No low-total progression supplement.
			session.Profile.Inventory = nil
			session.adventureStateReady.Store(true)
			if err = store.Save(t.Context(), uin, session.Profile); err != nil {
				t.Fatal(err)
			}
			server := newChatTestServer(t, map[net.Conn]*connectionSession{left: session})
			server.playerStore = store
			server.config.EnableGameplayCompatibilityMode = true
			server.config.EnableAdventureExperiencePenalties = true
			server.shopCatalog, err = shopcatalog.NewCatalog(848,
				[]itemcatalog.RegistryEntry{{ItemID: tc.id, Category: "item", ResourceID: tc.id, Name: "tome"}},
				[]itemcatalog.CommodityEntry{{CommodityID: tc.id, Category: "item", ResourceID: tc.id, Name: "tome"}}, 0)
			if err != nil {
				t.Fatal(err)
			}
			room, err := server.worldState().CreateRoomWithID(uin, session.Profile, 1, roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeChat}, roomstate.Properties{})
			if err != nil {
				t.Fatal(err)
			}
			session.setRoomID(room.RoomID)
			response, _, err := settleShopPurchaseUnderConnectionLock(t, server, session, game.ShopBuyRequest{UIN: uin, CommodityID: tc.id, DealType: game.ShopDealTypePurchase, PayType: game.ShopPayTypeGameMoney})
			if err != nil || response.ResultID != game.ShopBuyResultSuccess || response.PayMoney != tc.price || session.Profile.GameInfo.Money != initialMoney-tc.price {
				t.Fatalf("purchase price/credit: %+v %v", response, err)
			}
			now := time.Date(2026, 10, 22, 9, 0, 0, 0, time.FixedZone("Beijing", 8*60*60))
			if got, err := server.chatIdleMultiplier(session, now); err != nil || got != 1 {
				t.Fatal("owning a tome activated it without use", got, err)
			}
			payload := binary.BigEndian.AppendUint32(nil, uin)
			payload = binary.BigEndian.AppendUint32(payload, 1) // Client time cannot choose duration.
			payload = binary.BigEndian.AppendUint32(payload, tc.id)
			packet := testLocalRoutedPacketWithPayload(t, game.UseItemInRoomCommand, 3, 0xffff, session.RoomID, uin, payload)
			used := server.handleRoomInventoryItemMessageAt(session, "tome-installation", packet, now)
			if !used.handled || used.result != fmt.Sprintf("timed_card_%d_activated", tc.id) {
				t.Fatalf("use failed: %+v", used)
			}
			if got, err := server.chatIdleMultiplier(session, now); err != nil || got != tc.multiplier {
				t.Fatal("active multiplier", got, err)
			}
			before, err := store.Load(t.Context(), uin)
			if err != nil {
				t.Fatal(err)
			}
			read := readChatPackets(right, 3)
			server.grantChatIdleTick(now)
			for range 3 {
				if received := <-read; received.err != nil {
					t.Fatal(received.err)
				}
			}
			after, err := store.Load(t.Context(), uin)
			want := uint32(18) * tc.multiplier // Existing morning double on the 9-point base.
			if err != nil || after.GameInfo.Point-before.GameInfo.Point != want || after.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(want) || after.GameInfo.Money != initialMoney-tc.price {
				t.Fatalf("actual idle credit=%+v want=%d err=%v", after.GameInfo, want, err)
			}
			for _, item := range after.Inventory {
				if uint32(item.ItemID) == tc.id && item.NumOfItem != 0 {
					t.Fatal("activated tome was not consumed")
				}
			}
		})
	}
}
