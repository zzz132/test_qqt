package match

import (
	"qqtang/internal/game/adventurereward"
	"testing"
)

func TestAdventureCouragePolicyRemainsFrozenAcrossStages(t *testing.T) {
	party := []AdventureParticipant{{PlayerID: 1, TeamID: 1}}
	battle, err := NewAdventureBattle(7, 1612, 1, party)
	if err != nil {
		t.Fatal(err)
	}
	policy := adventurereward.ForMap(1612, 3, "2026-10-04")
	if err := battle.SetCourageRewardPolicy(policy); err != nil {
		t.Fatal(err)
	}
	if err := battle.AdvanceStage(1613, 1, party); err != nil {
		t.Fatal(err)
	}
	if got := battle.CourageRewardPolicy(); got != policy || got.Multiplier() != 6 {
		t.Fatal("stage changed policy", got)
	}
	if err := battle.SetCourageRewardPolicy(adventurereward.ForMap(1613, 6, "2026-10-05")); err == nil {
		t.Fatal("midnight replaced in-progress policy")
	}
}
