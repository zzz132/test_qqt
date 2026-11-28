package probe

import (
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestAdventureBaseRankingReadsOriginalCombatStatistics(t *testing.T) {
	battle, err := match.NewAdventureBattleWithStage(1, 1601, 1, 3, 1, []match.AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if err = battle.RecordPlayerRescue(1, 20); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		outcome game.GameResultCode
		want    uint32
	}{{game.GameResultWin, 120}, {game.GameResultLoss, 84}} {
		if got, err := adventureBaseRankingCourage(battle, 1, test.outcome); err != nil || got != test.want {
			t.Fatalf("base courage=%d %v, want %d", got, err, test.want)
		}
	}
	if _, err = adventureBaseRankingCourage(battle, 99, game.GameResultWin); err == nil {
		t.Fatal("unknown player accepted")
	}
}

func TestBaseCourageExcludesBonusesWithoutUndoingOrdinaryPigProhibition(t *testing.T) {
	for _, test := range []struct {
		percent int32
		want    uint32
	}{{30, 100}, {-20, 80}, {-100, 0}, {-150, 0}} {
		if got := adventureBaseCourageAfterPetReduction(100, test.percent); got != test.want {
			t.Fatalf("pet percent %d gives %d base courage, want %d", test.percent, got, test.want)
		}
	}
}
