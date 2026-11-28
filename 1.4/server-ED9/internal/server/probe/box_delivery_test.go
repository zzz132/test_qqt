package probe

import (
	"testing"

	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/protocol/game"
)

func TestBoxDeliveryBootstrapUsesSameBeginSchedule(t *testing.T) {
	begin := game.GameBeginData{GameID: 88, MapID: 1401, ItemSeed: 0x89abcdef, ArbitratorPlayerID: 1,
		Items: []game.GameItemType{{ItemID: 1, Quantity: 8}, {ItemID: 2, Quantity: 9}, {ItemID: 23, Quantity: 6}, {ItemID: 25, Quantity: 7}, {ItemID: 27, Quantity: 5}, {ItemID: 115, Quantity: 4}}}
	s := &Server{}
	if err := s.initializeWorkbookDelivery(begin); err != nil {
		t.Fatal(err)
	}
	// This test checks each original ordinal independently. A live round
	// cannot send all of them at the same timestamp under the 30s cadence.
	var scenes []uint32
	for _, item := range begin.Items {
		for n := int16(0); n < item.Quantity; n++ {
			scenes = append(scenes, item.ItemID)
		}
	}
	for i, item := range itemdelivery.ExpandBoxPending(begin.ItemSeed, scenes) {
		if err := s.initializeWorkbookDelivery(begin); err != nil {
			t.Fatal(err)
		}
		l := s.workbookDelivery(88).ledger
		r := itemdelivery.Receipt{Kind: itemdelivery.ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: uint32(i + 1), Count: 1, Ordinal: uint16(item.Ordinal), SceneID: item.SceneID, DueMS: item.DueMS, SceneTimeMS: 230000, Row: 1, Col: 1}
		if err := l.Register(1, r); err != nil {
			t.Fatal("server/client schedule mismatch", item, err)
		}
		r.Kind = itemdelivery.ReceiptPrepared
		r.Outcome = itemdelivery.LandingCreated
		if err := l.Prepare(1, r); err != nil {
			t.Fatal(err)
		}
		r.Kind = itemdelivery.ReceiptRetire
		if err := l.Retire(1, r); err != nil {
			t.Fatal(err)
		}
	}
}
