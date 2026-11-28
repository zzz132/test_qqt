package probe

import (
	"qqtang/internal/protocol/game"
	"testing"
)

func TestCommittedInventoryRefreshReplacesDelayedSnapshots(t *testing.T) {
	server, session, peer := committedCurrencyFixture(t)
	players, _ := server.players()
	oldHorn := game.NewPermanentItemInfo(game.SmallBugleItemID, 20)
	egg := game.NewPermanentItemInfo(20043, 4)
	equipment := game.NewPermanentItemInfo(2361, 1)
	equipment.ItemStatus = game.ItemStatusCollected
	for _, quantity := range []uint32{23, 22, 0} {
		_, err := players.UpdateProfile(t.Context(), session.UIN, func(p *game.PlayerProfile) error {
			p.Inventory = []game.ItemInfo{egg, equipment}
			if quantity != 0 {
				p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(game.SmallBugleItemID, quantity))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		// The requested refresh was queued before the purchase/use/removal.
		server.sendPrimaryInventoryItemsRefresh(session.UIN, 0, []game.ItemInfo{oldHorn, game.NewPermanentItemInfo(20043, 1), game.NewPermanentItemInfo(2361, 99), oldHorn})
		read := <-readChatPacket(peer)
		if read.err != nil {
			t.Fatal(read.err)
		}
		packet, err := game.InspectLocalPacket(read.packet)
		if err != nil {
			t.Fatal(err)
		}
		notice, err := game.ParsePlayerItemAddNotification(packet.Payload)
		if err != nil {
			t.Fatal(err)
		}
		if len(notice.Items) != 3 || notice.Items[0].NumOfItem != quantity || notice.Items[1] != egg || notice.Items[2] != equipment {
			t.Fatalf("stale quantities or metadata: %+v", notice.Items)
		}
	}
}
