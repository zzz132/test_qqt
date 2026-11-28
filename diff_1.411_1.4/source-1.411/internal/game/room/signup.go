package room

import (
	"fmt"
	"sort"
	"sync/atomic"
)

// Signup is opt-in room state, independent of ranked/single-player contests.
// Instance distinguishes reused room numbers; Epoch distinguishes rule offers.
type SignupPhase byte

const (
	SignupDisabled SignupPhase = iota
	SignupDraft
	SignupOpen
	SignupFrozen
)

type SignupSnapshot struct {
	Instance       uint64
	Epoch          uint64
	Phase          SignupPhase
	Reason         string
	Enrolled       []uint16
	FrozenPlayers  []uint16
	FrozenSettings MatchSettings
	FrozenFreeRule bool
	FrozenSeats    [RoomSeatCount]bool
}

var signupInstanceSequence atomic.Uint64

func (signup SignupSnapshot) Contains(playerID uint16) bool {
	for _, id := range signup.Enrolled {
		if id == playerID {
			return true
		}
	}
	return false
}

func (state *State) signupSnapshot() SignupSnapshot {
	result := state.signup
	result.Enrolled = append([]uint16(nil), result.Enrolled...)
	result.FrozenPlayers = append([]uint16(nil), result.FrozenPlayers...)
	return result
}

// resetSignup is called under state.mu only after a real configuration change.
// A repeated packet with identical values does not revoke players' consent.
func (state *State) resetSignup(reason string) {
	// Even an unopened offer changes identity when its visible rules change;
	// a delayed "open" must not confirm rules different from the owner's view.
	state.signup.Epoch++
	if state.signup.Phase == SignupDisabled {
		return
	}
	state.signup.Phase = SignupDraft
	state.signup.Reason = reason
	state.signup.Enrolled = nil
	state.signup.FrozenPlayers = nil
	state.signup.FrozenSettings = MatchSettings{}
	state.signup.FrozenFreeRule = false
	state.signup.FrozenSeats = [RoomSeatCount]bool{}
	state.clearSignupReady()
}

func (state *State) clearSignupReady() {
	for id, member := range state.members {
		member.Ready = false
		state.members[id] = member
	}
}

// ChangeSignup never accepts a player ID supplied by a client. World resolves
// actorID from the authenticated account's current room membership.
func (state *State) ChangeSignup(actorID uint16, instance, epoch uint64, action string) (Snapshot, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if _, exists := state.members[actorID]; !exists {
		return Snapshot{}, fmt.Errorf("请先进入该房间。")
	}
	if state.signup.Instance != instance || state.signup.Epoch != epoch {
		return Snapshot{}, fmt.Errorf("报名配置已更新，请查看新规则后再操作。")
	}
	if state.phase != PhasePreparing || state.activeGameID != 0 {
		return Snapshot{}, fmt.Errorf("对局已经开始，报名名单已冻结。")
	}
	switch action {
	case "open":
		if actorID != state.ownerID {
			return Snapshot{}, fmt.Errorf("只有房主可以确认配置并开放报名。")
		}
		if state.settings.Map.Kind != MapSelectionFixed || state.settings.GameType == GameTypeChat {
			return Snapshot{}, fmt.Errorf("请先选定一张战斗地图，再确认规则开放报名。")
		}
		if state.signup.Phase == SignupOpen {
			return state.snapshot(), nil
		}
		state.signup.Epoch++
		state.signup.Phase = SignupOpen
		state.signup.Reason = "opened"
		state.signup.Enrolled = []uint16{actorID}
		state.clearSignupReady()
	case "close":
		if actorID != state.ownerID {
			return Snapshot{}, fmt.Errorf("只有房主可以结束本次报名。")
		}
		if state.signup.Phase != SignupOpen {
			return state.snapshot(), nil
		}
		state.resetSignup("closed")
	case "join", "leave":
		if state.signup.Phase != SignupOpen {
			return Snapshot{}, fmt.Errorf("房主尚未开放报名，请等待确认本局规则。")
		}
		present := state.signup.Contains(actorID)
		if (action == "join") == present {
			return state.snapshot(), nil
		}
		if action == "join" {
			state.signup.Enrolled = append(state.signup.Enrolled, actorID)
			sort.Slice(state.signup.Enrolled, func(i, j int) bool { return state.signup.Enrolled[i] < state.signup.Enrolled[j] })
		} else {
			state.removeSignupPlayer(actorID)
			member := state.members[actorID]
			member.Ready = false
			state.members[actorID] = member
		}
	case "ready", "unready":
		if state.signup.Phase != SignupOpen || !state.signup.Contains(actorID) {
			return Snapshot{}, fmt.Errorf("请先按当前规则报名，再准备。")
		}
		return state.setReadyLocked(actorID, action == "ready")
	default:
		return Snapshot{}, fmt.Errorf("未知报名操作。")
	}
	state.revision++
	return state.snapshot(), nil
}

func (state *State) removeSignupPlayer(playerID uint16) {
	for index, id := range state.signup.Enrolled {
		if id == playerID {
			state.signup.Enrolled = append(state.signup.Enrolled[:index], state.signup.Enrolled[index+1:]...)
			return
		}
	}
}

func (state *State) validateSignupStart() error {
	if state.signup.Phase == SignupDisabled {
		return nil
	}
	if state.signup.Phase != SignupOpen {
		return fmt.Errorf("本局报名未开放或规则已变更，请房主重新确认。")
	}
	for id := range state.members {
		if !state.signup.Contains(id) {
			return fmt.Errorf("玩家 %d 尚未报名；全体在座玩家报名并准备后才能开赛。", id)
		}
	}
	return nil
}

func (state *State) freezeSignup() {
	if state.signup.Phase != SignupOpen {
		return
	}
	state.signup.Phase = SignupFrozen
	state.signup.Reason = "started"
	state.signup.FrozenPlayers = append([]uint16(nil), state.signup.Enrolled...)
	state.signup.FrozenSettings = state.settings
	state.signup.FrozenFreeRule = state.properties.UsesFreeRule()
	state.signup.FrozenSeats = state.lockedSeats
}
