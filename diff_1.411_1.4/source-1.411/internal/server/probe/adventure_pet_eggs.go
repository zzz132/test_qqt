package probe

import (
	"fmt"

	"qqtang/internal/game/petegg"
	"qqtang/internal/protocol/game"
)

func (s *Server) adventurePetEggPrefix(gameID uint32, template []byte) []byte {
	r := s.activityRound(gameID)
	if r == nil || !r.adventurePetEggs {
		return nil
	}
	packet, _ := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_EGGS|%d", r.wireID()))
	return packet
}

// Managed native cards may only be removed through the authenticated
// activity pickup. The native object is visible, but a peer FAD cannot award it.
func validateManagedPetPickup(r *activityRound, event game.GameEvent) error {
	if event.Schema != game.RequestGetItem && event.Schema != game.NotifyPlayerGetItem {
		return nil
	}
	item, err := game.ParsePlayerItemEvent(event)
	if err != nil {
		return err
	}
	if item.ItemID == petegg.SceneID || r != nil && r.adventurePetEggs && petegg.IsCard(item.ItemID) {
		return fmt.Errorf("pet egg item %d requires server pickup", item.ItemID)
	}
	return nil
}

func validateManagedPetPickupPackages(r *activityRound, packets []game.GameplayDataPackage) error {
	for _, packet := range packets {
		for _, message := range packet.Messages {
			if message.DataID == game.RequestGetItem || message.DataID == game.NotifyPlayerGetItem {
				if err := validateManagedPetPickup(r, game.GameEvent{Schema: uint16(message.DataID), Body: message.Data}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Server) observeAdventurePetEggProxy(r *activityRound, sender, proxy uint16, event game.GameEvent) {
	switch event.Schema {
	case game.NotifyNPCDropItem:
		e, err := game.ParseNPCDropItemEvent(event)
		if err == nil && e.ObjectID == proxy {
			s.observeAdventurePetEggEvent(r, sender, event)
		}
	case game.NotifyPlayerDieEvent:
		e, err := game.ParsePlayerDeathEvent(event)
		if err == nil && e.PlayerID == proxy {
			s.observeAdventurePetEggEvent(r, sender, event)
		}
	}
}

// Observe the actual native outcome, never the candidate inventory alone.
// Keep the native subset and its scene object; register the card for the same
// authoritative pickup flow as its companions.
// This observer is shared by reliable events and authenticated fast mirrors.
func (s *Server) observeAdventurePetEggEvent(r *activityRound, sender uint16, event game.GameEvent) {
	if event.Schema != game.NotifyNPCDropItem && event.Schema != game.NotifyPlayerDieEvent {
		return
	}
	// Released native cards reveal their contents only after a confirmed
	// pickup. This drop observer is needed solely by the optional egg shells.
	if r.adventure == nil || !r.adventurePetEggs || !r.isArbitrator(sender) {
		return
	}
	ordinary := s.contestPlanForRoom(r.roomID) == nil && s.contest(r.matchID) == nil
	if !ordinary {
		return
	}
	var objectID uint16
	var items []game.GameItem
	switch event.Schema {
	case game.NotifyNPCDropItem:
		drop, err := game.ParseNPCDropItemEvent(event)
		if err != nil {
			return
		}
		objectID, items = drop.ObjectID, drop.Items
	case game.NotifyPlayerDieEvent:
		death, err := game.ParsePlayerDeathEvent(event)
		if err != nil {
			return
		}
		objectID, items = death.PlayerID, death.Items
	default:
		return
	}
	hasPet := false
	for _, item := range items {
		if petegg.IsCard(item.ItemID) {
			hasPet = true
			break
		}
	}
	if !hasPet {
		return
	}
	snapshot := r.adventure.ReplaySnapshot()
	if snapshot.Concluded || snapshot.WireGameID != r.wireID() {
		return
	}
	stage, ok := s.adventureStageRule(snapshot.MapID)
	if !ok {
		return
	}
	group, ok := stage.NPCDropGroup(objectID)
	if !ok {
		return
	}
	stage = stage.WithDropQuantityBonuses(snapshot.Difficulty, ordinary)
	if !ordinary {
		stage = stage.WithContestSAPetDropBonus()
	}
	limits := map[uint32]uint32{}
	for _, candidate := range stage.SelectNPCDropInventory(group, snapshot.ItemSeed) {
		if petegg.IsCard(candidate.ItemID) {
			limits[candidate.ItemID] += uint32(candidate.Quantity) * uint32(group.BossCount)
		}
	}
	for _, item := range items {
		if !petegg.IsCard(item.ItemID) || limits[item.ItemID] == 0 {
			continue
		}
		budget := fmt.Sprintf("adventure-pet:%d:%d:%d:%d", snapshot.WireGameID, snapshot.MapID, objectID, item.ItemID)
		key := fmt.Sprintf("%s:%d:%d", budget, item.Row, item.Col)
		s.dropPetEggBatch(r, petEggBatchRequest{key: key, wireID: snapshot.WireGameID, card: uint16(item.ItemID), nativePet: true, nativeBudget: budget, nativeLimit: limits[item.ItemID], x: uint16(item.Col)*40 + 20, y: uint16(item.Row)*40 + 20, occupied: items})
	}
}
