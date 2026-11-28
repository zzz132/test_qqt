package battleengine

import "qqtang/internal/game/itemdelivery"

const (
	nativePickupDispatchIntervalMS uint32 = 30_000
	nativePickupBirdStartX         int32  = 800
	nativePickupBirdSpeedXPerMS    int32  = 1 // represented as 1/5 protocol-clock pixel per ms
	nativePickupBirdSpeedDivisor   int32  = 5
	// The native movement parameter controls only the client's presentation and
	// is not a peer-to-peer synchronization delay. Keep the AI observation guard
	// explicit and small; authority-result consumption is reconciled separately.
	nativePickupVisibilityDelayMS uint32 = 300
	nativePickupDispatchColumns          = 15
)

type pickupDispatchSource uint8

const (
	pickupDispatchSimulated pickupDispatchSource = iota
	pickupDispatchVerified
)

// pendingPickupDispatch retains either a local simulation target or a verified
// legacy 0x0FAE target until its presentation completes. Source determines who
// owns the outcome and quota; the engine-wide authority flag cannot infer it.
// Client FUN_005e24ef starts the bird at x=800;
// FUN_005e259d creates the object only when the bird enters its target column,
// The created object remains in native state 3 while its presentation runs.
// Neither live AI nor training observes the authenticated target until the
// explicit visibility delay has elapsed.
type pendingPickupDispatch struct {
	Pickup       Pickup
	ActivateAtMS uint32
	Staged       *StagedPickup
	Source       pickupDispatchSource
}

// StagedPickup retains an unoffered member of GAME_BEGIN.Items. Ordinals refer
// to its canonical native expansion, independently of repeated scene/due pairs.
type StagedPickup struct{ Ordinal, SceneID, DueMS uint32 }

func (engine *Engine) cancelPendingPickupDelivery() {
	engine.stagedPickups = nil
	engine.pendingPickupDispatches = nil
	engine.recycledPickupSceneIDs = nil
}

func nativePickupDispatchDelayMS(col int16) uint32 {
	// The updater notices a target column c after crossing x=(c+1)*40 from
	// x=800 at 0.2 px per scene-clock millisecond. FUN_005e259d first multiplies
	// its millisecond delta by 5, then multiplies by Client.exe float32 0.04 at
	// VA 0x007a1e08. All terms are integral multiples of 200 ms for 40-pixel
	// columns.
	distance := nativePickupBirdStartX - int32(col+1)*CellSizePixels
	if distance < 0 {
		distance = 0
	}
	flightMS := uint32(distance * nativePickupBirdSpeedDivisor / nativePickupBirdSpeedXPerMS)
	return saturatingAdd(flightMS, nativePickupVisibilityDelayMS)
}

func (engine *Engine) schedulePickupDispatch(dispatchTime uint32, pickup Pickup, source pickupDispatchSource) {
	if engine.delivery != nil {
		return
	} // an offer is not a creation receipt
	engine.retirePendingPickupDispatchesAtCell(pickup.Cell)
	// A correctly mirrored target cell was already cleared by the preceding
	// destruction. Retiring any stale local object now prevents the AI from
	// contacting a scene lifetime which the authority no longer has while the
	// replacement is still flying.
	engine.retirePickupsAtCell(pickup.Cell)
	engine.retireFieldObjectsAtCell(pickup.Cell)
	pickup.State = PickupAvailable
	engine.pendingPickupDispatches = append(engine.pendingPickupDispatches, pendingPickupDispatch{
		Pickup: pickup, ActivateAtMS: saturatingAdd(dispatchTime, nativePickupDispatchDelayMS(pickup.Cell.Col)),
		Source: source,
	})
}

