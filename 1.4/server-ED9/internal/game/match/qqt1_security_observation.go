package match

import (
	"fmt"
	"qqtang/internal/protocol/game"
	"time"
)

// SecurityObservationScope exposes existing server-owned stage timing only;
// this accessor neither authenticates a report nor manufactures damage facts.
func (battle *AdventureBattle) SecurityObservationScope(now time.Time) (mapID, stageID uint32, age time.Duration) {
	if battle == nil {
		return
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	mapID, stageID = battle.mapID, battle.wireStageGameID
	if battle.stageStartedAt.IsZero() {
		return mapID, stageID, -1
	}
	return mapID, stageID, now.Sub(battle.stageStartedAt)
}

type AdventureGuardSnapshot struct {
	GameID, StageID, MapID uint32
	Elapsed                time.Duration
	Roster                 []game.AdventureCombatSelection
	Exempt                 bool
	Completed              bool
}

func (battle *AdventureBattle) FreezeAdventureGuard(stageID uint32, roster []game.AdventureCombatSelection, exempt bool) error {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if exempt {
		battle.guardExempt = true
		battle.guardRoster = nil
		battle.guardStageID = stageID
		return nil
	}
	if stageID == 0 || len(roster) != len(battle.participants) || len(roster) < 1 || len(roster) > 8 {
		return fmt.Errorf("invalid adventure guard roster")
	}
	seen := make(map[uint32]bool, len(roster))
	actors := make(map[uint16]bool, len(roster))
	for _, row := range roster {
		if row.UIN == 0 || row.SelectedHP == 0 || seen[row.UIN] || actors[row.PlayerID] {
			return fmt.Errorf("invalid adventure guard participant")
		}
		if _, ok := battle.participants[row.PlayerID]; !ok {
			return fmt.Errorf("guard actor is not a participant")
		}
		seen[row.UIN] = true
		actors[row.PlayerID] = true
	}
	battle.guardRoster = append([]game.AdventureCombatSelection(nil), roster...)
	battle.guardStageID = stageID
	battle.guardExempt = false
	return nil
}

func (battle *AdventureBattle) AdventureGuardSnapshot(now time.Time) (AdventureGuardSnapshot, bool) {
	if battle == nil {
		return AdventureGuardSnapshot{}, false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.guardStageID != battle.wireStageGameID || battle.stageStartedAt.IsZero() {
		return AdventureGuardSnapshot{}, false
	}
	end := now
	if !battle.stageCompletedAt.IsZero() {
		end = battle.stageCompletedAt
	}
	return AdventureGuardSnapshot{GameID: battle.gameID, StageID: battle.wireStageGameID, MapID: battle.mapID, Elapsed: end.Sub(battle.stageStartedAt), Roster: append([]game.AdventureCombatSelection(nil), battle.guardRoster...), Exempt: battle.guardExempt, Completed: !battle.stageCompletedAt.IsZero()}, true
}

// A check of a running clock, failure or departure cannot create clear evidence.
// Keep the flag across stages; the final reward transaction applies it once and
// only to players with an authoritative winning result.
func (battle *AdventureBattle) RecordClearTimeViolation(stageID uint32) bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	if battle.guardExempt || battle.guardStageID != stageID || battle.wireStageGameID != stageID || battle.stageCompletedAt.IsZero() || battle.clearTimeViolated {
		return false
	}
	battle.clearTimeViolated = true
	return true
}

func (battle *AdventureBattle) ClearTimeViolated() bool {
	if battle == nil {
		return false
	}
	battle.mu.Lock()
	defer battle.mu.Unlock()
	return battle.clearTimeViolated
}
