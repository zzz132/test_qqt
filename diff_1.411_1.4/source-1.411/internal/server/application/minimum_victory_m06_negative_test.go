package application

// M06 candidate only. Requires QQ3 minimum_victory implementation and the
// existing synthetic adventureRewardFixture/finalAdventure helpers.
// This file has NOT been compiled or run by the MCP worker.

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func m06MinimumRequest(t *testing.T, uin, base uint32) AdventureSettlementRequest {
	t.Helper()
	request := finalAdventure(uin, 77, base, 90000, 1, true)
	proof, valid := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
	if !valid {
		t.Fatal("audited 1601 threshold unavailable")
	}
	request.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
	return request
}

// The owner's existing test fails the evidence insert. This complementary
// failure occurs AFTER both evidence inserts and the first account's write.
func TestM06MinimumVictoryLateProfileFailureRollsBackEvidenceAndParty(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	service.gameplayCompatibilityMode = true
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER m06_fail_second_profile BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'M06 late synthetic failure'); END")
	if err != nil {
		t.Fatal(err)
	}
	requests := []AdventureSettlementRequest{
		m06MinimumRequest(t, 1, 100), m06MinimumRequest(t, 2, 100),
	}
	captureMinimumFixture(t, service, requests...)
	if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err == nil {
		t.Fatal("late profile write failure was acknowledged as success")
	}
	for _, uin := range []uint32{1, 2} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != 100000 || profile.GameInfo.Point != 100000 {
			t.Fatalf("partial party commit uin=%d profile=%+v error=%v", uin, profile.GameInfo, loadErr)
		}
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatalf("orphan GM evidence escaped rollback: events=%+v error=%v", events, err)
	}
	var finals int
	if err = db.QueryRow("SELECT count(*) FROM adventure_reward_ledger WHERE finalized=1").Scan(&finals); err != nil || finals != 0 {
		t.Fatalf("final receipt escaped rollback: count=%d error=%v", finals, err)
	}
	if _, err = db.Exec("DROP TRIGGER m06_fail_second_profile"); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if _, err = service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
			t.Fatal(err)
		}
	}
	events, err = store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 2 || events[0].ID == events[1].ID {
		t.Fatalf("expected one distinct durable event per account: %+v %v", events, err)
	}
	for _, uin := range []uint32{1, 2} {
		profile, loadErr := store.Load(t.Context(), uin)
		if loadErr != nil || profile.GameInfo.ExtPoint != 98000 || profile.GameInfo.Point != 100000 || profile.BanActive(time.Now()) {
			t.Fatalf("retry changed amount, competitive XP or ban state uin=%d: %+v %v", uin, profile.GameInfo, loadErr)
		}
	}
}

// A well-formed stage proof must not turn a foreign account/game into an
// authorized target. Invalid requests must leave both profiles and feed alone.
func TestM06MinimumVictoryMisboundRequestLeavesNoMutation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*AdventureSettlementRequest)
	}{
		{"reward_uin_is_another_account", func(r *AdventureSettlementRequest) { r.Settlement.Reward.UIN = 2 }},
		{"proof_is_another_game", func(r *AdventureSettlementRequest) { r.Settlement.Reward.MinimumVictoryEvidence[0].GameID++ }},
		{"outer_game_is_another_game", func(r *AdventureSettlementRequest) { r.Settlement.Reward.GameID++ }},
		{"changed_frozen_policy", func(r *AdventureSettlementRequest) {
			r.Settlement.Reward.MinimumVictoryEvidence[0].PolicySHA256 = "unknown"
		}},
		{"duplicate_stage", func(r *AdventureSettlementRequest) {
			r.Settlement.Reward.MinimumVictoryEvidence = append(r.Settlement.Reward.MinimumVictoryEvidence, r.Settlement.Reward.MinimumVictoryEvidence[0])
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 2)
			service.gameplayCompatibilityMode = true
			before := make(map[uint32]game.GameInfo)
			for _, uin := range []uint32{1, 2} {
				profile, err := store.Load(t.Context(), uin)
				if err != nil {
					t.Fatal(err)
				}
				before[uin] = profile.GameInfo
			}
			request := m06MinimumRequest(t, 1, 100)
			captureMinimumFixture(t, service, request)
			tc.mutate(&request)
			if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err == nil {
				t.Fatal("misbound minimum-victory proof accepted")
			}
			for _, uin := range []uint32{1, 2} {
				profile, err := store.Load(t.Context(), uin)
				if err != nil || !reflect.DeepEqual(profile.GameInfo, before[uin]) {
					t.Fatalf("invalid request changed uin=%d: %+v %v", uin, profile.GameInfo, err)
				}
			}
			events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 0 {
				t.Fatalf("invalid request emitted evidence: %+v %v", events, err)
			}
		})
	}
}

