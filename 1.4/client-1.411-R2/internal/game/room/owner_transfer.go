package room

import "fmt"

// NextOwner follows the seat numbers printed in the room, independently of
// login/account/player IDs. Empty seats are naturally skipped.
func NextOwner(snapshot Snapshot) (uint16, error) {
	var ownerSeat byte
	for _, member := range snapshot.Members {
		if member.PlayerID == snapshot.OwnerID {
			ownerSeat = member.SeatID
		}
	}
	if ownerSeat == 0 {
		return 0, fmt.Errorf("当前房主已不在房间，请刷新后重试。")
	}
	var next, first Member
	for _, member := range snapshot.Members {
		if member.PlayerID == snapshot.OwnerID || member.SeatID == 0 {
			continue
		}
		if first.PlayerID == 0 || member.SeatID < first.SeatID {
			first = member
		}
		if member.SeatID > ownerSeat && (next.PlayerID == 0 || member.SeatID < next.SeatID) {
			next = member
		}
	}
	if next.PlayerID == 0 {
		next = first
	}
	if next.PlayerID == 0 {
		return 0, fmt.Errorf("房间内没有其他玩家，无法转让房主。")
	}
	return next.PlayerID, nil
}

func (state *State) TransferNextOwner(actorID uint16, instance, revision uint64) (Snapshot, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.signup.Instance != instance || state.revision != revision {
		return Snapshot{}, fmt.Errorf("房间已变化，请查看当前房间后重新转让。")
	}
	if state.ownerID != actorID || state.phase != PhasePreparing || state.activeGameID != 0 {
		return Snapshot{}, fmt.Errorf("只有房主可以在等待阶段转让房主。")
	}
	next, err := NextOwner(state.snapshot())
	if err != nil {
		return Snapshot{}, err
	}
	state.ownerID = next
	state.resetSignup("owner_changed")
	state.clearSignupReady()
	state.revision++
	return state.snapshot(), nil
}
