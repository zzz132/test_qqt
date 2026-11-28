package application

import (
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func minimumPenaltyRequest(t *testing.T, base, whole uint32, multiplier float64, won bool) AdventureSettlementRequest {
	t.Helper()
	request := finalAdventure(1, 77, base, whole, 1, won)
	proof, valid := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
	if !valid {
		t.Fatal("original map threshold missing")
	}
	request.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
	request.Settlement.Reward.AwardMultiplier = multiplier
	return request
}

func TestMinimumVictoryChargesActualNormalFinalXPWithoutRestoringOtherPolicies(t *testing.T) {
	for _, tc := range []struct {
		name        string
		base, whole uint32
		multiplier  float64
		balance     int64
		normal      uint32
		applied     uint64
	}{
		{"low_progression_bonus_is_actual_xp", 100, 90000, 1, 100000, 200, 2000},
		{"round_before_existing_progression_bonus", 101, 90000, 1.5, 100000, 302, 3020},
		{"short_run_normal_time_factor_only", 100, 1000, 1, 100000, 60, 600},
		{"GM_factor_unchanged", 101, 1000, 6, 100000, 362, 3620},
		{"zero_award_not_fabricated", 0, 90000, 6, 100000, 0, 0},
		{"negative_balance_remains_debt", 100, 90000, 1, 0, 200, 2000},
		{"existing_signed_floor", 100, 90000, 1, game.MinAdventureExperience + 5, 200, 5},
		{"already_capped_normal_credit_zero", 100, 90000, 1, game.MaxAdventureExperience, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 2)
			service.gameplayCompatibilityMode = true // All old tiers remain suppressed.
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			before.GameInfo.ExtPoint = tc.balance
			before.GameInfo.Money = 10000
			if err = store.Save(t.Context(), 1, before); err != nil {
				t.Fatal(err)
			}
			request := minimumPenaltyRequest(t, tc.base, tc.whole, tc.multiplier, true)
			captureMinimumFixture(t, service, request)
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			got := results[1]
			if got.Profile.GameInfo.ExtPoint != tc.balance-int64(tc.applied) || got.Profile.GameInfo.Point != before.GameInfo.Point ||
				got.Profile.GameInfo.Money != before.GameInfo.Money || got.Profile.BanActive(time.Now()) {
				t.Fatal("wrong actual balance, extra money punishment or account ban", got.Profile.GameInfo)
			}
			entries, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(entries) != 1 || entries[0].Kind != "minimum_victory" || entries[0].UIN != 1 {
				t.Fatal("atomic GM evidence missing", entries, err)
			}
			var audit persistence.MinimumVictoryPenaltyAudit
			if err = json.Unmarshal(entries[0].Evidence, &audit); err != nil {
				t.Fatal(err)
			}
			if audit.NormalFinalAward != tc.normal || audit.NormalCredit != 0 || audit.RequestedDeduction != uint64(tc.normal)*10 ||
				audit.AppliedDeduction != tc.applied || audit.BalanceBefore != tc.balance || audit.BalanceAfter != got.Profile.GameInfo.ExtPoint ||
				len(audit.Stages) != 1 || audit.Stages[0].MinimumMS != 9000 || audit.Stages[0].ElapsedNS != int64(time.Second) {
				t.Fatal("audit hid amount/time/baseline facts", audit)
			}
			if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			replayed, _ := store.Load(t.Context(), 1)
			repeated, _ := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			peer, _ := store.Load(t.Context(), 2)
			if replayed.GameInfo != got.Profile.GameInfo || len(repeated) != 1 || peer.GameInfo.ExtPoint != 100000 {
				t.Fatal("replay charged/notified twice or touched another account")
			}
		})
	}
}

func TestMinimumVictoryLossAndProoflessShortVictoryDoNotRestoreLegacyPenalty(t *testing.T) {
	for _, won := range []bool{false, true} {
		service, store, _ := adventureRewardFixture(t, 1)
		service.gameplayCompatibilityMode = true
		request := minimumPenaltyRequest(t, 100, 1000, 1, won)
		if won {
			request.Settlement.Reward.MinimumVictoryEvidence = nil
		}
		captureMinimumFixture(t, service, request)
		results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
		if err != nil {
			t.Fatal(err)
		}
		if results[1].Profile.GameInfo.ExtPoint != 100060 || results[1].AdventureReward.DeductedExperience != 0 {
			t.Fatal("loss or no-proof short victory was punished")
		}
		events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
		if err != nil || len(events) != 0 {
			t.Fatal("non-penalty generated a GM punishment notice")
		}
	}
}

func TestMinimumVictoryEvidenceFailureRollsBackBalanceAndRetryIsOnce(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 1)
	service.gameplayCompatibilityMode = true
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER fail_minimum_evidence BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'injected evidence failure'); END`); err != nil {
		t.Fatal(err)
	}
	request := minimumPenaltyRequest(t, 100, 90000, 1, true)
	captureMinimumFixture(t, service, request)
	if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err == nil {
		t.Fatal("evidence failure was silently acknowledged")
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.GameInfo.ExtPoint != 100000 {
		t.Fatal("penalty committed without evidence")
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM adventure_reward_ledger WHERE finalized=1`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failure sealed a final reward", count, err)
	}
	if _, err = db.Exec(`DROP TRIGGER fail_minimum_evidence`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errors := make(chan error, 12)
	for n := 0; n < 12; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	profile, _ = store.Load(t.Context(), 1)
	events, _ := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if profile.GameInfo.ExtPoint != 98000 || len(events) != 1 {
		t.Fatal("concurrent retry repeated a charge/GM notice", profile.GameInfo.ExtPoint, len(events))
	}
}
