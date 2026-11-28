package room

import "fmt"

const MaxAdventureDifficulty byte = 9

// SetAdventureDifficulty is a room rule, selected by its current owner. The
// instance/revision pair prevents delayed UI actions from changing another
// room or a map the owner has not seen. A match keeps its own frozen copy.
func (state *State) SetAdventureDifficulty(actorID uint16, instance, revision uint64, level byte) (Snapshot, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if instance != state.signup.Instance || revision != state.revision {
		return Snapshot{}, fmt.Errorf("房间或地图已变化，请刷新难度设置。")
	}
	if actorID != state.ownerID || state.phase != PhasePreparing || state.settings.GameType != GameTypeAdventure {
		return Snapshot{}, fmt.Errorf("只有探险房主可在开局前修改难度。")
	}
	if level != 0 {
		return Snapshot{}, fmt.Errorf("难度模式已取消，请使用普通探险。")
	}
	if state.settings.AdventureDifficulty != level {
		state.settings.AdventureDifficulty = level
		state.resetSignup("difficulty_changed")
		state.clearSignupReady()
		state.revision++
	}
	return state.snapshot(), nil
}
