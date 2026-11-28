package probe

import (
	"fmt"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// consumeAdventureItemPickupFastPackages accounts the authenticated 0x0065
// mirror of successful native pickups. QQTPPP has already applied the Type-2
// scene event; never relay, rewrite or remove messages here. The ordinary TCP
// notification and this mirror share the battle's pickup identity and dedup.
func consumeAdventureItemPickupFastPackages(packages []game.GameplayDataPackage, senderID uint16, battle *match.AdventureBattle, score uint32, onPickup func(uint16, uint32)) error {
	if battle == nil {
		return nil
	}
	var pickups []match.AdventureItemPickup
	for packageIndex, packet := range packages {
		for messageIndex, message := range packet.Messages {
			// REQUEST_GET_ITEM is an attempted pickup, not proof that the
			// elected native rule accepted it and removed the scene item.
			if message.DataID != game.NotifyPlayerGetItem {
				continue
			}
			// Account rewards keep the original producer in every gameplay mode.
			if !battle.IsArbitrator(senderID) {
				return fmt.Errorf("adventure pickup sender %d is not the match arbitrator", senderID)
			}
			item, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: message.Data})
			if err != nil {
				return fmt.Errorf("adventure pickup package %d message %d: %w", packageIndex, messageIndex, err)
			}
			if !battle.HasParticipant(item.PlayerID) {
				if item.PlayerID >= 30000 {
					// A native NPC can consume a scene item, but never receives
					// player inventory or courage. Retain its original event.
					continue
				}
				return fmt.Errorf("adventure pickup player %d is not an active participant", item.PlayerID)
			}
			if !sceneelement.IsPermanentInventoryPickup(item.ItemID) &&
				!(item.ItemID >= 24001 && sceneelement.IsClientID(item.ItemID)) {
				// PVE also has high-range food, books, cards and materials,
				// unlike the competitive factory's smaller inventory subset.
				// Low-range ability/scene rewards remain temporary and must
				// not become account items merely because their fast copy arrives.
				continue
			}
			pickups = append(pickups, match.AdventureItemPickup{
				PlayerID: item.PlayerID, ClientTime: item.ClientTime,
				ItemID: item.ItemID, PosX: item.PosX, PosY: item.PosY,
			})
		}
	}
	// Validate the entire batch before crediting its first pickup. A later
	// malformed/unauthorized notification must not leave a partial award.
	for _, pickup := range pickups {
		fresh, err := battle.RecordPlayerItemPickup(pickup, score)
		if err != nil {
			return err
		}
		if fresh && onPickup != nil {
			onPickup(pickup.PlayerID, pickup.ItemID)
		}
	}
	return nil
}
