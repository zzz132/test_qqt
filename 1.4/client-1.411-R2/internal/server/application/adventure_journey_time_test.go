package application

import (
	"fmt"
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func journeyBalance(t *testing.T, service *PlayerService, store *persistence.PlayerStore, uin uint32) game.PlayerProfile {
	t.Helper()
	if err := service.UpdateStoredProfile(t.Context(), uin, func(p *game.PlayerProfile) error {
		p.GameInfo.ExtPoint = AdventureProgressionBonusLimit
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRouteJourneySQLiteNineStrictThresholdsAndIdempotency(t *testing.T) {
	for _, route := range []struct {
		id, minutes uint32
		permanent   float64
	}{
		{1, 8, 1}, {2, 8, 2}, {3, 5, 3}, {4, 12, 2},
		{5, 6, 1}, {6, 6, 2}, {7, 6, 1}, {12, 3, 1}, {13, 12, 1.5},
	} {
		for _, delta := range []int{-1, 0, 1} {
			for _, won := range []bool{false, true} {
				t.Run(fmt.Sprintf("route%d/delta%d/won%t", route.id, delta, won), func(t *testing.T) {
					service, store, _ := adventureRewardFixture(t, 1)
					before := journeyBalance(t, service, store, 1)
					elapsed := uint32(int(route.minutes*60_000) + delta)
					request := finalAdventure(1, 7, 100, elapsed, 11_000, won)
					request.Settlement.Reward.RouteID = route.id
					request.Settlement.Reward.AwardMultiplier = route.permanent
					want := uint32(100 * route.permanent)
					if delta > 0 {
						want *= 2
					}
					for range 2 {
						results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
						if err != nil {
							t.Fatal(err)
						}
						after, err := store.Load(t.Context(), 1)
						if err != nil || after.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(want) {
							t.Fatalf("actual reward=%d want%d: %v", after.GameInfo.ExtPoint-before.GameInfo.ExtPoint, want, err)
						}
						if results[1].Profile.GameInfo.ExtPoint != after.GameInfo.ExtPoint || before.GameInfo.Point != after.GameInfo.Point || before.GameInfo.Degree != after.GameInfo.Degree || before.GameInfo.Money != after.GameInfo.Money || !reflect.DeepEqual(before.Inventory, after.Inventory) {
							t.Fatal("projection differs or XP leaked into other balances/items")
						}
					}
				})
			}
		}
	}
}

func TestRouteJourneyDeferredOriginalRouteFinalClockAndNoBootRecovery(t *testing.T) {
	for _, allLeft := range []bool{false, true} {
		t.Run(fmt.Sprintf("all_left_%t", allLeft), func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 2)
			for _, uin := range []uint32{1, 2} {
				journeyBalance(t, service, store, uin)
			}
			deferOne := func(uin uint32) {
				t.Helper()
				r := finalAdventure(uin, 7, 100, 1, 0, false)
				r.Settlement.Reward.Final = false
				r.Settlement.Reward.RouteID, r.Settlement.Reward.AwardMultiplier = 13, 1.5
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{r}); err != nil {
					t.Fatal(err)
				}
			}
			deferOne(1)
			if allLeft {
				deferOne(2)
			}
			pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 7)
			if err != nil || len(pending) == 0 || pending[0].RouteID != 13 || pending[0].AwardMultiplier != 1.5 {
				t.Fatal("route snapshot lost in SQLite", pending, err)
			}
			for _, uin := range []uint32{1, 2} {
				p, err := store.Load(t.Context(), uin)
				if err != nil || p.GameInfo.ExtPoint != AdventureProgressionBonusLimit {
					t.Fatal("departure granted an early award", err)
				}
			}
			newBoot, err := NewPlayerService(store, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := newBoot.FinalizeDeferredAdventureRewards(t.Context(), 7, 720_001, 11_000); err != nil || len(got) != 0 {
				t.Fatal("new boot inferred a live start proof", got, err)
			}
			for range 2 {
				if allLeft {
					_, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 720_001, 11_000)
				} else {
					live := finalAdventure(2, 7, 100, 720_001, 11_000, true)
					live.Settlement.Reward.RouteID, live.Settlement.Reward.AwardMultiplier = 13, 1.5
					_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{live})
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, uin := range []uint32{1, 2} {
					p, loadErr := store.Load(t.Context(), uin)
					if loadErr != nil || p.GameInfo.ExtPoint != AdventureProgressionBonusLimit+300 {
						t.Fatal("original route/final clock/retry mismatch", uin, p.GameInfo.ExtPoint, loadErr)
					}
				}
			}
		})
	}
}

