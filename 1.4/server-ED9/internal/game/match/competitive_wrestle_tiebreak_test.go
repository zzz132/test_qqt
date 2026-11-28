package match

import "testing"

func TestWrestleTimeoutUsesFirstTeamKillOnEqualScores(t *testing.T) {
	for _, tc := range []struct {
		name       string
		killers    []uint16
		departed   uint16
		winnerTeam byte
	}{
		{name: "zero_kills_draw"},
		{name: "red_first", killers: []uint16{2, 3}, winnerTeam: 1},
		{name: "blue_first", killers: []uint16{4, 1}, winnerTeam: 2},
		{name: "first_kill_not_first_to_final_score", killers: []uint16{1, 3, 4, 2}, winnerTeam: 1},
		{name: "higher_total_beats_first_kill", killers: []uint16{3, 1, 2}, winnerTeam: 1},
		{name: "first_killer_leaves_team_remains", killers: []uint16{1, 3}, departed: 1, winnerTeam: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			battle, err := NewCompetitiveBattleWithRuleConfig(1, 1001, 1, []CompetitiveParticipant{
				{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1},
				{PlayerID: 3, RoleID: 9, TeamID: 2}, {PlayerID: 4, RoleID: 10, TeamID: 2},
			}, CompetitiveRuleConfig{
				ConclusionPolicy: CompetitiveConclusionClientRule,
				PlayerLifecycle:  CompetitivePlayerTimedRespawn, Objective: CompetitiveObjectiveWrestle,
			})
			if err != nil {
				t.Fatal(err)
			}
			// A rejected same-team report must never claim the first kill.
			if _, err := battle.RecordKill(3, 4); err == nil {
				t.Fatal("invalid kill accepted")
			}
			counts := make(map[uint16]uint32)
			for _, killer := range tc.killers {
				victim := uint16(1)
				if killer <= 2 {
					victim = 3
				}
				if err := battle.RecordTrapped(victim); err != nil {
					t.Fatal(err)
				}
				for repeat := 0; repeat < 2; repeat++ {
					result, err := battle.RecordKill(killer, victim)
					if err != nil || result.NewlyConcluded {
						t.Fatalf("kill ended round before timeout: %+v / %v", result, err)
					}
				}
				counts[killer]++
				if stats, err := battle.PlayerStatistics(killer); err != nil || stats.KillCount != counts[killer] {
					t.Fatalf("duplicate kill changed score: %+v / %v", stats, err)
				}
				if err := battle.RecordRespawn(victim); err != nil {
					t.Fatal(err)
				}
			}
			if tc.departed != 0 {
				if result, err := battle.RecordDeparture(tc.departed); err != nil || result.NewlyConcluded {
					t.Fatalf("departure ended active team: %+v / %v", result, err)
				}
			}
			result, err := battle.ConcludeTimeout()
			if err != nil || !result.NewlyConcluded || result.WinnerTeamID != tc.winnerTeam {
				t.Fatalf("timeout: %+v / %v; want team %d", result, err, tc.winnerTeam)
			}
			for _, row := range result.Results {
				if row.Draw != (tc.winnerTeam == 0) || row.Won != (tc.winnerTeam != 0 && row.Participant.TeamID == tc.winnerTeam) {
					t.Fatalf("wrong player outcome: %+v", row)
				}
			}
			if repeat, err := battle.ConcludeTimeout(); err != nil || repeat.NewlyConcluded || repeat.WinnerTeamID != tc.winnerTeam {
				t.Fatalf("repeated timeout changed winner: %+v / %v", repeat, err)
			}
		})
	}
}
