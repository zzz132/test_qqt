package probe

import (
	"fmt"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Caller has already authenticated this UDP producer and resolved current room
// recipients. Reuse the reliable path's exact body/seat checks before sequence
// allocation or fanout. Never lock another connection session here.
func (server *Server) validateWaitingRoomPeerPayload(payload []byte, playerID, roomID uint16) error {
	event, recognized, err := game.InspectWaitingRoomPeerPayload(payload)
	events := []game.RoomFastEvent{event}
	if !recognized {
		events, recognized, err = game.InspectQQTPPPWaitingRoomBatch(payload)
	}
	if !recognized {
		return nil
	}
	if err != nil {
		return fmt.Errorf("waiting-room peer payload: %w", err)
	}
	room, ok := server.worldState().Room(roomID)
	if !ok {
		return fmt.Errorf("waiting-room peer room %d is absent", roomID)
	}
	snapshot := room.Snapshot()
	if snapshot.Phase != roomstate.PhasePreparing {
		return fmt.Errorf("waiting-room peer event is outside the preparing phase")
	}
	for _, member := range snapshot.Members {
		if member.PlayerID == playerID {
			return validateRoomFastEvents(events, member.SeatID)
		}
	}
	return fmt.Errorf("waiting-room peer player %d is not a member", playerID)
}
