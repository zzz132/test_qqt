package match

import "testing"

func TestMinimumVictoryClockOnlyCannotReplaceCompletedObjective(t *testing.T) {
	for _, mode := range []string{"stage_clock", "final_doorway_clock", "partial_objective_then_clock"} {
		t.Run(mode, func(t *testing.T) {
			battle := minimumSourceBattle(t)
			if mode == "partial_objective_then_clock" {
				if p, err := battle.RecordNPCDeathFromSource(10, 1, 1000001); err != nil || !p.Recorded || p.StageCompleted {
					t.Fatal("partial objective fixture failed", p, err)
				}
			}
			if mode == "final_doorway_clock" {
				battle.FreezeFinalDoorwayClock()
			} else {
				battle.FreezeCompletedStageClock()
			}
			if _, recorded := battle.RecordMinimumVictoryStage(); recorded || len(battle.MinimumVictoryEvidence()) != 0 {
				t.Fatal("a timestamp without the complete known objective became punitive proof")
			}
		})
	}
}
