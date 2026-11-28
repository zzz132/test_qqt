package probe

import (
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestOnlineInventoryExpiryClearsIconAndPreservesRenewal(t *testing.T) {
	for _, scenario := range []string{"idle", "profile_reloaded", "renewed"} {
		t.Run(scenario, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			now := time.Now()
			const uin uint32 = 1000001
			card := game.ItemInfo{ItemID: 4055, NumOfItem: 1, BuyTime: uint32(now.Add(-time.Hour).Unix()), AvailPeriod: 60}
			profile := game.DefaultPlayerProfile()
			profile.Inventory = []game.ItemInfo{card, game.NewPermanentItemInfo(4052, 2), game.NewPermanentItemInfo(9026, 1)}
			if err = store.Save(t.Context(), uin, profile); err != nil {
				t.Fatal(err)
			}
			hall, client := net.Pipe()
			defer hall.Close()
			defer client.Close()
			client.SetReadDeadline(time.Now().Add(3 * time.Second))
			session := &connectionSession{UIN: uin, connection: hall, connectionID: "hall"}
			session.replaceProfile(profile)
			session.liveUIN.Store(uin)
			session.notePacket(testLocalRoutedPacket(t, 0x0107, 4, 0xffff, 0, uin))
			writer, err := capture.Open(filepath.Join(t.TempDir(), "capture.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			server := &Server{playerStore: store, capture: writer, logWriter: io.Discard,
				liveSessions: map[net.Conn]*connectionSession{hall: session}}
			if scenario == "profile_reloaded" {
				fresh, err := store.Load(t.Context(), uin)
				if err != nil {
					t.Fatal(err)
				}
				session.replaceProfile(fresh)
			}
			if scenario == "renewed" {
				// The durable item has been renewed; hall still holds the old expiry.
				fresh := profile
				fresh.Inventory = append([]game.ItemInfo(nil), profile.Inventory...)
				fresh.Inventory[0].BuyTime = uint32(now.Unix())
				fresh.Inventory[0].AvailPeriod = 3600
				if err = store.Save(t.Context(), uin, fresh); err != nil {
					t.Fatal(err)
				}
			}
			read := readChatPacket(client)
			server.refreshExpiredInventories(now)
			got := <-read
			if got.err != nil {
				t.Fatal(got.err)
			}
			packet, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			if packet.Command != game.PlayerItemAddNotifyCommand {
				t.Fatalf("command %x", packet.Command)
			}
			update, err := game.ParsePlayerItemAddNotification(packet.Payload)
			if err != nil {
				t.Fatal(err)
			}
			if len(update.Items) != 1 || update.Items[0].ItemID != card.ItemID {
				t.Fatalf("update %+v", update)
			}
			wantQuantity := uint32(0)
			if scenario == "renewed" {
				wantQuantity = 1
			}
			if update.Items[0].NumOfItem != wantQuantity {
				t.Fatalf("update %+v", update.Items[0])
			}
			for _, id := range []uint16{4052, 9026} {
				item, ok := inventoryItemByID(session.Profile.Inventory, id)
				if !ok || !item.ActiveAt(now) {
					t.Fatalf("permanent item %d changed", id)
				}
			}
			if scenario != "renewed" && len(session.inventoryExpiries) != 0 {
				t.Fatal("expired icon scheduled repeatedly")
			}
		})
	}
}
