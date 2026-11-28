package match

import (
	"fmt"
	"testing"
)

func TestWrestleAndSculptureTimeoutCompareScores(t *testing.T) {
	for _, objective := range []CompetitiveObjectiveKind{CompetitiveObjectiveWrestle, CompetitiveObjectiveSculpture} {
		for _, scores := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {2, 1}, {1, 2}, {1, 1}, {2, 2}} {
			t.Run(fmt.Sprintf("objective%d/%d-%d", objective, scores[0], scores[1]), func(t *testing.T) {
				config := CompetitiveRuleConfig{
					ConclusionPolicy: CompetitiveConclusionClientRule,
					PlayerLifecycle:  CompetitivePlayerTimedRespawn,
					Objective:        objective,
				}
				if objective == CompetitiveObjectiveSculpture {
					config.SculptureBaseCells = competitiveSculptureTestBaseCells()
				}
				battle, err := NewCompetitiveBattleWithRuleConfig(1, 1201, 1, []CompetitiveParticipant{
					{PlayerID: 1, RoleID: 7, TeamID: 1},
					{PlayerID: 2, RoleID: 8, TeamID: 2},
				}, config)
				if err != nil {
					t.Fatal(err)
				}
				for index, score := range scores {
					player := uint16(index + 1)
					for n := 0; n < score; n++ {
						var result CompetitiveResolution
						if objective == CompetitiveObjectiveWrestle {
							victim := uint16(3) - player
							if err = battle.RecordTrapped(victim); err != nil {
								t.Fatal(err)
							}
							result, err = battle.RecordKill(player, victim)
							if err != nil {
								t.Fatal(err)
							}
							if err = battle.RecordRespawn(victim); err != nil {
								t.Fatal(err)
							}
						} else {
							stamp := uint32(100 + n*2)
							if _, _, err = battle.RecordSculptureAction(true, player, stamp, 40, 80, 2, byte(12+n)); err != nil {
								t.Fatal(err)
							}
							result, _, err = battle.RecordSculptureAction(false, player, stamp+1, 80, 40, 0, byte(12+n))
							if err != nil {
								t.Fatal(err)
							}
						}
						if result.NewlyConcluded {
							t.Fatal("round ended before target or timeout")
						}
					}
				}
				var winner byte
				if scores[0] > scores[1] {
					winner = 1
				} else if scores[1] > scores[0] {
					winner = 2
				}
				// This fixture records all red kills before all blue kills.
				if objective == CompetitiveObjectiveWrestle && scores[0] == scores[1] && scores[0] > 0 {
					winner = 1
				}
				result, err := battle.ConcludeTimeout()
				if err != nil || !result.NewlyConcluded || result.WinnerTeamID != winner {
					t.Fatalf("timeout = %+v, %v; want team %d", result, err, winner)
				}
				for _, player := range result.Results {
					if player.Draw != (winner == 0) || player.Won != (winner != 0 && player.Participant.TeamID == winner) {
						t.Fatalf("wrong settlement: %+v", player)
					}
				}
			})
		}
	}
}
