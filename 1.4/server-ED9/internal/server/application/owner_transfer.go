package application

import roomstate "qqtang/internal/game/room"

func (world *World) TransferNextRoomOwner(uin uint32, instance, revision uint64) (roomstate.Snapshot, error) {
	return world.mutateMemberRoom(uin, func(state *roomstate.State, playerID uint16) (roomstate.Snapshot, error) {
		return state.TransferNextOwner(playerID, instance, revision)
	})
}
