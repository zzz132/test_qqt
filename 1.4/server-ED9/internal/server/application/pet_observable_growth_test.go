package application

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestPetGrowthOnlyObservableDuration(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		for _, tc := range []struct{ total, eligible, want uint32 }{{90000, 0, 0}, {90000, 29000, 2}, {90000, 35000, 3}, {90000, 90000, 9}, {29000, 29000, 0}, {90000, 95000, 9}} {
			t.Run(fmt.Sprintf("adventure_%t_total_%d_ms_%d", adventure, tc.total, tc.eligible), func(t *testing.T) {
				service, store, _ := petGrowthFixture(t)
				if err := service.StartPetRound(t.Context(), 1, 10, time.Now().Add(-time.Duration(tc.total)*time.Millisecond), petGrowthThresholds, 10); err != nil {
					t.Fatal(err)
				}
				round := PetRoundSettlement{GameID: 10, ElapsedMS: tc.total, ObservableElapsedMS: &tc.eligible}
				var err error
				if adventure {
					_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{{UIN: 1, Settlement: AdventureSettlement{Result: game.GameResultWin, PetRound: round}}})
				} else {
					_, err = service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultLoss, PetRound: round}}})
				}
				if err != nil {
					t.Fatal(err)
				}
				pets, err := store.ListPets(t.Context(), 1)
				if err != nil {
					t.Fatal(err)
				}
				if pets[0].PetExperience != tc.want {
					t.Fatalf("growth=%d, want %d", pets[0].PetExperience, tc.want)
				}
			})
		}
	}
}
