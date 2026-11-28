package match

import "testing"

func minimumSourceBattle(t *testing.T) *AdventureBattle {
	t.Helper()
	battle, err := NewAdventureBattleWithStage(7001, 1601, 42, 3, 1, []AdventureParticipant{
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

func TestMinimumVictorySourceCoversEveryAcceptedObjectiveAndKeepsCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sources [3]uint16
		want    bool
	}{
		{"all_current_arbitrator", [3]uint16{1, 1, 1}, true},
		{"all_other_member", [3]uint16{2, 2, 2}, false},
		{"untrusted_first_trusted_last", [3]uint16{2, 1, 1}, false},
		{"untrusted_last", [3]uint16{1, 1, 2}, false},
		{"missing_source", [3]uint16{0, 1, 1}, false},
		{"wrong_original_account", [3]uint16{9, 1, 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			battle := minimumSourceBattle(t)
			for i, source := range tc.sources {
				var progress AdventureNPCDeathProgress
				var err error
				if source == 0 {
					progress, err = battle.RecordNPCDeath(10)
				} else if source == 9 {
					progress, err = battle.RecordNPCDeathFromSource(10, 1, 1000002)
				} else {
					progress, err = battle.RecordNPCDeathFromSource(10, source, 1000000+uint32(source))
				}
				if err != nil || !progress.Recorded || progress.DeathOrdinal != uint32(i+1) {
					t.Fatal("source qualification changed legacy progress", progress, err)
				}
				if err = battle.FreezeMinimumVictoryStage(7001, 1601, 42, false); err != nil {
					t.Fatal("same immutable bootstrap was not idempotent", err)
				}
			}
			for _, id := range []uint16{1, 2} {
				stats, err := battle.PlayerStatistics(id)
				if err != nil || stats.KillCount != 3 || stats.KillScore != 30 {
					t.Fatal("source qualification changed original cooperative scores", stats, err)
				}
			}
			if _, recorded := battle.RecordMinimumVictoryStage(); recorded != tc.want {
				t.Fatalf("proof did not cover every objective: got %v want %v", recorded, tc.want)
			}
			if _, again := battle.RecordMinimumVictoryStage(); again {
				t.Fatal("duplicate completion generated another proof")
			}
		})
	}
}

func TestMinimumVictorySourceResetsOnlyForFreshPublishedStage(t *testing.T) {
	battle := minimumSourceBattle(t)
	for range 3 {
		if _, err := battle.RecordNPCDeathFromSource(10, 2, 1000002); err != nil {
			t.Fatal(err)
		}
	}
	if _, recorded := battle.RecordMinimumVictoryStage(); recorded {
		t.Fatal("untrusted first stage became proof")
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStageWithRule(1602, 43, 1, 1, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	if err = battle.FreezeMinimumVictoryStage(7002, 1602, 43, false); err != nil {
		t.Fatal(err)
	}
	if !battle.PublishWireStage(7001, 7002) {
		t.Fatal("new stage was not published")
	}
	if _, err = battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil {
		t.Fatal(err)
	}
	if _, recorded := battle.RecordMinimumVictoryStage(); !recorded {
		t.Fatal("clean next stage retained old source taint")
	}
	// A late relay after the objective is immutable does not change its source.
	if p, err := battle.RecordNPCDeathFromSource(10, 2, 1000002); err != nil || p.Recorded {
		t.Fatal("late report changed accepted objective state", p, err)
	}
	proofs := battle.MinimumVictoryEvidence()
	if len(proofs) != 1 || proofs[0].StageID != 7002 || proofs[0].MapID != 1602 {
		t.Fatal("cross-stage evidence was inferred, lost or duplicated", proofs)
	}
}

func TestMinimumVictorySourceCannotRetroactivelyBlessUnobservedGeneration(t *testing.T) {
	for _, mode := range []string{"before_freeze", "before_publish", "unknown_objective_count"} {
		t.Run(mode, func(t *testing.T) {
			battle := minimumSourceBattle(t)
			switch mode {
			case "before_freeze":
				battle.minimumVictoryStage = minimumVictoryStage{}
			case "before_publish":
				if err := battle.FreezeMinimumVictoryStage(7002, 1601, 42, false); err != nil {
					t.Fatal(err)
				}
			case "unknown_objective_count":
				battle.expectedNPCDeaths = 0
			}
			for range 3 {
				if _, err := battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "before_freeze" {
				if err := battle.FreezeMinimumVictoryStage(7001, 1601, 42, false); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "before_publish" && !battle.PublishWireStage(7001, 7002) {
				t.Fatal("late publish fixture failed")
			}
			if mode == "unknown_objective_count" {
				battle.FreezeCompletedStageClock()
			}
			if _, recorded := battle.RecordMinimumVictoryStage(); recorded {
				t.Fatal("unobserved objective generation became punitive proof")
			}
		})
	}
}
