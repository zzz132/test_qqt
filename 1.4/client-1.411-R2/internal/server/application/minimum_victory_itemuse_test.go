package application

import (
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Damage-share, low-courage and party multipliers all reach BaseCourage before
// this package; the shared normal path keeps them in A. The whole-route fast
// step (+40%) and the retained slow step (x2) must also be inside A, and exact
// equality at either line adds nothing.
func TestMinimumVictoryAFollowsRouteFastAndSlowSteps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		elapsed uint32
		percent uint32
	}{
		{"fast_one_ms_under", 359_999, 140},
		{"fast_exact_line", 360_000, 100},
		{"slow_exact_line", 720_000, 100},
		{"slow_one_ms_over", 720_001, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			service.gameplayCompatibilityMode = true
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			before.GameInfo.ExtPoint = 100_000
			if err = store.Save(t.Context(), 1, before); err != nil {
				t.Fatal(err)
			}
			newRequest := func() AdventureSettlementRequest {
				r := finalAdventure(1, 77, 100, tc.elapsed, 60_000, true)
				r.Settlement.Reward.RouteID, r.Settlement.Reward.AwardMultiplier = 13, 1.5
				return r
			}
			normal := newRequest()
			if err = prepareAdventureReward(1, &normal.Settlement, true); err != nil {
				t.Fatal(err)
			}
			projected, _, err := ProjectAdventureSettlement(nil, before, normal.Settlement)
			if err != nil {
				t.Fatal(err)
			}
			normalCredit := uint32(projected.GameInfo.ExtPoint - before.GameInfo.ExtPoint)
			// 100 x 1.5 x percent, low-balance doubled, no active item.
			if want := uint32(uint64(100) * 3 * uint64(tc.percent) / 100); normalCredit != want {
				t.Fatalf("normal credit=%d want%d", normalCredit, want)
			}
			proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1800, 42, time.Second)
			if !ok {
				t.Fatal("forest stage floor missing")
			}
			penalized := newRequest()
			penalized.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
			captureMinimumFixture(t, service, penalized)
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized})
			if err != nil {
				t.Fatal(err)
			}
			reward := results[1].AdventureReward
			if reward == nil || reward.NormalFinalExperience != normalCredit || reward.RequestedDeduction != uint64(normalCredit)*10 {
				t.Fatalf("penalty A=%+v want %d", reward, normalCredit)
			}
			after, err := store.Load(t.Context(), 1)
			if err != nil || after.GameInfo.ExtPoint != int64(100_000)-int64(normalCredit)*10 {
				t.Fatalf("penalty balance=%+v err=%v", after.GameInfo, err)
			}
		})
	}
}

// A proof that was already durable under the audited 2026-10-15 table must stay
// valid after the 2026-11-18 floor update: its own exact version+hash pair is
// verified against the retained legacy table, and the final SQLite settlement
// still charges exactly one -10*A.
func TestLegacyDurableMinimumProofStillSettlesUnderItsOriginalTable(t *testing.T) {
	service, store, _ := adventureRewardFixture(t, 1)
	service.gameplayCompatibilityMode = true
	legacy, ok := securityaudit.NewLegacyMinimumVictoryEvidence(77, 88, 1601, 42, 9*time.Second+500*time.Millisecond)
	if !ok {
		t.Fatal("legacy table missing")
	}
	if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error { p.GameInfo.ExtPoint = 100_000; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := service.RegisterAdventureParticipants(t.Context(), []persistence.AdventureReward{{UIN: 1, GameID: 77}}); err != nil {
		t.Fatal(err)
	}
	if err := service.RecordMinimumVictoryStage(t.Context(), 1, legacy); err != nil {
		t.Fatal("legacy durable proof was rejected by the new table", err)
	}
	request := finalAdventure(1, 77, 100, 90_000, 11_000, true)
	request.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{legacy}
	results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
	if err != nil {
		t.Fatal(err)
	}
	reward := results[1].AdventureReward
	if reward == nil || reward.NormalFinalExperience != 200 || reward.RequestedDeduction != 2000 || reward.AwardedExperience != 0 {
		t.Fatalf("legacy proof did not charge one -10*A: %+v", reward)
	}
	after, err := store.Load(t.Context(), 1)
	if err != nil || after.GameInfo.ExtPoint != 98_000 {
		t.Fatalf("legacy proof balance=%+v err=%v", after.GameInfo, err)
	}
	// The current table would not accuse this clock at all, so no new record
	// can be created from it.
	if _, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, 9*time.Second+500*time.Millisecond); ok {
		t.Fatal("new rule accused a clock above its own floor")
	}
}