func (engine *Engine) activatePendingPickupDispatches() {
	if engine == nil || len(engine.pendingPickupDispatches) == 0 {
		return
	}
	kept := engine.pendingPickupDispatches[:0]
	for _, pending := range engine.pendingPickupDispatches {
		if pending.ActivateAtMS > engine.elapsedMS {
			kept = append(kept, pending)
			continue
		}
		// Only autonomous simulation predicts an obstruction and returns its own
		// quota. Verified legacy dispatches retain their original mirror semantics
		// even when NativeOutcomeAuthority is false (for example in a replay).
		// QDL rounds bypass this queue and consume explicit Committed receipts.
		if pending.Source == pickupDispatchSimulated && !engine.rules.NativeOutcomeAuthority && !engine.pickupLandingCellFree(pending.Pickup.Cell) {
			if pending.Staged != nil {
				engine.stagedPickups = append(engine.stagedPickups, *pending.Staged)
			} else {
				engine.recycledPickupSceneIDs = append(engine.recycledPickupSceneIDs, pending.Pickup.SceneID)
			}
			continue
		}
		if nativeFieldSceneID(pending.Pickup.SceneID) {
			engine.installAuthoritativeFieldObject(uint8(pending.Pickup.SceneID), pending.Pickup.Cell)
			continue
		}
		engine.retireFieldObjectsAtCell(pending.Pickup.Cell)
		engine.installAuthoritativePickup(pending.Pickup)
	}
	engine.pendingPickupDispatches = kept
}

func (engine *Engine) retirePendingPickupDispatchesAtCell(cell Cell) {
	if engine == nil || len(engine.pendingPickupDispatches) == 0 {
		return
	}
	kept := engine.pendingPickupDispatches[:0]
	for _, pending := range engine.pendingPickupDispatches {
		if pending.Pickup.Cell != cell {
			kept = append(kept, pending)
		} else if pending.Source == pickupDispatchSimulated && !engine.rules.NativeOutcomeAuthority {
			// A simulation-side obstruction/destruction before creation must
			// retain the unoffered quota; it is not a confirmed landing.
			if pending.Staged != nil {
				engine.stagedPickups = append(engine.stagedPickups, *pending.Staged)
			} else {
				engine.recycledPickupSceneIDs = append(engine.recycledPickupSceneIDs, pending.Pickup.SceneID)
			}
		}
	}
	engine.pendingPickupDispatches = kept
}

// destroyBlastObjectsAtCell mirrors the ordinary-rule portion of the native
// 0x0FBF producer. An already visible collectible is removed and queued for
// the client's bird/dispatcher. A pickup revealed from the wall by this same
// blast is intentionally processed later and therefore survives this flame.
// Placed field objects are destructible but their consumed action is not
// returned to the collectible queue.
func (engine *Engine) destroyBlastObjectsAtCell(cell Cell, ownerID uint16, bombID uint32) []Event {
	if engine == nil {
		return nil
	}
	events := []Event{}
	for index := range engine.pickups {
		pickup := &engine.pickups[index]
		if pickup.Cell != cell || pickup.State != PickupAvailable {
			continue
		}
		pickup.State = PickupCollected
		if !engine.rules.NativeOutcomeAuthority {
			engine.recycledPickupSceneIDs = append(engine.recycledPickupSceneIDs, pickup.SceneID)
		}
		events = append(events, Event{
			Kind: EventPickupDestroyed, TimeMS: engine.elapsedMS, PlayerID: ownerID,
			BombID: bombID, Cell: cell, SceneID: pickup.SceneID,
		})
	}
	engine.retireFieldObjectsAtCell(cell)
	return events
}

