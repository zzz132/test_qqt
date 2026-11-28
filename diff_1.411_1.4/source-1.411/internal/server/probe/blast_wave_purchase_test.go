package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/equipment"
	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/shopcatalog"
	"qqtang/internal/protocol/game"
)

func TestBlastWaveLegacyPurchaseIsRejectedWithoutChangingOwnership(t *testing.T) {
	server, primary, _ := committedCurrencyFixture(t)
	primary.blastWaveReady.Store(true)
	var err error
	server.equipmentCatalog, err = equipment.NewCatalog([]itemcatalog.Entry{
		{ID: 34008, RegistryCategory: "blastwave"}, {ID: 34009, RegistryCategory: "blastwave"},
	})
	if err != nil {
		t.Fatal(err)
	}
	server.playerService = nil // Recreate this fixture's service with the blast slot catalog.
	server.shopCatalog, err = shopcatalog.NewCatalog(848,
		[]itemcatalog.RegistryEntry{{ItemID: 34008, Category: "blastwave", ResourceID: 1}, {ItemID: 34009, Category: "blastwave", ResourceID: 2}},
		[]itemcatalog.CommodityEntry{{CommodityID: 34008, Category: "blastwave", ResourceID: 1}, {CommodityID: 34009, Category: "blastwave", ResourceID: 2}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	shop := &connectionSession{UIN: primary.UIN, Profile: primary.Profile, auxiliary: true}
	// Preserve an existing timed purchase and its wearer while rejecting both
	// legacy offers, including renewal of an already owned color.
	players, _ := server.players()
	if _, err := players.UpdateProfile(t.Context(), primary.UIN, func(profile *game.PlayerProfile) error {
		item := game.NewPermanentItemInfo(34008, 1)
		item.BuyTime, item.AvailPeriod = uint32(time.Now().Unix()), 15552000
		profile.Inventory = append(profile.Inventory, item)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := server.playerStore.ApplyEquipmentChanges(t.Context(), primary.UIN, []equipment.Change{
		{RoleID: 7, Slot: equipment.SlotBlastWave, ItemID: 34008, Equipped: true},
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := server.playerStore.Load(t.Context(), primary.UIN)
	wornBefore, _ := server.playerStore.LoadEquipment(t.Context(), primary.UIN)
	for _, itemID := range []uint32{34008, 34009} {
		payload := make([]byte, 26)
		binary.BigEndian.PutUint32(payload, primary.UIN)
		binary.BigEndian.PutUint32(payload[8:], itemID)
		binary.BigEndian.PutUint16(payload[12:], uint16(game.ShopDealTypePurchase))
		binary.BigEndian.PutUint16(payload[14:], uint16(game.ShopPayTypeGameMoney))
		binary.BigEndian.PutUint32(payload[20:], 848)
		packet := testLocalRoutedPacketWithPayload(t, game.ShopBuyCommand, 2, 0xffff, 0, primary.UIN, payload)
		shop.mu.Lock()
		response, outcome, handled := server.handleShopType2SessionMessage(shop, "blast-purchase-test", packet)
		shop.mu.Unlock()
		if !handled || len(response) == 0 || outcome != "qqt_shop_purchase_unknown_commodity" {
			t.Fatalf("purchase %d: %s, handled=%t", itemID, outcome, handled)
		}
		wire, err := game.InspectLocalPacket(response)
		if err != nil || len(wire.Payload) < 148 || binary.BigEndian.Uint16(wire.Payload) != uint16(game.ShopBuyResultFailed) {
			t.Fatalf("purchase failure response: %v %x", err, wire.Payload)
		}
		profile, err := server.playerStore.Load(t.Context(), primary.UIN)
		if err != nil {
			t.Fatal(err)
		}
		worn, err := server.playerStore.LoadEquipment(t.Context(), primary.UIN)
		if err != nil || !reflect.DeepEqual(worn, wornBefore) || !reflect.DeepEqual(profile, before) {
			t.Fatalf("rejected purchase changed balance, expiry, inventory or wearer: %v", err)
		}
	}
}

func TestBlastWavePurchaseSnapshotUsesLatestInventoryAndClientCapability(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(fmt.Sprint(ready), func(t *testing.T) {
			server, primary, peer := committedCurrencyFixture(t)
			primary.blastWaveReady.Store(ready)
			players, _ := server.players()
			blue := game.NewPermanentItemInfo(34008, 1)
			pink := game.NewPermanentItemInfo(34009, 1)
			if _, err := players.UpdateProfile(t.Context(), primary.UIN, func(profile *game.PlayerProfile) error {
				profile.Inventory = []game.ItemInfo{blue, pink}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			// The requested item predates the second purchase. The push must
			// publish both currently owned colors, not the old purchase snapshot.
			server.sendPrimaryInventoryItemRefresh(primary.UIN, 34008, blue)
			read := <-readChatPacket(peer)
			if read.err != nil {
				t.Fatal(read.err)
			}
			if ready {
				read = <-readChatPacket(peer)
				wire, err := game.InspectLocalPacket(read.packet)
				if read.err != nil || err != nil || !bytes.Contains(wire.Payload, []byte("|0|0|3|ok|0|0")) {
					t.Fatalf("stale purchase snapshot: %v %v %x", read.err, err, wire.Payload)
				}
			}
			// Neither old clients nor ordinary inventory refreshes get an
			// unsolicited extension record. A following item packet is next.
			server.sendPrimaryInventoryItemRefresh(primary.UIN, 0, pink)
			read = <-readChatPacket(peer)
			wire, err := game.InspectLocalPacket(read.packet)
			if read.err != nil || err != nil || wire.Command != game.PlayerItemAddNotifyCommand {
				t.Fatalf("unexpected private record: %v %v", read.err, err)
			}
		})
	}
}
