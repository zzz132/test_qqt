package application

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

var petGrowthThresholds = []uint32{0, 180, 580, 1380, 2920, 5230, 8570, 16490, 29810, 51410}

func petGrowthFixture(t *testing.T) (*PlayerService, *persistence.PlayerStore, game.PetInfo) {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "pets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	ctx := context.Background()
	if err = store.Save(ctx, 1, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	service, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	pet, err := service.GrantPet(ctx, 1, 25001, "pet")
	if err != nil {
		t.Fatal(err)
	}
	pet, err = service.SetPetActive(ctx, 1, pet.PetID, true)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, pet
}

func TestCarriedPetSettlementGrowth(t *testing.T) {
	for _, adventure := range []bool{false, true} {
		t.Run(map[bool]string{false: "competitive", true: "adventure"}[adventure], func(t *testing.T) {
			service, store, _ := petGrowthFixture(t)
			ctx := context.Background()
			if err := service.StartPetRound(ctx, 1, 10, time.Now().Add(-90*time.Second), petGrowthThresholds, 10); err != nil {
				t.Fatal(err)
			}
			settle := func() {
				var err error
				if adventure {
					_, err = service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{{UIN: 1, Settlement: AdventureSettlement{Result: game.GameResultWin, PetRound: PetRoundSettlement{GameID: 10}}}})
				} else {
					_, err = service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultLoss, Points: 25, PetRound: PetRoundSettlement{GameID: 10, ElapsedMS: 90000}}}})
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			settle()
			pets, _ := store.ListPets(ctx, 1)
			if pets[0].PetExperience != 9 {
				t.Fatalf("growth=%+v", pets[0])
			}
			// Room settlement itself rejects duplicate rewards; the pet clock
			// is independently consumed so it cannot grant twice either.
			settle()
			pets, _ = store.ListPets(ctx, 1)
			if pets[0].PetExperience != 9 {
				t.Fatal("pet granted twice")
			}
		})
	}
}

func TestPetGrowthShortUncarriedSwitchedAndDeparture(t *testing.T) {
	for _, mode := range []string{"short", "uncarried", "switched", "departure", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			service, store, pet := petGrowthFixture(t)
			ctx := context.Background()
			if mode == "uncarried" {
				service.SetPetActive(ctx, 1, pet.PetID, false)
			}
			if err := service.StartPetRound(ctx, 1, 10, time.Now().Add(-90*time.Second), petGrowthThresholds, 10); err != nil {
				t.Fatal(err)
			}
			request := PetRoundSettlement{GameID: 10, ElapsedMS: 90000}
			switch mode {
			case "short":
				request.ElapsedMS = 30000
			case "unknown":
				request.GameID = 11
			case "departure":
				request = PetRoundSettlement{}
			case "switched":
				service.SetPetActive(ctx, 1, pet.PetID, false)
				service.SetPetActive(ctx, 1, pet.PetID, true)
			}
			_, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultWin, PetRound: request}}})
			if err != nil {
				t.Fatal(err)
			}
			pets, _ := store.ListPets(ctx, 1)
			if pets[0].PetExperience != 0 {
				t.Fatalf("%s granted XP", mode)
			}
		})
	}
}

func TestPetGrowthAtomicFailureLevelAndCap(t *testing.T) {
	service, store, pet := petGrowthFixture(t)
	ctx := context.Background()
	before, _ := store.Load(ctx, 1)
	if err := store.SaveProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{1: before}, map[uint32]persistence.PetGrowth{1: {PetID: pet.PetID, Experience: 180, Thresholds: petGrowthThresholds}}); err != nil {
		t.Fatal(err)
	}
	pets, _ := store.ListPets(ctx, 1)
	if pets[0].PetLevel != 2 {
		t.Fatal("level not advanced")
	}
	service.StartPetRound(ctx, 1, 10, time.Now().Add(-90*time.Second), []uint32{0, 0}, 10)
	_, err := service.ApplyCompetitiveSettlements(ctx, []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{Result: game.GameResultWin, Points: 50, PetRound: PetRoundSettlement{GameID: 10, ElapsedMS: 90000}}}})
	if err == nil {
		t.Fatal("invalid thresholds accepted")
	}
	after, _ := store.Load(ctx, 1)
	if after.GameInfo.Point != before.GameInfo.Point || after.GameInfo.WinNum != before.GameInfo.WinNum {
		t.Fatal("partial player reward")
	}
	if _, ok := service.petRounds.Load(uint32(1)); !ok {
		t.Fatal("failed round consumed")
	}
	if err = store.SaveProfilesWithPetGrowth(ctx, map[uint32]game.PlayerProfile{1: before}, map[uint32]persistence.PetGrowth{1: {PetID: pet.PetID, Experience: ^uint32(0), Thresholds: petGrowthThresholds}}); err != nil {
		t.Fatal(err)
	}
	pets, _ = store.ListPets(ctx, 1)
	if pets[0].PetLevel != 10 || pets[0].PetExperience != 51410 {
		t.Fatal("cap invalid")
	}
}

func TestOnlinePetCareRemaindersOfflineAndClamp(t *testing.T) {
	service, store, pet := petGrowthFixture(t)
	ctx := context.Background()
	start := time.Now()
	service.TickPetCare(ctx, 1, "a", start)
	service.TickPetCare(ctx, 1, "a", start.Add(19*time.Second))
	pets, _ := store.ListPets(ctx, 1)
	if pets[0].PetLoyalty != 1000 {
		t.Fatal("early hunger")
	}
	service.StopPetCare(ctx, 1, "a", start.Add(19*time.Second))
	// Reconnect next day: the previous 19 seconds remain, offline day doesn't.
	service.TickPetCare(ctx, 1, "b", start.Add(24*time.Hour))
	service.TickPetCare(ctx, 1, "b", start.Add(24*time.Hour+time.Second))
	pets, _ = store.ListPets(ctx, 1)
	if pets[0].PetLoyalty != 999 || pets[0].PetMood != 100 {
		t.Fatal("offline or fractional time charged incorrectly")
	}
	service.StopPetCare(ctx, 1, "a", start.Add(24*time.Hour+time.Second)) // stale primary must not stop b
	service.TickPetCare(ctx, 1, "b", start.Add(24*time.Hour+21*time.Second))
	pets, _ = store.ListPets(ctx, 1)
	if pets[0].PetLoyalty != 998 || pets[0].PetMood != 99 {
		t.Fatal("40 second boundary invalid")
	}
	if _, err := store.AdvanceActivePetCare(ctx, 1, 999999999); err != nil {
		t.Fatal(err)
	}
	pets, _ = store.ListPets(ctx, 1)
	if pets[0].PetLoyalty != 0 || pets[0].PetMood != 0 {
		t.Fatal("underflow")
	}
	service.SetPetActive(ctx, 1, pet.PetID, false)
	if changed, err := store.AdvanceActivePetCare(ctx, 1, 80000); err != nil || changed {
		t.Fatal("inactive pet charged")
	}
}
