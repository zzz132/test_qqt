package application

import (
	"math"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestSignedCouragePenaltyThenOrdinaryAdventureRepaysAndRetryIsIdempotent(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	_, err := service.UpdateProfile(t.Context(), 1, func(profile *game.PlayerProfile) error {
		profile.GameInfo.ExtPoint = 100
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request := finalAdventure(1, 7, 1000, 40000, 5000, true) // Existing 100x time penalty.
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil || result[1].Profile.GameInfo.ExtPoint != -99900 || result[1].AdventureReward.DeductedCourage != 100000 {
		t.Fatalf("penalty should record actual signed deduction: %+v, %v", result, err)
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
		t.Fatal(err)
	}
	for _, next := range []struct {
		id   uint32
		base uint32
		want int64
	}{{8, 24950, -50000}, {9, 25000, 0}, {10, 573, 1146}} {
		result, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, next.id, next.base, 40000, 11000, true)})
		if err != nil || result[1].Profile.GameInfo.ExtPoint != next.want || result[1].Progression.AppliedPoints != next.base*2 {
			t.Fatalf("ordinary award did not repay debt: %+v, %v", result, err)
		}
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.Point != 100000 || profile.GameInfo.Degree != game.CompetitiveRankForPoints(100000).Degree {
		t.Fatal("adventure affected competitive points or level")
	}
}

func TestSignedCouragePenaltyProductSaturatesWithoutWrap(t *testing.T) {
	for _, balance := range []int64{game.MinAdventureExperience, -1000, 0, game.MaxAdventureExperience} {
		if got := subtractAdventurePenalty(balance, math.MaxUint32, math.MaxUint32); got != game.MinAdventureExperience {
			t.Fatalf("wide product wrapped at %d: %d", balance, got)
		}
	}
	if got := subtractAdventurePenalty(-1000, 50, 2); got != -1100 {
		t.Fatalf("existing debt was reset instead of deducted: %d", got)
	}
}

func TestSignedCourageConcurrentAccountChangesRetainDebtAndAwards(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	_, err := service.UpdateProfile(t.Context(), 1, func(profile *game.PlayerProfile) error {
		profile.GameInfo.ExtPoint = -5000
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for i := 0; i < 12; i++ {
		wait.Add(2)
		go func(id uint32) {
			defer wait.Done()
			_, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(1, id, 100, 40000, 11000, true)})
			if err != nil {
				t.Error(err)
			}
		}(uint32(100 + i))
		go func() {
			defer wait.Done()
			_, err := service.UpdateProfile(t.Context(), 1, func(profile *game.PlayerProfile) error {
				profile.GameInfo.ExtPoint -= 10
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.ExtPoint != -2720 || profile.GameInfo.Point != 100000 {
		t.Fatalf("concurrent penalties / awards lost a mutation: %+v, %v", profile.GameInfo, err)
	}
}