// A is measured from the ordinary production award path on a separate
// synthetic account store; no copied bonus formula acts as the oracle here.
func TestM06MinimumVictoryNormalControlMaxUint32AndCap(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance int64
		base    uint32
		wantA   uint64
	}{
		{"max_u32_does_not_overflow_x10", 100000, ^uint32(0), uint64(^uint32(0))},
		{"positive_cap_only_seven_credit", game.MaxAdventureExperience - 7, 100, 7},
		{"already_at_debt_floor", game.MinAdventureExperience, 100, 200},
		{"huge_award_saturates_actual_debt", game.MinAdventureExperience + 5, ^uint32(0), uint64(^uint32(0))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			normalService, normalStore, _ := adventureRewardFixture(t, 1)
			penaltyService, penaltyStore, _ := adventureRewardFixture(t, 1)
			normalService.gameplayCompatibilityMode = true
			penaltyService.gameplayCompatibilityMode = true
			for _, store := range []*persistence.PlayerStore{normalStore, penaltyStore} {
				profile, err := store.Load(t.Context(), 1)
				if err != nil {
					t.Fatal(err)
				}
				profile.GameInfo.ExtPoint = tc.balance
				if err = store.Save(t.Context(), 1, profile); err != nil {
					t.Fatal(err)
				}
			}
			normal := m06MinimumRequest(t, 1, tc.base)
			normal.Settlement.Reward.MinimumVictoryEvidence = nil
			positive, err := normalService.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{normal})
			if err != nil {
				t.Fatal(err)
			}
			a := uint64(positive[1].Profile.GameInfo.ExtPoint - tc.balance)
			if a != tc.wantA {
				t.Fatalf("normal control A=%d want=%d", a, tc.wantA)
			}
			penaltyRequest := m06MinimumRequest(t, 1, tc.base)
			captureMinimumFixture(t, penaltyService, penaltyRequest)
			negative, err := penaltyService.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penaltyRequest})
			if err != nil {
				t.Fatal(err)
			}
			requested := 10 * a
			applied := min(requested, uint64(tc.balance-game.MinAdventureExperience))
			got := negative[1].Profile
			if got.GameInfo.ExtPoint != tc.balance-int64(applied) || got.GameInfo.Point != 100000 || got.BanActive(time.Now()) {
				t.Fatalf("bad bounded replacement: profile=%+v A=%d requested=%d applied=%d", got.GameInfo, a, requested, applied)
			}
			events, err := penaltyStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(events) != 1 {
				t.Fatalf("missing event: %+v %v", events, err)
			}
			var audit persistence.MinimumVictoryPenaltyAudit
			if err = json.Unmarshal(events[0].Evidence, &audit); err != nil {
				t.Fatal(err)
			}
			if uint64(audit.NormalFinalAward) != a || audit.RequestedDeduction != requested || audit.AppliedDeduction != applied ||
				audit.NormalCredit != 0 || audit.BalanceBefore != tc.balance || audit.BalanceAfter != got.GameInfo.ExtPoint {
				t.Fatalf("audit conflates requested and actual deduction: %+v", audit)
			}
		})
	}
}
