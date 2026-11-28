package match

import (
	"reflect"
	"testing"
	"time"
)

func minimumVictoryBattle(t *testing.T) *AdventureBattle {
	t.Helper()
	battle, err := NewAdventureBattleWithStage(7001, 1601, 42, 1, 1, []AdventureParticipant{
		{UIN: 1000001, PlayerID: 1, RoleID: 1, TeamID: 1},
		{UIN: 1000002, PlayerID: 2, RoleID: 8, TeamID: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.FreezeMinimumVictoryStage(7001, 1601, 42, false); err != nil {
		t.Fatal(err)
	}
	return battle
}

func TestMinimumVictoryStageNeedsActualCompletedObjective(t *testing.T) {
	for _, finish := range []string{"running", "all_dead", "all_departed"} {
		t.Run(finish, func(t *testing.T) {
			battle := minimumVictoryBattle(t)
			for _, id := range []uint16{1, 2} {
				if finish == "all_dead" {
					if _, err := battle.RecordDeath(id); err != nil {
						t.Fatal(err)
					}
				}
				if finish == "all_departed" {
					if _, err := battle.RemoveParticipant(id, AdventureDepartureLeftMatch); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, recorded := battle.RecordMinimumVictoryStage(); recorded || len(battle.MinimumVictoryEvidence()) != 0 {
				t.Fatal("failure/departure became minimum-time victory evidence")
			}
		})
	}
}

func TestMinimumVictoryPreciseClockAndDuplicateDoNotRestoreLegacyBans(t *testing.T) {
	for _, elapsed := range []time.Duration{-1, 9*time.Second - 1, 9 * time.Second, 9*time.Second + 1} {
		battle := minimumVictoryBattle(t)
		if _, err := battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil {
			t.Fatal(err)
		}
		start := time.Unix(1700000000, 0)
		battle.stageStartedAt, battle.stageCompletedAt = start, start.Add(elapsed)
		_, recorded := battle.RecordMinimumVictoryStage()
		want := elapsed >= 0 && elapsed < 9*time.Second
		if recorded != want {
			t.Fatal("wrong exact clock boundary", elapsed, recorded)
		}
		if _, again := battle.RecordMinimumVictoryStage(); again {
			t.Fatal("same completed objective recorded twice")
		}
		if battle.ClearTimeViolated() || battle.guardStageID != 0 || len(battle.guardRoster) != 0 {
			t.Fatal("new narrow rule restored old HP/clear guard state")
		}
	}
}

func TestMinimumVictoryStageCannotUseOldWireOrSeedAndSurvivesFinalization(t *testing.T) {
	battle := minimumVictoryBattle(t)
	if _, err := battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil {
		t.Fatal(err)
	}
	first, recorded := battle.RecordMinimumVictoryStage()
	if !recorded {
		t.Fatal("completed first objective missing")
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStageWithRule(1602, 43, 1, 1, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	if _, recorded = battle.RecordMinimumVictoryStage(); recorded {
		t.Fatal("old map/seed proof crossed a stage boundary")
	}
	if err = battle.FreezeMinimumVictoryStage(7002, 1602, 42, false); err == nil {
		t.Fatal("wrong new seed accepted")
	}
	if err = battle.FreezeMinimumVictoryStage(7002, 1602, 43, false); err != nil {
		t.Fatal(err)
	}
	if _, recorded = battle.RecordMinimumVictoryStage(); recorded {
		t.Fatal("unpublished next wire generation accepted")
	}
	if !battle.PublishWireStage(7001, 7002) {
		t.Fatal("new wire generation missing")
	}
	if _, err = battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil {
		t.Fatal(err)
	}
	if _, recorded = battle.RecordMinimumVictoryStage(); !recorded {
		t.Fatal("matching second stage was not recorded")
	}
	proofs := battle.MinimumVictoryEvidence()
	if len(proofs) != 2 || proofs[0] != first || proofs[1].StageID != 7002 || proofs[1].ItemSeed != 43 {
		t.Fatal("cross-stage evidence changed", proofs)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(proofs, battle.MinimumVictoryEvidence()) {
		t.Fatal("finalization erased original minimum proof")
	}
	fresh := minimumVictoryBattle(t)
	if len(fresh.MinimumVictoryEvidence()) != 0 {
		t.Fatal("new game inherited prior evidence")
	}
}
