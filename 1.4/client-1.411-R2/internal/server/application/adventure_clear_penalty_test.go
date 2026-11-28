package application

import (
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"qqtang/internal/server/persistence"
)

func TestAdventureFailedRunNeverReceivesClearTimePenalty(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 1)
	request := finalAdventure(1, 77, 100, 1000, 1, false)
	result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil {
		t.Fatal(err)
	}
	if got := result[1].Profile.GameInfo.ExtPoint; got != 100060 {
		t.Fatalf("failure received a clear-time deduction: got %d, want 100060", got)
	}
}

func TestAdventureClearPenaltyIsNegativeTenNormalAwardsOnce(t *testing.T) {
	for _, tc := range []struct {
		name          string
		base, elapsed uint32
		multiplier    float64
		won           bool
		wantDelta     int64
	}{
		{"win", 100, 90000, 1, true, -1000},
		{"all_bonuses_and_round_once", 101, 90000, 1.5, true, -1510},
		{"short_win_overrides_old_100x", 100, 1000, 1, true, -300},
		{"short_route_bonus", 101, 1000, 6, true, -1810},
		{"loss_even_with_prior_fast_stage", 100, 90000, 3, false, 600},
		{"short_loss", 100, 1000, 3, false, 180},
		{"zero", 0, 90000, 6, true, 0},
		{"wide_product_signed_debt", math.MaxUint32, 90000, 6, true, -int64(math.MaxUint32) * 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, path := adventureRewardFixture(t, 1)
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			request := finalAdventure(1, 77, tc.base, tc.elapsed, 1, tc.won)
			request.Settlement.Reward.ClearTimeViolated = true
			request.Settlement.Reward.AwardMultiplier = tc.multiplier
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			want := before.GameInfo.ExtPoint + tc.wantDelta
			if got.GameInfo.ExtPoint != want || got.GameInfo.Point != before.GameInfo.Point || got.GameInfo.Money != before.GameInfo.Money || got.BanActive(time.Now()) {
				t.Fatalf("wrong balances/ban: %+v want courage %d", got, want)
			}
			reward := results[1].AdventureReward
			if tc.won && (reward.ExperienceMultiplier != 10 || reward.CourageMultiplier != 0 || reward.AwardedExperience != 0 || reward.DeductedExperience != uint64(-tc.wantDelta)) {
				t.Fatalf("wrong penalty audit %+v", reward)
			}
			if !tc.won && (reward.ExperienceMultiplier != 0 || reward.CourageMultiplier != 0 || reward.DeductedExperience != 0) {
				t.Fatalf("loss penalized %+v", reward)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var violation, multiplier, deducted int64
			if err := db.QueryRow(`SELECT clear_time_violated,experience_multiplier,deducted_experience FROM adventure_reward_ledger WHERE game_id=77 AND uin=1 AND finalized=1`).Scan(&violation, &multiplier, &deducted); err != nil {
				t.Fatal(err)
			}
			if violation != 1 || multiplier != int64(reward.ExperienceMultiplier) || deducted != int64(reward.DeductedExperience) {
				t.Fatal("durable audit lost penalty", violation, multiplier, deducted)
			}
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			replayed, err := store.Load(t.Context(), 1)
			if err != nil || replayed.GameInfo.ExtPoint != want {
				t.Fatal("duplicate charged again", replayed.GameInfo, err)
			}
		})
	}
}

func TestAdventureClearPenaltyDeferredLossAndCapturedVictory(t *testing.T) {
	for _, allOffline := range []bool{false, true} {
		t.Run(fmt.Sprint(allOffline), func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 3)
			for _, uin := range []uint32{1, 2, 3} {
				if !allOffline && uin == 1 {
					continue
				} // The active winner has not already left/settled its stage.
				request := finalAdventure(uin, 77, 100, 90000, 1, uin != 2)
				request.Settlement.Reward.Final = false
				request.Settlement.Reward.ClearTimeViolated = true
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
					t.Fatal(err)
				}
			}
			pending, err := store.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 77)
			wantPending := 2
			if allOffline {
				wantPending = 3
			}
			if err != nil || len(pending) != wantPending || !pending[0].ClearTimeViolated {
				t.Fatal("escrow lost evidence", pending, err)
			}
			if allOffline {
				_, err = service.FinalizeDeferredAdventureRewards(t.Context(), 77, 90000, 1, true)
			} else {
				request := finalAdventure(1, 77, 100, 90000, 1, true)
				request.Settlement.Reward.ClearTimeViolated = true
				_, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			}
			if err != nil {
				t.Fatal(err)
			}
			for uin, want := range map[uint32]int64{1: 99000, 2: 100200, 3: 99000} {
				got, err := store.Load(t.Context(), uin)
				if err != nil || got.GameInfo.ExtPoint != want || got.BanActive(time.Now()) {
					t.Fatal("departure/outcome mismatch", uin, got.GameInfo, err)
				}
			}
		})
	}
}

func TestAdventureClearPenaltyRollbackWithAudit(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fail_clear_penalty BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{finalAdventure(1, 77, 100, 90000, 1, true), finalAdventure(2, 77, 100, 90000, 1, true)}
	for _, request := range requests {
		request.Settlement.Reward.ClearTimeViolated = true
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err == nil {
		t.Fatal("SQL failure ignored")
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.ExtPoint != 100000 {
			t.Fatal("partial deduction", uin, err)
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial audit", count, err)
	}
	if _, err := db.Exec(`DROP TRIGGER fail_clear_penalty`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := store.Load(t.Context(), uin)
		if err != nil || profile.GameInfo.ExtPoint != 99000 {
			t.Fatal("retry deduction", uin, err)
		}
	}
}

// This table predates the new column. Reopening a synthetic legacy database
// must preserve its old records and never invent a retrospective punishment.
func TestAdventureClearPenaltyLedgerUpgradePreservesOldRows(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 1)
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE adventure_reward_ledger DROP COLUMN clear_time_violated`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	upgraded, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	rows, err := upgraded.PendingAdventureRewards(t.Context(), service.rewardRunNonce, 77)
	if err != nil || len(rows) != 1 || rows[0].ClearTimeViolated || rows[0].UIN != 1 {
		t.Fatal(rows, err)
	}
}
