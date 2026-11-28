package application

import (
	"database/sql"
	"fmt"
	"testing"

	"qqtang/internal/server/persistence"
)

func TestGameplayCompatibilityAdventureFinalAndDeferredSink(t *testing.T) {
	for _, compatibility := range []bool{false, true} {
		for _, deferred := range []bool{false, true} {
			t.Run(fmt.Sprintf("compat_%t/deferred_%t", compatibility, deferred), func(t *testing.T) {
				_, store, path := adventureRewardFixture(t, 1)
				service, err := NewPlayerService(store, nil, compatibility)
				if err != nil {
					t.Fatal(err)
				}
				if err = service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}}); err != nil {
					t.Fatal(err)
				}
				request := finalAdventure(1, 7, 100, 1000, 1, true)
				request.Settlement.Reward.ClearTimeViolated = true
				// Derived fields from a retained request are recomputed at the sink.
				request.Settlement.Reward.ExperienceMultiplier = 60
				request.Settlement.Reward.CourageMultiplier = 100
				request.Settlement.Reward.DeductedExperience = 999
				request.Settlement.Reward.DeductedCourage = 999
				if deferred {
					request.Settlement.Reward.Final = false
					if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
						t.Fatal(err)
					}
				}
				var results map[uint32]SettlementResult
				if deferred {
					results, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 1000, 1, true)
				} else {
					results, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
				}
				if err != nil {
					t.Fatal(err)
				}
				reward := results[1].AdventureReward
				if reward == nil || reward.WholeElapsedMS != 1000 || reward.ShortestStageMS != 1 {
					t.Fatalf("real clocks lost: %+v", reward)
				}
				if compatibility {
					if reward.ExperienceMultiplier != 0 || reward.CourageMultiplier != 0 || reward.DeductedExperience != 0 || reward.DeductedCourage != 0 || results[1].Profile.GameInfo.ExtPoint <= 100000 {
						t.Fatalf("behavior penalty survived final application sink: %+v", results[1])
					}
				} else if reward.ExperienceMultiplier != 10 || reward.DeductedExperience == 0 || results[1].Profile.GameInfo.ExtPoint >= 100000 {
					t.Fatalf("strict default changed: %+v", results[1])
				}
				before := results[1].Profile.GameInfo
				if deferred {
					_, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 1000, 1, true)
				} else {
					_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
				}
				if err != nil {
					t.Fatal(err)
				}
				profile, err := store.Load(t.Context(), 1)
				if err != nil || profile.GameInfo != before {
					t.Fatalf("replay changed balances: %+v %v", profile.GameInfo, err)
				}
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var count, elapsed, shortest int
				if err = db.QueryRow(`SELECT COUNT(*),whole_elapsed_ms,shortest_stage_ms FROM adventure_reward_ledger WHERE finalized=1`).Scan(&count, &elapsed, &shortest); err != nil || count != 1 || elapsed != 1000 || shortest != 1 {
					t.Fatalf("ledger identity/real clocks changed: %d %d %d %v", count, elapsed, shortest, err)
				}
			})
		}
	}
}

func TestGameplayCompatibilityAdventureCapturedRetry(t *testing.T) {
	_, store, path := adventureRewardFixture(t, 2)
	service, err := NewPlayerService(store, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7}}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER compat_retry BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'temporary'); END`); err != nil {
		t.Fatal(err)
	}
	departure := finalAdventure(2, 7, 50, 1000, 1, true)
	departure.Settlement.Reward.Final = false
	departure.Settlement.Reward.ClearTimeViolated = true
	departure.Settlement.CollectedItems = map[uint32]uint32{99: 1}
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{departure}); err == nil {
		t.Fatal("temporary failure was hidden")
	}
	final := finalAdventure(1, 7, 100, 1000, 1, true)
	final.Settlement.Reward.ClearTimeViolated = true
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{final}); err == nil {
		t.Fatal("final ignored failed escrow")
	}
	if _, err = db.Exec(`DROP TRIGGER compat_retry`); err != nil {
		t.Fatal(err)
	}
	results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{final})
	if err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{1, 2} {
		reward := results[uin].AdventureReward
		if reward == nil || reward.ExperienceMultiplier != 0 || reward.CourageMultiplier != 0 || reward.DeductedExperience != 0 || reward.DeductedCourage != 0 || results[uin].Profile.GameInfo.ExtPoint <= 100000 {
			t.Fatalf("captured retry was penalized: %+v", results[uin])
		}
	}
	if _, err = service.FinalizeDeferredAdventureRewards(t.Context(), 7, 1000, 1, true); err != nil {
		t.Fatal(err)
	}
	item, found, err := store.InventoryItem(t.Context(), 2, 99)
	if err != nil || !found || item.NumOfItem != 1 {
		t.Fatalf("retry lost/duplicated original item: %+v %v", item, err)
	}
}
