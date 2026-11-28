package probe

import (
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/protocol/game"
	"testing"
)

func TestPeriodicBirdBootstrapCountsWallAndReserve(t *testing.T) {
	begin := game.GameBeginData{GameID: 88, MapID: 1, ItemSeed: 123, ArbitratorPlayerID: 1, ServerBirdTransformMask: (1 << 3) | (1 << 6), NewItems: []game.GameItemType{{ItemID: 104, Quantity: 2}, {ItemID: 107, Quantity: 1}, {ItemID: 1, Quantity: 15}}, Items: []game.GameItemType{{ItemID: 104, Quantity: 1}}}
	s := &Server{}
	if err := s.initializeWorkbookDelivery(begin); err != nil {
		t.Fatal(err)
	}
	records, e := s.workbookDelivery(88).ledger.RecordsAfter(0, 10)
	if e != nil {
		t.Fatal(e)
	}
	if len(records) != 2 || records[1].Kind != itemdelivery.ReceiptSupply || records[1].Count != 4 || records[1].DueMS != 30000 || records[1].SceneID != begin.ServerBirdTransformMask {
		t.Fatal(records)
	}
	// Maps without an authenticated kind pool get no periodic transform policy.
	begin.GameID = 89
	begin.MapID = 701
	begin.ServerBirdTransformMask = 0
	if err := s.initializeWorkbookDelivery(begin); err != nil {
		t.Fatal(err)
	}
	records, e = s.workbookDelivery(89).ledger.RecordsAfter(0, 10)
	if e != nil || len(records) != 1 {
		t.Fatal(records, e)
	}
}
