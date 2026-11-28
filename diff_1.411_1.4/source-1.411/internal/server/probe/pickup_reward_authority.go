package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// A successful pickup notification is an economic result, not an input from
// the collecting player. Keep its elected producer even when compatibility
// relaxes native movement/physics observations. Validate the whole batch before
// either inventory accounting or UDP relay; never rewrite the scene bytes.
func validatePickupResultPackages(packages []game.GameplayDataPackage, sender uint16, wireGameID uint32, competitive *match.CompetitiveBattle, adventure *match.AdventureBattle) error {
	for packetIndex, packet := range packages {
		for _, message := range packet.Messages {
			if message.DataID != game.NotifyPlayerGetItem {
				continue
			}
			if wireGameID == 0 || packet.GameID != wireGameID {
				return fmt.Errorf("pickup result package %d does not belong to current stage %d", packetIndex, wireGameID)
			}
			if _, err := game.ParsePlayerItemEvent(game.GameEvent{Schema: game.NotifyPlayerGetItem, Body: message.Data}); err != nil {
				return fmt.Errorf("pickup result package %d: %w", packetIndex, err)
			}
			authorized := sender != 0 && ((adventure != nil && adventure.WireStageGameID() == wireGameID && adventure.IsArbitrator(sender)) ||
				(competitive != nil && competitive.GameID() == wireGameID && competitive.IsArbitrator(sender)))
			if !authorized {
				return fmt.Errorf("pickup result sender %d is not the current stage arbitrator", sender)
			}
		}
	}
	return nil
}

// Pure 0xFAD UDP batches used to take the uncovered-event return. Scope this
// preflight only to result-bearing batches, retaining the opaque/ACK contract.
func (server *Server) validatePickupResultRelayBatch(batch game.GameplayBatch, sender, roomID uint16, wireGameID uint32) error {
	var packages []game.GameplayDataPackage
	for _, entry := range batch.Entries {
		for _, message := range entry.Package.Messages {
			if message.DataID == game.NotifyPlayerGetItem {
				packages = append(packages, entry.Package)
				break
			}
		}
	}
	if len(packages) == 0 {
		return nil
	}
	state, exists := server.worldState().Room(roomID)
	if !exists {
		return fmt.Errorf("pickup result room %d is not active", roomID)
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 || batch.GameID != wireGameID {
		return fmt.Errorf("pickup result is outside the current room/stage")
	}
	competitive, _ := server.competitiveBattle(snapshot.ActiveGameID)
	adventure, _ := server.adventureBattle(snapshot.ActiveGameID)
	return validatePickupResultPackages(packages, sender, wireGameID, competitive, adventure)
}
