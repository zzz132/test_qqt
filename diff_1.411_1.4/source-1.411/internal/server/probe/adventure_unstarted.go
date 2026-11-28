package probe

import (
	"context"
	"fmt"

	roomstate "qqtang/internal/game/room"
)

func (server *Server) discardUnstartedAdventureBattle(roomID uint16, gameID uint32) error {
	if gameID == 0 {
		return nil
	}
	state, exists := server.worldState().Room(roomID)
	if !exists {
		return fmt.Errorf("cannot cancel unstarted adventure without its room")
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		return fmt.Errorf("cannot cancel adventure registration after its room started")
	}
	if server.playerStore != nil {
		players, err := server.players()
		if err != nil {
			return err
		}
		if err = players.CancelUnstartedAdventureParticipants(context.Background(), gameID); err != nil {
			return err
		}
	}
	server.battleMu.Lock()
	delete(server.battles, gameID)
	server.battleMu.Unlock()
	return nil
}
