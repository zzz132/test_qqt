package application

import roomstate "qqtang/internal/game/room"

func (world *World) ChangeRoomSignup(uin uint32, instance, epoch uint64, action string) (roomstate.Snapshot, error) {
	return world.mutateMemberRoom(uin, func(state *roomstate.State, playerID uint16) (roomstate.Snapshot, error) {
		return state.ChangeSignup(playerID, instance, epoch, action)
	})
}
