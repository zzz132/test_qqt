package probe

import (
	"fmt"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/activities"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/protocol/game"
)

// Activity objects are authored and consumed only by the server. Neither the
// elected arbitrator nor a participant may mint them through a normal peer
// dispatch/pickup. This guard applies before the compatibility early return.
func validateActivityPeerEvent(event game.GameEvent) error {
	reject := func(id uint32) error {
		if activitySceneID(id) {
			return fmt.Errorf("activity scene item %d requires server authority", id)
		}
		return nil
	}
	switch event.Schema {
	case game.RequestGetItem, game.NotifyPlayerGetItem:
		e, err := game.ParsePlayerItemEvent(event)
		if err != nil {
			return err
		}
		return reject(e.ItemID)
	case game.NotifyDispatchItem:
		e, err := game.ParseDispatchItemEvent(event)
		if err != nil {
			return err
		}
		for _, item := range e.Items {
			if err := reject(item.ItemID); err != nil {
				return err
			}
		}
		for _, item := range e.DelayedItems {
			if err := reject(item.ItemID); err != nil {
				return err
			}
		}
	case game.NotifyNPCDropItem:
		e, err := game.ParseNPCDropItemEvent(event)
		if err != nil {
			return err
		}
		for _, item := range e.Items {
			if err := reject(item.ItemID); err != nil {
				return err
			}
		}
	case game.NotifyPlayerDieEvent:
		e, err := game.ParsePlayerDeathEvent(event)
		if err != nil {
			return err
		}
		for _, item := range e.Items {
			if err := reject(item.ItemID); err != nil {
				return err
			}
		}
	}
	return nil
}
func (s *Server) observeActivityBatch(batch game.GameplayBatch, sender uint16, roomID uint16, gameID uint32) {
	state, exists := s.worldState().Room(roomID)
	if !exists {
		return
	}
	r := s.activityRound(state.Snapshot().ActiveGameID)
	if r == nil || r.wireID() != gameID || batch.GameID != gameID {
		return
	}
	for _, entry := range batch.Entries {
		s.observeActivityPackages(r, sender, gameID, []game.GameplayDataPackage{entry.Package})
	}
}

// Called only after the transport has authenticated the sender and validated
// the entire package. TCP mirrors must update authority even with no UDP peers.
func (s *Server) observeActivityPackages(r *activityRound, sender uint16, gameID uint32, packages []game.GameplayDataPackage) {
	if r == nil || r.wireID() != gameID {
		return
	}
	for _, entry := range packages {
		if entry.GameID != gameID {
			continue
		}
		for _, m := range entry.Messages {
			if m.DataID <= 65535 {
				event := game.GameEvent{Schema: uint16(m.DataID), Body: m.Data}
				if entry.PlayerID == sender {
					s.observeActivityEvent(r, sender, event)
				} else if r.adventure != nil {
					// Native NPC proxies use the NPC ID in the package. The
					// separately authenticated sender must still be the arbitrator.
					s.observeAdventurePetEggProxy(r, sender, entry.PlayerID, event)
				}
			}
		}
	}
}

// The native item list is addressed by item ID and cell. Keep its occupants
// separate from server-issued activity items so taking one never frees both.
func (r *activityRound) reserveNativeDrop(item game.GameItem, at uint32) {
	cell := [2]byte{item.Row, item.Col}
	if r.nativeCellItems[cell] == nil {
		r.nativeCellItems[cell] = map[uint32]uint32{}
	}
	r.nativeCellItems[cell][item.ItemID] = at
	r.occupied[cell] = true
}

func (r *activityRound) canStackActivity(cell [2]byte, elapsed uint32) bool {
	native := r.nativeCellItems[cell]
	if len(native) == 0 {
		return false
	}
	for id, dispatch := range native {
		if id > 65535 || dispatch > elapsed {
			return false
		}
		kind := sceneelement.ID(id)
		if reward, ok := sceneelement.NativeReward(kind); ok {
			if reward.Kind == sceneelement.RewardCompetitiveExperience || reward.Kind == sceneelement.RewardMatchSugar {
				continue
			}
		}
		if !sceneelement.IsDeterministicCompetitivePickup(kind) {
			return false
		}
	}
	return true
}

