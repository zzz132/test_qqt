package match

import (
	"fmt"
	"time"

	"qqtang/internal/game/mapdata"
)

// AdventureRegionState only repairs the native region wall/bounds cursor. It
// is never evidence of NPC deaths, stage completion, rewards or peer receipt.
type AdventureRegionState struct {
	GameID, StageID, MapID uint32
	HostID                 uint16
	Count, Cleared         uint32
}

func (battle *AdventureBattle) regionStateLocked(playerID uint16, wire, mapID uint32) (AdventureRegionState, error) {
	count := mapdata.AdventureRegionCount(battle.mapID)
	if battle.concluded || battle.deadlinePassedLocked(time.Now()) || count == 0 ||
		wire == 0 || wire != battle.wireStageGameID || mapID != battle.mapID {
		return AdventureRegionState{}, fmt.Errorf("region control is outside the active supported stage")
	}
	if _, ok := battle.participants[playerID]; !ok {
		return AdventureRegionState{}, fmt.Errorf("region reporter is not a current participant")
	}
	return AdventureRegionState{battle.gameID, wire, mapID, battle.arbitratorID, count, battle.regionCleared}, nil
}

func (battle *AdventureBattle) RegionState(playerID uint16, wire, mapID uint32) (AdventureRegionState, error) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.regionStateLocked(playerID, wire, mapID)
}

// PublishRegionUnlock keeps host authority and the monotone cursor under the
// same lock as host migration and stage changes. A duplicate is only an ACK.
func (battle *AdventureBattle) PublishRegionUnlock(playerID uint16, gameID, wire, mapID uint32, hostID uint16, count, cleared uint32) (AdventureRegionState, bool, error) {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	state, err := battle.regionStateLocked(playerID, wire, mapID)
	if err != nil {
		return state, false, err
	}
	if gameID != state.GameID || playerID != state.HostID || hostID != state.HostID || count != state.Count || cleared == 0 || cleared > count {
		return AdventureRegionState{}, false, fmt.Errorf("region unlock requires the current host and verified region count")
	}
	changed := cleared > state.Cleared
	if changed {
		battle.regionCleared = cleared
		state.Cleared = cleared
	}
	return state, changed, nil
}