// dispatchRecycledPickups is the offline counterpart of the bounded native
// producer: every 30 seconds, recycle first and fill the remaining 1..2 budget
// from staged items. Only emitted sources are removed. Its deterministic seed
// is the simulation seed; live mirrors never run this producer and instead
// install the authenticated server journal.
func (engine *Engine) dispatchRecycledPickups() []Event {
	if engine == nil || engine.delivery != nil || engine.rules.NativeOutcomeAuthority ||
		(len(engine.recycledPickupSceneIDs) == 0 && len(engine.stagedPickups) == 0) || len(engine.pendingPickupDispatches) != 0 {
		return nil
	}
	if engine.elapsedMS-engine.lastPickupDispatchMS < nativePickupDispatchIntervalMS {
		return nil
	}
	limit := itemdelivery.OverflowPerPass(uint32(engine.seed), engine.elapsedMS)
	count := len(engine.recycledPickupSceneIDs)
	if count > limit {
		count = limit
	}
	due := 0
	for _, item := range engine.stagedPickups {
		if item.DueMS <= engine.elapsedMS {
			due++
		}
	}
	if due > limit-count {
		due = limit - count
	}
	cells := engine.nativeWholeMapDropCells(count + due)
	if len(cells) < count {
		count = len(cells)
	}
	events := make([]Event, 0, count)
	for index := 0; index < count; index++ {
		pickup := Pickup{SceneID: engine.recycledPickupSceneIDs[index], Cell: cells[index], State: PickupAvailable}
		engine.schedulePickupDispatch(engine.elapsedMS, pickup, pickupDispatchSimulated)
		events = append(events, Event{
			Kind: EventPickupDispatched, TimeMS: engine.elapsedMS,
			Cell: pickup.Cell, Position: PositionAtCellCenter(pickup.Cell), SceneID: pickup.SceneID,
		})
	}
	engine.recycledPickupSceneIDs = append([]uint32(nil), engine.recycledPickupSceneIDs[count:]...)
	kept := engine.stagedPickups[:0]
	for _, item := range engine.stagedPickups {
		if due == 0 || count == len(cells) || item.DueMS > engine.elapsedMS {
			kept = append(kept, item)
			continue
		}
		pickup := Pickup{SceneID: item.SceneID, Cell: cells[count], State: PickupAvailable}
		engine.schedulePickupDispatch(engine.elapsedMS, pickup, pickupDispatchSimulated)
		copy := item
		engine.pendingPickupDispatches[len(engine.pendingPickupDispatches)-1].Staged = &copy
		events = append(events, Event{Kind: EventPickupDispatched, TimeMS: engine.elapsedMS, Cell: pickup.Cell, Position: PositionAtCellCenter(pickup.Cell), SceneID: item.SceneID})
		count++
		due--
	}
	engine.stagedPickups = kept
	if len(events) != 0 {
		engine.lastPickupDispatchMS = engine.elapsedMS
	}
	return events
}

func (engine *Engine) pickupLandingCellFree(cell Cell) bool {
	tile, inside := engine.grid.Cell(cell)
	if !inside || tile.Kind != CellOpen || tile.MapElementOccupied || engine.bombAt(cell) >= 0 {
		return false
	}
	// Landing is not another death-drop selection. An actor may enter the cell
	// while the bird flies; field-object installation records its leave-only
	// PassableBy state. Real scene objects still obstruct a simulated landing.
	for _, pickup := range engine.pickups {
		if pickup.State != PickupCollected && pickup.Cell == cell {
			return false
		}
	}
	for _, object := range engine.fieldObjects {
		if object.Cell == cell {
			return false
		}
	}
	return true
}

func (engine *Engine) nativeWholeMapDropCells(count int) []Cell {
	if count <= 0 {
		return nil
	}
	candidates := make([]Cell, 0, int(engine.grid.Width)*int(engine.grid.Height))
	for row := int16(0); row < int16(engine.grid.Height); row++ {
		for col := int16(0); col < int16(engine.grid.Width); col++ {
			cell := Cell{Row: row, Col: col}
			tile, _ := engine.grid.Cell(cell)
			reserved := false
			// Reservations constrain future selection, not the landing of the
			// target which owns that reservation. Keep this separate from the
			// physical-obstacle check in pickupLandingCellFree.
			for _, pending := range engine.pendingPickupDispatches {
				if pending.Pickup.Cell == cell {
					reserved = true
					break
				}
			}
			if tile.Kind != CellOpen || tile.MapElementOccupied || engine.bombAt(cell) >= 0 || engine.deathDropCellOccupied(cell) || reserved {
				continue
			}
			candidates = append(candidates, cell)
		}
	}
	for len(candidates) > count {
		remove := int(engine.nextSimulationRandom() % uint64(len(candidates)))
		copy(candidates[remove:], candidates[remove+1:])
		candidates = candidates[:len(candidates)-1]
	}
	return candidates
}