func (r *activityRound) releaseActivityCell(cell [2]byte) {
	if len(r.nativeCellItems[cell]) != 0 {
		return
	}
	delete(r.nativeCellItems, cell)
	for key, item := range r.items {
		if key.Row == cell[0] && key.Col == cell[1] && item.ClaimedBy == 0 && !item.Destroyed {
			return
		}
	}
	delete(r.occupied, cell)
}

func (s *Server) observeActivityEvent(r *activityRound, sender uint16, event game.GameEvent) {
	if r == nil {
		return
	}
	s.observeAdventurePetEggEvent(r, sender, event)
	isAuthority := r.isArbitrator(sender)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.syncStageLocked()
	destroy := func(id uint32, row, col byte) {
		// Match the native permanent-loot predicate. Late explosion audit copies
		// must neither invalidate these drops nor free their occupied cells.
		if moneyreward.IsGroundCoin(id) || r.isPetEggItem(id) || id <= 65535 && activities.IsBuiltInMaterial(uint16(id)) {
			return
		}
		key := activitySceneKey{id, row, col}
		if item := r.items[key]; item != nil && item.ClaimedBy == 0 {
			item.Destroyed = true
		}
		cell := [2]byte{row, col}
		delete(r.nativeCellItems[cell], id)
		r.releaseActivityCell(cell)
	}
	switch event.Schema {
	case game.PlayerMoveSchema:
		e, err := game.ParsePlayerMove(event.Body)
		if err != nil || e.PlayerID != sender || r.humans[sender] == 0 {
			return
		}
		for _, entry := range e.Entries {
			if entry.PlayerID != sender {
				continue
			}
			p := entry.Move
			old, exists := r.positions[sender]
			if !exists || int32(p.TimeStamp-old.Time) > 0 || (p.TimeStamp == old.Time && int16(p.Sequence-old.Sequence) >= 0) {
				r.positions[sender] = activityPosition{X: p.CurrentPosX, Y: p.CurrentPosY, EndX: p.EndPosX, EndY: p.EndPosY, Time: p.TimeStamp, Sequence: p.Sequence, ObservedAt: time.Now()}
			}
		}
	case game.NotifyBombExplode:
		if !isAuthority {
			return
		}
		e, err := game.ParseBombExplodeEvent(event)
		if err != nil {
			return
		}
		for _, item := range e.Items {
			destroy(item.ItemID, item.Row, item.Column)
		}
	case game.NotifyItemExploded:
		if !isAuthority {
			return
		}
		e, err := game.ParseItemsExplodedEvent(event)
		if err != nil {
			return
		}
		for _, item := range e.Items {
			destroy(item.ItemID, item.Row, item.Col)
		}
	case game.NotifyDispatchItem:
		if !isAuthority {
			return
		}
		e, err := game.ParseDispatchItemEvent(event)
		if err != nil {
			return
		}
		for _, item := range e.Items {
			r.reserveNativeDrop(item, e.Time)
		}
		for _, item := range e.DelayedItems {
			r.reserveNativeDrop(game.GameItem{ItemID: item.ItemID, Row: item.Row, Col: item.Col}, item.DispatchTime)
		}
	case game.NotifyNPCDropItem:
		if !isAuthority {
			return
		}
		e, err := game.ParseNPCDropItemEvent(event)
		if err != nil {
			return
		}
		for _, item := range e.Items {
			r.reserveNativeDrop(item, 0)
		}
	case game.NotifyPlayerGetItem:
		if !isAuthority {
			return
		}
		e, err := game.ParsePlayerItemEvent(event)
		if err != nil {
			return
		}
		cell := [2]byte{byte(e.PosY / 40), byte(e.PosX / 40)}
		delete(r.nativeCellItems[cell], e.ItemID)
		r.releaseActivityCell(cell)
	}
}