func TestRouteJourneyUnknownMissingClockZeroAndSecondMatch(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	journeyBalance(t, service, store, 1)
	missing := finalAdventure(1, 7, 100, 0, 11_000, true)
	missing.Settlement.Reward.RouteID = 13
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{missing}); err == nil {
		t.Fatal("missing server clock became a valid reward")
	}
	for _, tc := range []struct{ game, route, base, elapsed, want uint32 }{
		{7, 0, 100, 720_001, 100}, {8, 999, 100, 720_001, 100},
		{9, 13, 100, 720_001, 200}, {10, 13, 100, 720_000, 100},
		{11, 13, 0, 720_001, 0},
	} {
		before, _ := store.Load(t.Context(), 1)
		r := finalAdventure(1, tc.game, tc.base, tc.elapsed, 11_000, true)
		r.Settlement.Reward.RouteID = tc.route
		if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{r}); err != nil {
			t.Fatal(err)
		}
		after, err := store.Load(t.Context(), 1)
		if err != nil || after.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(tc.want) {
			t.Fatal("unknown route, zero or subsequent match gained wrong award", tc, after.GameInfo.ExtPoint, err)
		}
	}
}

func TestRouteJourneyLegacyZeroRouteIsNotInferredInEitherFinalizationPath(t *testing.T) {
	for _, allLeft := range []bool{false, true} {
		t.Run(fmt.Sprintf("all_left_%t", allLeft), func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 2)
			for _, uin := range []uint32{1, 2} {
				journeyBalance(t, service, store, uin)
			}
			legacy := finalAdventure(1, 7, 100, 1, 0, false)
			legacy.Settlement.Reward.Final = false // RouteID0 / multiplier1: old unknown escrow.
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{legacy}); err != nil {
				t.Fatal(err)
			}
			known := finalAdventure(2, 7, 100, 720_001, 11_000, false)
			known.Settlement.Reward.RouteID, known.Settlement.Reward.AwardMultiplier = 13, 1.5
			if allLeft {
				known.Settlement.Reward.Final = false
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{known}); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				var err error
				if allLeft {
					_, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 720_001, 11_000)
				} else {
					_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{known})
				}
				if err != nil {
					t.Fatal("legacy unknown route prevented otherwise valid settlement", err)
				}
				for uin, want := range map[uint32]int64{1: 100, 2: 300} {
					p, loadErr := store.Load(t.Context(), uin)
					if loadErr != nil || p.GameInfo.ExtPoint-AdventureProgressionBonusLimit != want {
						t.Fatal("legacy inferred route/duplicate award", uin, p.GameInfo.ExtPoint, want, loadErr)
					}
				}
			}
		})
	}
}

func TestRouteJourneyConflictingKnownRoutesCannotBridgeThroughLegacyZero(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(fmt.Sprintf("pending_%t", pending), func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 3)
			var requests []AdventureSettlementRequest
			for i, route := range []uint32{13, 0, 3} {
				uin := uint32(i + 1)
				journeyBalance(t, service, store, uin)
				r := finalAdventure(uin, 7, 100, 720_001, 11_000, false)
				r.Settlement.Reward.RouteID = route
				if pending && route != 0 {
					r.Settlement.Reward.Final = false
					if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{r}); err != nil {
						t.Fatal(err)
					}
				} else {
					requests = append(requests, r)
				}
			}
			if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err == nil {
				t.Fatal("conflicting server route snapshots passed through route0")
			}
			for uin := uint32(1); uin <= 3; uin++ {
				p, err := store.Load(t.Context(), uin)
				if err != nil || p.GameInfo.ExtPoint != AdventureProgressionBonusLimit {
					t.Fatal("inconsistent snapshots partially credited", uin, err)
				}
			}
		})
	}
}
