package application

import (
	"database/sql"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPetIntimacyBothSettlementModesCarryFrozenEffectsWithoutPetGrowth(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		name := "competitive"
		if adventure {
			name = "adventure"
		}
		t.Run(name, func(t *testing.T) {
			service, store, path, _ := c29MarriageFixture(t, 2)
			at := time.Now()
			for _, uin := range []uint32{1, 2} {
				if _, err := store.PetCodexDailySnapshotAt(t.Context(), uin, at); err != nil {
					t.Fatal(err)
				}
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`UPDATE player_pet_codex_daily SET intimacy_bps=7500`); err != nil {
				t.Fatal(err)
			}
			for id := uint32(100); id < 110; id++ {
				pet := PetRoundSettlement{GameID: id, RewardEventID: id, CodexAt: at, IntimacyEffect: persistence.PetRewardBonus{BasisPoints: 2500}, MarriageBase: 3}
				other := pet
				other.IntimacyEffect = persistence.PetRewardBonus{}
				// No StartPetRound: marriage bonuses must not depend on the pet-XP
				// 30-second eligibility gate or the presence of growth thresholds.
				if adventure {
					a, b := finalAdventure(1, id, 100, 40000, 11000, true), finalAdventure(2, id, 100, 40000, 11000, true)
					a.Settlement.PetRound = pet
					b.Settlement.PetRound = other
					if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{a, b}); err != nil {
						t.Fatal(err)
					}
				} else {
					if _, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultWin, PetRound: pet}}, {UIN: 2, Settlement: CompetitiveSettlement{Result: game.GameResultWin, PetRound: other}}}); err != nil {
						t.Fatal(err)
					}
				}
			}
			jobs := c29PendingMarriage(t, store, 10)
			if _, err := db.Exec(`UPDATE player_pet_codex_daily SET intimacy_bps=0`); err != nil {
				t.Fatal(err)
			}
			delta := uint32(0)
			for _, job := range jobs {
				delta += job.Delta
			}
			if delta != 36 {
				t.Fatalf("10*(win3)*(1+15%%+5%%) must be36, got%d", delta)
			}
			c29DrainMarriage(t, service, 10)
			c29MarriageLoyalty(t, store, 36)
			c29DrainMarriage(t, service, 0)
			c29MarriageLoyalty(t, store, 36)
		})
	}
}
