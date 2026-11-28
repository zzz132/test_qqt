package match

import (
	"fmt"
	"testing"
)

// The client materializes the ground object from the reliable room-leave
// event. The server must conserve the carried bun without crediting a base,
// and accept either team's later native pickup/deposit after host migration.
func TestCompetitiveObjectiveCarrierDepartureAndRecovery(t *testing.T) {
	for _, hero := range []bool{false, true} {
		for _, carrier := range []uint16{1, 3} {
			for _, recoverer := range []uint16{2, 4} {
				t.Run(fmt.Sprintf("hero_%t/carrier_%d/recoverer_%d", hero, carrier, recoverer), func(t *testing.T) {
					objective := CompetitiveObjectiveBun
					mapID := uint32(1301)
					var bases []CompetitiveSculptureBaseCell
					if hero {
						objective, mapID = CompetitiveObjectiveSculpture, 1201
						bases = competitiveSculptureTestBaseCells()
					}
					battle, err := NewCompetitiveBattleWithRuleConfig(91, mapID, 1, []CompetitiveParticipant{
						{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1},
						{PlayerID: 3, RoleID: 9, TeamID: 2}, {PlayerID: 4, RoleID: 10, TeamID: 2},
					}, CompetitiveRuleConfig{
						ConclusionPolicy: CompetitiveConclusionClientRule, PlayerLifecycle: CompetitivePlayerTimedRespawn,
						Objective: objective, SculptureBaseCells: bases,
					})
					if err != nil {
						t.Fatal(err)
					}
					action := func(pickup bool, player uint16, at uint32, loose bool) (CompetitiveResolution, bool, error) {
						id := byte(0)
						if hero {
							if pickup {
								id = 2
							}
							return battle.RecordSculptureAction(pickup, player, at, 180, 240, id, 12)
						}
						if loose {
							id = 1
						}
						return battle.RecordBunAction(pickup, player, at, 180, 240, id, 2)
					}
					if _, fresh, err := action(true, carrier, 100, false); err != nil || !fresh {
						t.Fatalf("pickup fresh=%t: %v", fresh, err)
					}
					for i := 0; i < 2; i++ {
						resolution, err := battle.RecordDeparture(carrier)
						wantHost := uint16(1)
						if carrier == 1 {
							wantHost = 2
						}
						if err != nil || resolution.NewlyConcluded || resolution.ArbitratorPlayerID != wantHost {
							t.Fatalf("departure %d = %+v: %v", i, resolution, err)
						}
					}
					if hero {
						if len(battle.sculptures.carriedBy) != 0 || battle.sculptures.progressByTeam[1] != 0 || battle.sculptures.progressByTeam[2] != 0 {
							t.Fatal("departure credited a sculpture or retained carry")
						}
					} else if len(battle.buns.carriedBy) != 0 || battle.buns.looseByTeam[2] != 1 ||
						battle.buns.storedByBase[2][2] != battle.buns.initialByTeam[2]-1 {
						t.Fatal("departure returned/duplicated/lost the bun instead of leaving it loose")
					}
					if _, _, err := action(false, carrier, 101, false); err == nil {
						t.Fatal("departed carrier deposited the dropped item")
					}
					if _, fresh, err := action(true, recoverer, 102, true); err != nil || !fresh {
						t.Fatalf("ground recovery fresh=%t: %v", fresh, err)
					}
					if !hero && battle.buns.looseByTeam[2] != 0 {
						t.Fatal("pickup left a duplicate loose bun")
					}
					if _, fresh, err := action(false, recoverer, 103, false); err != nil || !fresh {
						t.Fatalf("recovered deposit fresh=%t: %v", fresh, err)
					}
					if _, fresh, err := action(false, recoverer, 103, false); err != nil || fresh {
						t.Fatalf("duplicate deposit fresh=%t: %v", fresh, err)
					}
					team := battle.participantByID[recoverer].TeamID
					if hero {
						if battle.sculptures.progressByTeam[team] != 1 || battle.objectives[recoverer] != 1 {
							t.Fatal("recovered sculpture did not credit exactly one deposit")
						}
					} else if team == 2 {
						if battle.buns.storedByBase[2][2] != battle.buns.initialByTeam[2] || battle.objectives[recoverer] != 0 {
							t.Fatal("own bun recovery did not restore the base without awarding capture points")
						}
					} else if battle.buns.storedByBase[1][2] != 1 || battle.objectives[recoverer] != 1 {
						t.Fatal("opposing bun recovery did not credit exactly one capture")
					}
				})
			}
		}
	}
}
