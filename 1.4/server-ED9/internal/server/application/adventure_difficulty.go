package application

import roomstate "qqtang/internal/game/room"

func (world *World) SetAdventureDifficulty(uin uint32, instance, revision uint64, level byte) (roomstate.Snapshot, error) {
	return world.mutateMemberRoom(uin, func(state *roomstate.State, playerID uint16) (roomstate.Snapshot, error) {
		return state.SetAdventureDifficulty(playerID, instance, revision, level)
	})
}
