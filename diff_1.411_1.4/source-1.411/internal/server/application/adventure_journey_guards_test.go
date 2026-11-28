package application

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestRouteJourneyRejectedRewriteDoesNotPoisonDeferredRetry(t *testing.T) {
	for _, originalRoute := range []uint32{0, 13} {
		t.Run(fmt.Sprint(originalRoute), func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			journeyBalance(t, service, store, 1)
			request := finalAdventure(1, 7, 100, 720_001, 11_000, false)
			request.Settlement.Reward.RouteID = originalRoute
			if originalRoute == 13 {
				request.Settlement.Reward.AwardMultiplier = 1.5
			}
			request.Settlement.Reward.Final = false
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			wrong := finalAdventure(1, 7, 999, 720_001, 11_000, false)
			wrong.Settlement.Reward.Final, wrong.Settlement.Reward.RouteID = false, 3
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{wrong}); err == nil {
				t.Fatal("changed captured route was accepted")
			}
			pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 7)
			if err != nil || len(pending) != 1 || pending[0].RouteID != originalRoute || pending[0].BaseCourage != 100 {
				t.Fatal("durable original capture changed", pending, err)
			}
			for range 2 {
				if _, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 720_001, 11_000); err != nil {
					t.Fatal("rejected capture poisoned original final/retry", err)
				}
			}
			want := int64(100)
			if originalRoute == 13 {
				want = 300
			}
			profile, err := store.Load(t.Context(), 1)
			if err != nil || profile.GameInfo.ExtPoint-AdventureProgressionBonusLimit != want {
				t.Fatal("rejected capture changed award or duplicated it", profile.GameInfo, err)
			}
		})
	}
}

func TestRouteJourneyFailedCaptureRetainsItsOriginalRetryRoute(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 1)
	journeyBalance(t, service, store, 1)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER fail_capture BEFORE UPDATE ON adventure_reward_ledger WHEN NEW.ready=1 BEGIN SELECT RAISE(ABORT,'synthetic capture failure'); END`); err != nil {
		t.Fatal(err)
	}
	request := finalAdventure(1, 7, 100, 720_001, 11_000, false)
	request.Settlement.Reward.RouteID, request.Settlement.Reward.AwardMultiplier, request.Settlement.Reward.Final = 13, 1.5, false
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err == nil {
		t.Fatal("synthetic failure did not fail")
	}
	wrong := finalAdventure(1, 7, 999, 720_001, 11_000, false)
	wrong.Settlement.Reward.RouteID, wrong.Settlement.Reward.Final = 3, false
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{wrong}); err == nil {
		t.Fatal("failed original capture was replaced by another route")
	}
	if _, err = db.Exec(`DROP TRIGGER fail_capture`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.FinalizeDeferredAdventureRewards(t.Context(), 7, 720_001, 11_000); err != nil {
		t.Fatal("original failed capture could not be retried", err)
	}
	profile, err := store.Load(t.Context(), 1)
	if err != nil || profile.GameInfo.ExtPoint != AdventureProgressionBonusLimit+300 {
		t.Fatal("retry lost original base/route", profile.GameInfo, err)
	}
}

func TestRouteJourneyMinimumPenaltyAIncludesNormalTimeAwardAndCaps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance int64
		wantA   uint32
	}{
		{"ordinary_high_balance", AdventureProgressionBonusLimit, 303},
		{"original_low_total_bonus", 1000, 606},
		{"lifetime_cap", game.MaxAdventureExperience - 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			service.gameplayCompatibilityMode = true
			if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error { p.GameInfo.ExtPoint = tc.balance; return nil }); err != nil {
				t.Fatal(err)
			}
			if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
				t.Fatal(err)
			}
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			normal := finalAdventure(1, 77, 101, 720_001, 11_000, true)
			normal.Settlement.Reward.RouteID, normal.Settlement.Reward.AwardMultiplier = 13, 1.5
			if err = prepareAdventureReward(1, &normal.Settlement, true); err != nil {
				t.Fatal(err)
			}
			preview, _, err := ProjectAdventureSettlement(nil, before, normal.Settlement)
			if err != nil || preview.GameInfo.ExtPoint-before.GameInfo.ExtPoint != int64(tc.wantA) {
				t.Fatal("normal preview is not requested forest/time reward", preview.GameInfo, err)
			}
			proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1800, 42, time.Second)
			if !ok {
				t.Fatal("actual forest policy missing")
			}
			if err = service.RecordMinimumVictoryStage(t.Context(), 1, proof); err != nil {
				t.Fatal(err)
			}
			penalized := finalAdventure(1, 77, 101, 720_001, 11_000, true)
			penalized.Settlement.Reward.RouteID, penalized.Settlement.Reward.AwardMultiplier = 13, 1.5
			penalized.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized})
			if err != nil {
				t.Fatal(err)
			}
			r := results[1].AdventureReward
			if r == nil || r.NormalFinalExperience != tc.wantA || r.RequestedDeduction != uint64(tc.wantA)*10 || r.BalanceBefore != tc.balance {
				t.Fatal("minimum A did not equal normal actual credit", r)
			}
			wantBalance := max(game.MinAdventureExperience, tc.balance-int64(tc.wantA)*10)
			for range 2 {
				if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized}); err != nil {
					t.Fatal(err)
				}
				after, err := store.Load(t.Context(), 1)
				if err != nil || after.GameInfo.ExtPoint != wantBalance || after.GameInfo.Point != before.GameInfo.Point || after.GameInfo.Money != before.GameInfo.Money || after.BanActive(time.Now()) {
					t.Fatal("A audit/retry or unrelated balance changed", after.GameInfo, err)
				}
			}
		})
	}
}
