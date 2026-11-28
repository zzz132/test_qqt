package match

import (
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestQQT1AdventureGuardClockRosterAndStageIsolation(t *testing.T) {
	battle, err := NewAdventureBattleWithStage(77, 1601, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	roster := []game.AdventureCombatSelection{{UIN: 1000001, PlayerID: 1, SelectedHP: 700}, {UIN: 1000002, PlayerID: 2, SelectedHP: 200}}
	if err = battle.FreezeAdventureGuard(77, roster, false); err != nil {
		t.Fatal(err)
	}
	roster[0].SelectedHP = 1
	battle.mu.Lock()
	battle.stageStartedAt = time.Now().Add(-3 * time.Second)
	battle.mu.Unlock()
	if _, err = battle.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	frozen, ok := battle.AdventureGuardSnapshot(time.Now().Add(time.Hour))
	if !ok || !frozen.Completed || frozen.Elapsed < 3*time.Second || frozen.Elapsed > 4*time.Second || frozen.Roster[0].SelectedHP != 700 {
		t.Fatal(frozen, ok)
	}
	frozen.Roster[0].UIN = 99
	again, _ := battle.AdventureGuardSnapshot(time.Now())
	if again.Roster[0].UIN == 99 {
		t.Fatal("mutable roster escaped")
	}
	battle.mu.Lock()
	battle.wireStageGameID = 333
	battle.mu.Unlock()
	if _, ok = battle.AdventureGuardSnapshot(time.Now()); ok {
		t.Fatal("old stage roster accepted")
	}
	if err = battle.FreezeAdventureGuard(333, nil, true); err != nil {
		t.Fatal(err)
	}
	frozen, ok = battle.AdventureGuardSnapshot(time.Now())
	if !ok || !frozen.Exempt {
		t.Fatal("contest exemption lost")
	}
}

func TestAdventureClearTimeEvidenceSurvivesStagesButNotNewMatch(t *testing.T) {
	battle, err := NewAdventureBattleWithStage(77, 1601, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	roster := []game.AdventureCombatSelection{{UIN: 1, PlayerID: 1, SelectedHP: 700}}
	if err := battle.FreezeAdventureGuard(77, roster, false); err != nil {
		t.Fatal(err)
	}
	if snapshot, ok := battle.AdventureGuardSnapshot(time.Now()); !ok || snapshot.Completed || battle.RecordClearTimeViolation(77) {
		t.Fatal("uncompleted stage gained clear evidence")
	}
	if _, err := battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if battle.RecordClearTimeViolation(333) || !battle.RecordClearTimeViolation(77) || battle.RecordClearTimeViolation(77) {
		t.Fatal("stale/repeated evidence accepted")
	}
	if err := battle.AdvanceStageWithRule(1602, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}}); err != nil {
		t.Fatal(err)
	}
	if !battle.ClearTimeViolated() {
		t.Fatal("next stage erased violation")
	}
	if snapshot, ok := battle.AdventureGuardSnapshot(time.Now()); ok && snapshot.Completed {
		t.Fatal("new stage inherited old completion")
	}
	fresh, err := NewAdventureBattleWithStage(333, 1601, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
	if err != nil || fresh.ClearTimeViolated() {
		t.Fatal("new match inherited penalty", err)
	}
}
