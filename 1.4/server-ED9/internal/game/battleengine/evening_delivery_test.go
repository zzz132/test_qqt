package battleengine

import (
	"qqtang/internal/game/itemdelivery"
	"testing"
)

func TestEveningEngineCombinedBudgetRetainsOverflow(t *testing.T) {
	config := testConfig()
	config.Grid = testOpenGrid(15, 13)
	config.Rules.RoundDurationMS = 240000
	for i := 0; i < 40; i++ {
		config.StagedPickups = append(config.StagedPickups, StagedPickup{Ordinal: uint32(i + 1), SceneID: 1, DueMS: 60000})
	}
	engine := mustEngine(t, config)
	engine.elapsedMS = 150000
	engine.recycledPickupSceneIDs = make([]uint32, 40)
	for i := range engine.recycledPickupSceneIDs {
		engine.recycledPickupSceneIDs[i] = 2
	}
	events := engine.dispatchRecycledPickups()
	limit := itemdelivery.OverflowPerPass(uint32(engine.seed), engine.elapsedMS)
	if len(events) != limit || len(engine.stagedPickups) != 40 || len(engine.recycledPickupSceneIDs) != 40-limit {
		t.Fatalf("dispatch=%d pending=%d", len(events), len(engine.stagedPickups))
	}
	seen := map[Cell]bool{}
	for _, p := range engine.pendingPickupDispatches {
		if seen[p.Pickup.Cell] {
			t.Fatal("overlapping targets")
		}
		seen[p.Pickup.Cell] = true
	}
	if again := engine.dispatchRecycledPickups(); len(again) != 0 {
		t.Fatal("active bird overlapped")
	}
	// Once the recycle backlog is exhausted, a later bird may use initial
	// reserves. A failed landing must restore that exact reserve, not consume it.
	engine.elapsedMS = 160000
	engine.activatePendingPickupDispatches()
	engine.recycledPickupSceneIDs = nil
	engine.elapsedMS = 180000
	stagedLimit := itemdelivery.OverflowPerPass(uint32(engine.seed), engine.elapsedMS)
	if next := engine.dispatchRecycledPickups(); len(next) != stagedLimit || len(engine.stagedPickups) != 40-stagedLimit {
		t.Fatalf("staged dispatch=%d pending=%d", len(next), len(engine.stagedPickups))
	}
	blocked := engine.pendingPickupDispatches[0]
	tile, _ := engine.grid.Cell(blocked.Pickup.Cell)
	tile.Kind = CellSolid
	engine.grid.Cells[int(blocked.Pickup.Cell.Row)*int(engine.grid.Width)+int(blocked.Pickup.Cell.Col)] = tile
	engine.elapsedMS = 190000
	engine.activatePendingPickupDispatches()
	if len(engine.stagedPickups) != 40-stagedLimit+1 {
		t.Fatal("failed staged landing lost quota")
	}
}

func TestEveningEngineJournalRequiresPositiveCreation(t *testing.T) {
	config := testConfig()
	config.DeliveryGameID = 71
	config.StagedPickups = []StagedPickup{{Ordinal: 1, SceneID: 1, DueMS: 60000}}
	engine := mustEngine(t, config)
	ledger, err := itemdelivery.NewLedger(71, 1, []itemdelivery.PendingItem{{Ordinal: 1, SceneID: 1, DueMS: 60000}})
	if err != nil {
		t.Fatal(err)
	}
	frame := itemdelivery.Receipt{Kind: itemdelivery.ReceiptRegister, GameID: 71, Epoch: 1, AuthorID: 1, Sequence: 1, Count: 1, Ordinal: 1, SceneID: 1, DueMS: 60000, SceneTimeMS: 60000, Row: 0, Col: 1}
	if err = ledger.Register(1, frame); err != nil {
		t.Fatal(err)
	}
	records, _ := ledger.RecordsAfter(0, 64)
	for _, r := range records {
		if err = engine.ApplyDeliveryReceipt(r); err != nil {
			t.Fatal(err)
		}
	}
	if len(engine.pickups) != 0 {
		t.Fatal("registration created pickup")
	}
	engine.elapsedMS = 90000
	engine.activatePendingPickupDispatches()
	if len(engine.pickups) != 0 {
		t.Fatal("timer created pickup")
	}
	frame.Kind = itemdelivery.ReceiptPrepared
	frame.Outcome = itemdelivery.LandingCreated
	frame.SceneTimeMS = 90000
	if err = ledger.Prepare(1, frame); err != nil {
		t.Fatal(err)
	}
	records, _ = ledger.RecordsAfter(engine.DeliveryCursor(), 64)
	for _, r := range records {
		if err = engine.ApplyDeliveryReceipt(r); err != nil {
			t.Fatal(err)
		}
		if err = engine.ApplyDeliveryReceipt(r); err != nil {
			t.Fatal(err)
		}
	}
	if len(engine.pickups) != 1 {
		t.Fatal("creation receipt missing/duplicated")
	}
	frame.Kind = itemdelivery.ReceiptRetire
	if err = ledger.Retire(1, frame); err != nil {
		t.Fatal(err)
	}
	records, _ = ledger.RecordsAfter(engine.DeliveryCursor(), 64)
	for _, r := range records {
		if err = engine.ApplyDeliveryReceipt(r); err != nil {
			t.Fatal(err)
		}
	}
	if engine.pickups[0].State != PickupCollected {
		t.Fatal("retirement failed")
	}
}