// The minimum-time penalty base A must be the exact positive credit the normal
// path would commit: same route/time percent, same low-balance bonus, same
// whole-party active-item multiplier and the same lifetime cap. A preview that
// used the pre-item-use base would over- or under-charge real accounts.
func TestMinimumVictoryAEqualsNormalItemUseCreditAtEveryPartySize(t *testing.T) {
	for _, uses := range []uint32{0, 2, 8} {
		t.Run(map[uint32]string{0: "no_item", 2: "two_items", 8: "saturated_items"}[uses], func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			service.gameplayCompatibilityMode = true
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			before.GameInfo.ExtPoint = 100_000
			if err = store.Save(t.Context(), 1, before); err != nil {
				t.Fatal(err)
			}
			itemUse := func(r *AdventureSettlementRequest) {
				r.Settlement.Reward.ItemUseRuleVersion = adventurereward.ItemUseRuleVersion
				r.Settlement.Reward.ItemUseCount = uses
				r.Settlement.Reward.ItemUsePercent = adventurereward.ItemUseExperiencePercent(uses)
			}
			normal := finalAdventure(1, 77, 100, 90_000, 11_000, true)
			itemUse(&normal)
			if err = prepareAdventureReward(1, &normal.Settlement, true); err != nil {
				t.Fatal(err)
			}
			projected, _, err := ProjectAdventureSettlement(nil, before, normal.Settlement)
			if err != nil {
				t.Fatal(err)
			}
			normalCredit := uint32(projected.GameInfo.ExtPoint - before.GameInfo.ExtPoint)
			if normalCredit == 0 {
				t.Fatal("fixture lost its ordinary credit")
			}
			proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
			if !ok {
				t.Fatal("current stage floor missing")
			}
			penalized := finalAdventure(1, 77, 100, 90_000, 11_000, true)
			itemUse(&penalized)
			penalized.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
			captureMinimumFixture(t, service, penalized)
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized})
			if err != nil {
				t.Fatal(err)
			}
			reward := results[1].AdventureReward
			if reward == nil || reward.NormalFinalExperience != normalCredit || reward.RequestedDeduction != uint64(normalCredit)*10 ||
				reward.AwardedExperience != 0 || reward.ExperienceMultiplier != 10 || reward.CourageMultiplier != 0 {
				t.Fatalf("penalty A does not match normal item-use credit %d: %+v", normalCredit, reward)
			}
			wantBalance := max(game.MinAdventureExperience, int64(100_000)-int64(normalCredit)*10)
			after, err := store.Load(t.Context(), 1)
			if err != nil || after.GameInfo.ExtPoint != wantBalance || after.GameInfo.Point != before.GameInfo.Point || after.BanActive(time.Now()) {
				t.Fatalf("penalty balance=%d want%d: %+v %v", after.GameInfo.ExtPoint, wantBalance, after.GameInfo, err)
			}
			// A real SQLite retry never charges a second time.
			if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized}); err != nil {
				t.Fatal(err)
			}
			replayed, err := store.Load(t.Context(), 1)
			events, _ := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || replayed.GameInfo.ExtPoint != wantBalance || len(events) != 1 {
				t.Fatal("SQLite retry repeated the charge or the GM evidence", replayed.GameInfo, len(events), err)
			}
		})
	}
}

// The same equality holds at the positive cap and the negative floor; the
// deduction never invents positive XP and never widens the existing floor.
func TestMinimumVictoryAUsesExistingCapAndDebtFloor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance int64
	}{
		{"positive_cap", game.MaxAdventureExperience - 5},
		{"negative_floor", game.MinAdventureExperience + 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			service.gameplayCompatibilityMode = true
			if err := service.UpdateStoredProfile(t.Context(), 1, func(p *game.PlayerProfile) error { p.GameInfo.ExtPoint = tc.balance; return nil }); err != nil {
				t.Fatal(err)
			}
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			normal := finalAdventure(1, 77, 100, 90_000, 11_000, true)
			normal.Settlement.Reward.ItemUseRuleVersion = adventurereward.ItemUseRuleVersion
			normal.Settlement.Reward.ItemUseCount = 8
			normal.Settlement.Reward.ItemUsePercent = adventurereward.ItemUseExperiencePercent(8)
			if err = prepareAdventureReward(1, &normal.Settlement, true); err != nil {
				t.Fatal(err)
			}
			projected, _, err := ProjectAdventureSettlement(nil, before, normal.Settlement)
			if err != nil {
				t.Fatal(err)
			}
			normalCredit := uint32(projected.GameInfo.ExtPoint - before.GameInfo.ExtPoint)
			proof, ok := securityaudit.NewMinimumVictoryEvidence(77, 88, 1601, 42, time.Second)
			if !ok {
				t.Fatal("current stage floor missing")
			}
			penalized := finalAdventure(1, 77, 100, 90_000, 11_000, true)
			penalized.Settlement.Reward.ItemUseRuleVersion = adventurereward.ItemUseRuleVersion
			penalized.Settlement.Reward.ItemUseCount = 8
			penalized.Settlement.Reward.ItemUsePercent = adventurereward.ItemUseExperiencePercent(8)
			penalized.Settlement.Reward.MinimumVictoryEvidence = []securityaudit.MinimumVictoryEvidence{proof}
			captureMinimumFixture(t, service, penalized)
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{penalized})
			if err != nil {
				t.Fatal(err)
			}
			reward := results[1].AdventureReward
			if reward == nil || reward.NormalFinalExperience != normalCredit || reward.RequestedDeduction != uint64(normalCredit)*10 {
				t.Fatalf("cap/floor penalty A mismatch: %+v", reward)
			}
			after, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			want := max(game.MinAdventureExperience, tc.balance-int64(normalCredit)*10)
			if after.GameInfo.ExtPoint != want || after.GameInfo.ExtPoint > before.GameInfo.ExtPoint {
				t.Fatalf("cap/floor result=%d want%d (before %d)", after.GameInfo.ExtPoint, want, before.GameInfo.ExtPoint)
			}
		})
	}
}
