package match

import (
	"testing"
	"time"
)

func TestAdventurePetClockFreezesBeforeLoot(t *testing.T) {
	battle, err := NewAdventureBattleWithStage(1, 1, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	battle.startedAt = time.Now().Add(-90 * time.Second)
	if _, err = battle.RecordNPCDeath(1); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	frozen := battle.ElapsedMilliseconds()
	// Move the frozen endpoint, not the wall clock, so this is deterministic.
	battle.concludedAt = battle.startedAt.Add(30 * time.Second)
	if got := battle.ElapsedMilliseconds(); got != 30000 || frozen < 90000 {
		t.Fatalf("frozen=%d got=%d", frozen, got)
	}
	if _, err = battle.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if got := battle.ElapsedMilliseconds(); got != 30000 {
		t.Fatalf("loot counted as training: %d", got)
	}
}
