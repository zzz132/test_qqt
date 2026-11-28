package persistence

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestLuckyPetPrizeAdoptionRemainsPermanentAcrossReopen(t *testing.T) {
	for _, cardID := range []uint16{28084, petplan.StarfleeceCardItemID} {
		plan, ok := petplan.ByCardItem(cardID)
		if !ok {
			t.Fatal(cardID)
		}
		t.Run(plan.Name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "permanent-lucky-pet.sqlite")
			s, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.Money, profile.Inventory = 100000, nil
			if err = s.Save(t.Context(), 101, profile); err != nil {
				t.Fatal(err)
			}
			prizeID := "night-cat"
			if cardID == petplan.StarfleeceCardItemID {
				prizeID = activities.LuckyStarStarfleecePrizeID
			}
			roll := activityPrizeRoll(t, s, activities.LuckyStarID, prizeID)
			at := activityTime(24)
			// Only RNG is deterministic. The real 31-prize configuration, draw
			// transaction, card inventory, adoption and reopen paths are used.
			award, err := s.applyActivityAction(t.Context(), 101, activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", Quantity: 1, RequestID: "permanent-pet"}, at, func() (uint32, error) { return roll, nil })
			if err != nil || award.PrizeID != prizeID || award.DurationDays != 0 || award.State.Balance != 95000 {
				t.Fatalf("draw=%+v err=%v", award, err)
			}
			card, found, err := s.InventoryItem(t.Context(), 101, cardID)
			if err != nil || !found || card.NumOfItem != 1 || card.BuyTime != 0 || card.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("card is not permanent: %+v found=%t err=%v", card, found, err)
			}
			pet, remaining, err := s.AdoptPetFromInventory(t.Context(), 101, cardID, plan.PetTypeID, plan.Name)
			if err != nil || remaining != 0 || pet.PetTypeID != plan.PetTypeID {
				t.Fatalf("adoption=%+v remaining=%d err=%v", pet, remaining, err)
			}
			pet, err = s.SetPetActive(t.Context(), 101, pet.PetID, true)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := pet.AppendNetworkBinary(nil)
			if err != nil || len(wire) != 58 {
				t.Fatalf("original PET_BASE_INFO changed: %d %v", len(wire), err)
			}
			var acquired int64
			if err = s.db.QueryRow(`SELECT acquired_unix FROM player_pet_codex WHERE uin=101 AND pet_type_id=?`, plan.PetTypeID).Scan(&acquired); err != nil {
				t.Fatal(err)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			pets, err := reopened.ListPets(t.Context(), 101)
			if err != nil || len(pets) != 1 || pets[0].PetID != pet.PetID || pets[0].PetTypeID != plan.PetTypeID || pets[0].PetState != game.PetStateActive {
				t.Fatalf("permanent pet changed on reopen: %+v %v", pets, err)
			}
			loaded, err := reopened.Load(t.Context(), 101)
			if err != nil || loaded.GameInfo.PetID != pet.PetID {
				t.Fatalf("permanent selection changed: %d %v", loaded.GameInfo.PetID, err)
			}
			// The original permanent collection contract survives release and
			// vests at the next Beijing midnight, without replacing its history.
			release, err := reopened.ReleasePet(t.Context(), 101, pet.PetID)
			if err != nil || !release.Removed {
				t.Fatalf("release=%+v err=%v", release, err)
			}
			var afterAcquired int64
			if err = reopened.db.QueryRow(`SELECT acquired_unix FROM player_pet_codex WHERE uin=101 AND pet_type_id=?`, plan.PetTypeID).Scan(&afterAcquired); err != nil || afterAcquired != acquired {
				t.Fatalf("permanent history lost: before=%d after=%d err=%v", acquired, afterAcquired, err)
			}
			bonuses, err := reopened.PetCodexBonusesAt(t.Context(), 101, time.Now().Add(72*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			for _, collection := range petplan.CodexCollection() {
				if collection.CardItemID == cardID {
					for _, bonus := range collection.Bonuses {
						if bonuses[bonus.Target] != petplan.EffectiveCodexBasisPoints(bonus.Target, bonus.BasisPoints) {
							t.Fatalf("original collection bonus missing after release: %v", bonuses)
						}
					}
				}
			}
		})
	}
}

func TestLuckyPetTenDrawCardsAndReplayStayPermanent(t *testing.T) {
	for _, prizeID := range []string{"night-cat", activities.LuckyStarStarfleecePrizeID} {
		t.Run(prizeID, func(t *testing.T) {
			s := activityTestStore(t, 100000)
			roll := activityPrizeRoll(t, s, activities.LuckyStarID, prizeID)
			at := activityTime(24)
			req := activities.Request{ActivityID: activities.LuckyStarID, Action: "draw", Quantity: 10, RequestID: "permanent-pets-ten"}
			award, err := s.applyActivityAction(t.Context(), 101, req, at, func() (uint32, error) { return roll, nil })
			if err != nil || len(award.Draws) != 10 || award.DurationDays != 0 {
				t.Fatalf("ten draw=%+v err=%v", award, err)
			}
			for _, draw := range award.Draws {
				if draw.PrizeID != prizeID || draw.DurationDays != 0 {
					t.Fatalf("pet award has a term: %+v", draw)
				}
			}
			cardID := award.Draws[0].Reward.Items[0].ItemID
			before, found, err := s.InventoryItem(t.Context(), 101, cardID)
			if err != nil || !found || before.NumOfItem != 10 || before.BuyTime != 0 || before.AvailPeriod != game.LocalPermanentAvailablePeriod {
				t.Fatalf("ten cards not permanent: %+v %v", before, err)
			}
			replay, err := s.ApplyActivityAction(t.Context(), 101, req, at.Add(24*time.Hour))
			if err != nil || !replay.Replayed || replay.State.Balance != 50000 {
				t.Fatalf("replay=%+v err=%v", replay, err)
			}
			after, _, err := s.InventoryItem(t.Context(), 101, cardID)
			if err != nil || before != after {
				t.Fatalf("replay changed permanent cards: %+v %+v %v", before, after, err)
			}
		})
	}
}
