package match

import "testing"

func TestWrestleThreeOrMoreKillsContinueUntilTimeout(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 1001, 1, []CompetitiveParticipant{
		{PlayerID: 1, RoleID: 7, TeamID: 1},
		{PlayerID: 2, RoleID: 8, TeamID: 1},
		{PlayerID: 3, RoleID: 9, TeamID: 2},
	}, CompetitiveRuleConfig{
		ConclusionPolicy: CompetitiveConclusionClientRule,
		PlayerLifecycle:  CompetitivePlayerTimedRespawn,
		Objective:        CompetitiveObjectiveWrestle,
	})
	if err != nil {
		t.Fatal(err)
	}
	for index, killer := range []uint16{1, 2, 1, 2, 1} {
		if err := battle.RecordTrapped(3); err != nil {
			t.Fatal(err)
		}
		result, err := battle.RecordKill(killer, 3)
		if err != nil {
			t.Fatal(err)
		}
		if result.NewlyConcluded || battle.concluded {
			t.Fatalf("kill %d: %+v", index+1, result)
		}
		duplicate, err := battle.RecordKill(killer, 3)
		if err != nil || duplicate.NewlyConcluded {
			t.Fatalf("duplicate kill: %+v, %v", duplicate, err)
		}
		if err := battle.RecordRespawn(3); err != nil {
			t.Fatal(err)
		}
	}
	result, err := battle.ConcludeTimeout()
	if err != nil || !result.NewlyConcluded || result.WinnerTeamID != 1 {
		t.Fatalf("timeout: %+v, %v", result, err)
	}
	if result.Results[0].KillCount != 3 || result.Results[1].KillCount != 2 || !result.Results[0].Won || !result.Results[1].Won || result.Results[2].Draw {
		t.Fatalf("timeout settlement: %+v", result)
	}
	duplicate, err := battle.ConcludeTimeout()
	if err != nil || duplicate.NewlyConcluded || duplicate.WinnerTeamID != 1 {
		t.Fatalf("duplicate timeout: %+v, %v", duplicate, err)
	}
}
