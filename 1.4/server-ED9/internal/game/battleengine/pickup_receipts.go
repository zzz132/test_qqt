package battleengine

import (
	"fmt"

	"qqtang/internal/game/itemdelivery"
)

// Pickup slots are append-only for a round. Field objects already have an ID.
// Retirement uses those identities; neither a cell nor a timestamp can name a
// replacement object occupying the same location later.
type deliveryObject struct {
	pickupIndex int
	fieldID     uint32
}

func (engine *Engine) DeliveryCursor() uint32 {
	if engine == nil || engine.delivery == nil {
		return 0
	}
	return engine.delivery.Cursor()
}

func (engine *Engine) ApplyDeliveryReceipt(frame itemdelivery.Receipt) error {
	if engine == nil || engine.delivery == nil {
		return fmt.Errorf("engine round has no delivery receipt journal")
	}
	if frame.Kind == itemdelivery.ReceiptTarget || frame.Kind == itemdelivery.ReceiptCommitted || frame.Kind == itemdelivery.ReceiptRetired {
		if _, inside := engine.grid.Cell(Cell{Row: int16(frame.Row), Col: int16(frame.Col)}); !inside {
			return fmt.Errorf("delivery target is outside engine grid")
		}
	}
	applied, err := engine.delivery.Accept(frame)
	for _, record := range applied {
		if record.Kind == itemdelivery.ReceiptClosed {
			engine.cancelPendingPickupDelivery()
			continue
		}
		if engine.outcome.Ended {
			continue
		}
		if record.Kind == itemdelivery.ReceiptAccepted {
			for _, target := range engine.delivery.Targets(record.BatchKey()) {
				if target.Ordinal == 0 {
					continue
				}
				kept := engine.stagedPickups[:0]
				for _, staged := range engine.stagedPickups {
					if staged.Ordinal != uint32(target.Ordinal) {
						kept = append(kept, staged)
					}
				}
				engine.stagedPickups = kept
			}
			continue
		}
		if record.Kind == itemdelivery.ReceiptRetired {
			if object, exists := engine.deliveryObjects[record.TargetKey()]; exists {
				if object.fieldID != 0 {
					kept := engine.fieldObjects[:0]
					for _, field := range engine.fieldObjects {
						if field.ID != object.fieldID {
							kept = append(kept, field)
						}
					}
					engine.fieldObjects = kept
				} else if object.pickupIndex >= 0 && object.pickupIndex < len(engine.pickups) {
					engine.pickups[object.pickupIndex].State = PickupCollected
				}
				delete(engine.deliveryObjects, record.TargetKey())
			}
			continue
		}
		if record.Kind != itemdelivery.ReceiptCommitted {
			continue
		}
		if record.Outcome == itemdelivery.LandingReturned {
			if record.Ordinal != 0 {
				engine.stagedPickups = append(engine.stagedPickups, StagedPickup{Ordinal: uint32(record.Ordinal), SceneID: record.SceneID, DueMS: record.DueMS})
			}
			continue
		}
		cell := Cell{Row: int16(record.Row), Col: int16(record.Col)}
		// Committed/Created is an authenticated outcome, not a placement plan.
		// Replica already checked round, batch, slot, ordinal and cursor. Local
		// actor positions or stale mirror objects must not veto this fact or
		// return its quota; Retired removes this exact object lifetime later.
		pickup := Pickup{SceneID: record.SceneID, Cell: cell, State: PickupAvailable}
		if nativeFieldSceneID(record.SceneID) {
			objectID := engine.nextFieldObjectID
			engine.installAuthoritativeFieldObject(uint8(record.SceneID), cell)
			engine.deliveryObjects[record.TargetKey()] = deliveryObject{pickupIndex: -1, fieldID: objectID}
		} else {
			engine.retireFieldObjectsAtCell(cell)
			engine.retirePickupsAtCell(cell)
			engine.deliveryObjects[record.TargetKey()] = deliveryObject{pickupIndex: len(engine.pickups)}
			engine.pickups = append(engine.pickups, pickup)
		}
	}
	return err
}

func (runtime *Runtime) AcceptDeliveryReceipt(frame itemdelivery.Receipt) error {
	if runtime == nil || runtime.engine == nil {
		return fmt.Errorf("battle runtime is nil")
	}
	return runtime.engine.ApplyDeliveryReceipt(frame)
}

func (runtime *Runtime) DeliveryCursor() uint32 {
	if runtime == nil || runtime.engine == nil {
		return 0
	}
	return runtime.engine.DeliveryCursor()
}
