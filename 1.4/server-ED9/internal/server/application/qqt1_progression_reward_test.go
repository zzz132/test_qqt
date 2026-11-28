package application

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestProgressionBonusStrictThresholdsAndOverflow(t *testing.T) {
	for _, tc := range []struct {
		balance     int64
		award, want uint32
	}{
		{-100, 17, 34}, {0, 17, 34}, {999_999_999, 17, 34},
		{1_000_000_000, 17, 17}, {1_000_000_001, 17, 17},
		{0, 0, 0}, {0, math.MaxUint32, math.MaxUint32},
	} {
		t.Run(fmt.Sprintf("adventure_%d_%d", tc.balance, tc.award), func(t *testing.T) {
			if got := AdventureProgressionReward(tc.balance, tc.award); got != tc.want {
				t.Fatalf("award %d want %d", got, tc.want)
			}
		})
	}
	for _, tc := range []struct{ balance, award, scene, want uint32 }{
		{0, 120, 20, 220}, {999_999, 120, 20, 220},
		{1_000_000, 120, 20, 120}, {1_000_001, 120, 20, 120},
		{0, 20, 20, 20}, {0, 0, 20, 0}, {0, 20, 30, 20},
		{0, math.MaxUint32, 1, math.MaxUint32},
	} {
		t.Run(fmt.Sprintf("competitive_%d_%d_%d", tc.balance, tc.award, tc.scene), func(t *testing.T) {
			if got := CompetitiveProgressionReward(tc.balance, tc.award, tc.scene); got != tc.want {
				t.Fatalf("award %d want %d", got, tc.want)
			}
		})
	}
}

func TestProgressionBonusAdventureCrossingReplayAndPenaltySQLite(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error {
		p.GameInfo.ExtPoint = 999_999_900
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, stage, award uint32
		balance          int64
	}{
		{1, 11_000, 200, 1_000_000_100},
		{2, 11_000, 100, 1_000_000_200},
		{3, 5_000, 0, 999_990_200}, // penalty remains 100*100, not doubled
		{4, 11_000, 200, 999_990_400},
	} {
		request := finalAdventure(1, tc.id, 100, 90_000, tc.stage, true)
		for replay := 0; replay < 2; replay++ {
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			if results[1].Profile.GameInfo.ExtPoint != tc.balance || results[1].Profile.GameInfo.Point != 100_000 {
				t.Fatalf("game %d replay %d: %+v", tc.id, replay, results[1])
			}
			if replay == 0 && results[1].Progression.AppliedPoints != tc.award {
				t.Fatalf("receipt: %+v", results[1].Progression)
			}
		}
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.ExtPoint != 999_990_400 {
		t.Fatal(profile.GameInfo, err)
	}
}

func TestProgressionBonusCompetitiveFreshBalanceSceneAndConcurrentCrossing(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error {
		p.GameInfo.Point = 999_900
		p.GameInfo, _ = game.ApplyCompetitiveExperience(p.GameInfo, 0)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	request := func(id uint32) CompetitiveSettlementRequest {
		return CompetitiveSettlementRequest{UIN: 1, Settlement: CompetitiveSettlement{
			Result: game.GameResultWin, Points: 120, ScenePoints: 20, PetRound: PetRoundSettlement{GameID: id},
		}}
	}
	var wg sync.WaitGroup
	for _, id := range []uint32{1, 2} {
		wg.Go(func() {
			if _, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{request(id)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	// The first 100 reward points double; both 20-point pickups stay unchanged.
	// The next round sees the committed million-point balance and awards 120.
	for _, id := range []uint32{1, 2} {
		r, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{request(id)})
		if err != nil || r[1].Progression.AppliedPoints != 0 {
			t.Fatal(r, err)
		}
	}
	p, err := store.Load(t.Context(), 1)
	if err != nil || p.GameInfo.Point != 1_000_240 || p.GameInfo.ExtPoint != 100_000 || p.GameInfo.WinNum != 2 {
		t.Fatal(p.GameInfo, err)
	}
}

func TestProgressionBonusDailyLimitStillCapsFinalAward(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	store.SetCompetitiveDailyExperienceLimit(func() uint32 { return 150 })
	for _, tc := range []struct{ id, want uint32 }{{1, 150}, {2, 0}} {
		r, err := service.ApplyCompetitiveSettlements(t.Context(), []CompetitiveSettlementRequest{{UIN: 1, Settlement: CompetitiveSettlement{
			Result: game.GameResultWin, Points: 120, ScenePoints: 20, PetRound: PetRoundSettlement{GameID: tc.id},
		}}})
		if err != nil || r[1].Progression.AppliedPoints != tc.want || r[1].Profile.GameInfo.Point != 100_150 {
			t.Fatal(r, err)
		}
	}
}

func TestProgressionBonusDeferredAdventureUsesBalanceAtFinalCredit(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 2)
	deferred := finalAdventure(1, 88, 100, 90_000, 11_000, false)
	deferred.Settlement.Reward.Final = false
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{deferred}); err != nil {
		t.Fatal(err)
	}
	if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error {
		p.GameInfo.ExtPoint = 1_000_000_000
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{finalAdventure(2, 88, 100, 90_000, 11_000, true)})
	if err != nil || r[1].Progression.AppliedPoints != 100 || r[2].Progression.AppliedPoints != 200 {
		t.Fatal("departed account used stale threshold", r, err)
	}
	p, err := store.Load(t.Context(), 1)
	if err != nil || p.GameInfo.ExtPoint != 1_000_000_100 {
		t.Fatal(p.GameInfo, err)
	}
}
