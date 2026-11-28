package application

import (
	"fmt"
	"testing"
)

func TestAdventureRouteBonusesApplyOnlyToAwardsAndPreserveCompetitiveExperience(t *testing.T) {
	for _, multiplier := range []float64{1, 1.5, 2, 3, 4, 6} {
		for _, test := range []struct {
			name                  string
			whole, stage, balance uint32
			won                   bool
		}{
			{"normal_win", 90_000, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"normal_loss", 90_000, 11_000, 100_000 + 2*uint32(101*multiplier), false},
			// Duration bonuses are retired; route and low-balance rewards remain.
			{"long_win", 600_001, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"long_win_at25", 1_500_000, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"long_win_at50", 3_000_000, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"long_win_at80", 4_800_000, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"short_reduction", 39_999, 11_000, 100_000 + 2*uint32(101*multiplier*30/100), true},
			{"full_at_40_seconds", 40_000, 11_000, 100_000 + 2*uint32(101*multiplier), true},
			{"short_win_penalty", 34_000, 11_000, 99_899, true},
			{"fast_stage_penalty", 90_000, 8_000, 98_990, true},
			{"five_second_stage_penalty", 90_000, 5_000, 89_900, true},
			{"five_second_stage_loss", 90_000, 5_000, 100_000 + 2*uint32(101*multiplier), false},
		} {
			t.Run(fmt.Sprintf("%s/x%g", test.name, multiplier), func(t *testing.T) {
				service, store, _ := adventureRewardFixture(t, 1)
				before, _ := store.Load(t.Context(), 1)
				request := finalAdventure(1, 7, 101, test.whole, test.stage, test.won)
				request.Settlement.Reward.AwardMultiplier = multiplier
				results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
				if err != nil {
					t.Fatal(err)
				}
				got, err := store.Load(t.Context(), 1)
				if err != nil || got.GameInfo.ExtPoint != int64(test.balance) {
					t.Fatal(got.GameInfo, err, "want", test.balance)
				}
				if got.GameInfo.Point != before.GameInfo.Point || got.GameInfo.Degree != before.GameInfo.Degree {
					t.Fatal("courage changed competitive balance")
				}
				if results[1].Profile.GameInfo.ExtPoint != got.GameInfo.ExtPoint {
					t.Fatal("projection and durable balance differ")
				}
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
					t.Fatal(err)
				}
				replayed, _ := store.Load(t.Context(), 1)
				if replayed.GameInfo.ExtPoint != got.GameInfo.ExtPoint {
					t.Fatal("replay credited bonus twice")
				}
			})
		}
	}
}

func TestDepartedAdventurePlayerRetainsOriginalRouteBonus(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 2)
	departed := finalAdventure(1, 7, 100, 0, 0, false)
	departed.Settlement.Reward.Final = false
	departed.Settlement.Reward.AwardMultiplier = 6
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{departed}); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 7)
	if err != nil || len(pending) != 1 || pending[0].AwardMultiplier != 6 {
		t.Fatal(pending, err)
	}
	if got, _ := store.Load(t.Context(), 1); got.GameInfo.ExtPoint != 100_000 {
		t.Fatal("pending departure was credited early")
	}
	remaining := finalAdventure(2, 7, 200, 90_000, 11_000, true)
	remaining.Settlement.Reward.AwardMultiplier = 6
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{remaining}); err != nil {
		t.Fatal(err)
	}
	for uin, want := range map[uint32]int64{1: 101_200, 2: 102_400} {
		got, err := store.Load(t.Context(), uin)
		if err != nil || got.GameInfo.ExtPoint != want || got.GameInfo.Point != 100_000 {
			t.Fatal(uin, got.GameInfo, err)
		}
	}
	// New map bonuses must not bypass the ordinary pig's absolute zero result.
	pig := finalAdventure(1, 8, 0, 90_000, 11_000, true)
	pig.Settlement.Reward.AwardMultiplier = 6
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{pig}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Load(t.Context(), 1); got.GameInfo.ExtPoint != 101_200 {
		t.Fatal("zero courage earned a map bonus")
	}
}
