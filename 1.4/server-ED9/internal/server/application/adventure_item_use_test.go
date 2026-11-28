package application

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func itemUseAdventureReward(uin, gameID, base, uses uint32, won bool) AdventureSettlementRequest {
	request := finalAdventure(uin, gameID, base, 90_000, 11_000, won)
	request.Settlement.Reward.ItemUseRuleVersion = adventurereward.ItemUseRuleVersion
	request.Settlement.Reward.ItemUseCount = uses
	request.Settlement.Reward.ItemUsePercent = adventurereward.ItemUseExperiencePercent(uses)
	return request
}

// The load-bearing settlement path: the ordinary positive award (including the
// existing low-balance doubling) is scaled exactly once by the whole-party
// item multiplier, the ledger records the snapshot, and a replay never applies
// the multiplier a second time.
func TestAdventureItemUseSettlementScalesOrdinaryCreditOnce(t *testing.T) {
	for _, uses := range []uint32{0, 1, 2, 7, 8, 9, 40} {
		t.Run(fmt.Sprintf("%d_percent", adventurereward.ItemUseExperiencePercent(uses)), func(t *testing.T) {
			service, store, path := adventureRewardFixture(t, 1)
			request := itemUseAdventureReward(1, 7, 100, uses, true)
			// Ordinary credit: 100 courage at the full time tier, doubled below
			// the existing one-billion threshold, then the party multiplier.
			ordinary := AdventureProgressionReward(100_000, adventurereward.AwardWithTime(100, 1, 100))
			want := adventurereward.ItemUseExperienceAward(ordinary, adventurereward.ItemUseExperiencePercent(uses))
			if ordinary != 200 {
				t.Fatalf("fixture ordinary credit = %d, want the existing doubled 200", ordinary)
			}
			results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			profile := results[1].Profile
			if profile.GameInfo.ExtPoint != int64(100_000+want) || profile.GameInfo.Point != 100_000 {
				t.Fatalf("credit = %+v, want adventure %d and competitive 100000", profile.GameInfo, 100_000+want)
			}
			if reward := results[1].AdventureReward; reward == nil || reward.AwardedExperience != want ||
				reward.ItemUseCount != uses || reward.ItemUsePercent != adventurereward.ItemUseExperiencePercent(uses) {
				t.Fatalf("reward = %+v, want awarded %d at count %d", reward, want, uses)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var version, count, percent, awarded uint32
			if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent,awarded_experience FROM adventure_reward_ledger WHERE game_id=7 AND uin=1`).
				Scan(&version, &count, &percent, &awarded); err != nil {
				t.Fatal(err)
			}
			if version != adventurereward.ItemUseRuleVersion || count != uses || percent != adventurereward.ItemUseExperiencePercent(uses) || awarded != want {
				t.Fatalf("ledger snapshot v%d uses=%d percent=%d awarded=%d", version, count, percent, awarded)
			}
			// A retry must be recognised as an already-applied settlement.
			if _, err = service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			committed, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if committed.GameInfo.ExtPoint != int64(100_000+want) {
				t.Fatalf("replay scaled the award again: %+v", committed.GameInfo)
			}
			if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent,awarded_experience FROM adventure_reward_ledger WHERE game_id=7 AND uin=1`).
				Scan(&version, &count, &percent, &awarded); err != nil || count != uses || awarded != want {
				t.Fatalf("replay rewrote the ledger snapshot: v%d uses=%d percent=%d awarded=%d err=%v", version, count, percent, awarded, err)
			}
		})
	}
}

// Existing short-run/anti-cheat deductions keep their original amount: the
// item multiplier applies only to ordinary positive credit.
func TestAdventureItemUseSettlementKeepsPenaltyAmounts(t *testing.T) {
	var balances []int64
	for _, uses := range []uint32{0, 8} {
		service, _, _ := adventureRewardFixture(t, 1)
		request := itemUseAdventureReward(1, 7, 100, uses, true)
		request.Settlement.Reward.WholeElapsedMS = 24_999 // existing 20x short-run tier
		results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
		if err != nil {
			t.Fatal(err)
		}
		if results[1].AdventureReward.ExperienceMultiplier != 20 {
			t.Fatalf("fixture did not take the 20x short-run tier: %+v", results[1].AdventureReward)
		}
		balances = append(balances, results[1].Profile.GameInfo.ExtPoint)
	}
	if balances[0] != 98_000 || balances[1] != balances[0] {
		t.Fatalf("penalty balances = %v, want both 98000 (unchanged by the item rule)", balances)
	}
}

// A departed teammate's escrow is paid with the party's FINAL item count, not
// with whatever was known when that player left, and a retry pays nothing more.
func TestAdventureItemUseSettlementUsesFinalPartyTotalForDeparture(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	ctx := context.Background()
	winner := itemUseAdventureReward(1, 7, 100, 8, true)
	if err := service.RegisterAdventureParticipants(ctx, []persistence.AdventureReward{
		{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7},
	}); err != nil {
		t.Fatal(err)
	}
	departure := AdventureSettlementRequest{UIN: 2, Settlement: AdventureSettlement{
		Result: game.GameResultLoss, AdventurePoints: 70,
		Reward: &persistence.AdventureReward{UIN: 2, GameID: 7, BaseCourage: 70, Ready: true, WholeElapsedMS: 40_000},
	}}
	if _, err := service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{departure}); err != nil {
		t.Fatal(err)
	}
	early, err := store.Load(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if early.GameInfo.ExtPoint != 100_000 {
		t.Fatalf("departure escrow credited courage before the party finish: %+v", early.GameInfo)
	}
	// The winner's final row carries the team total of eight consumptions.
	if _, err := service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{winner}); err != nil {
		t.Fatal(err)
	}
	winnerProfile, err := store.Load(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	departedProfile, err := store.Load(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	// Winners: 200 ordinary x 90%. Departed loser: 70 x low-level doubling 140 x 90%.
	if winnerProfile.GameInfo.ExtPoint != 100_180 || departedProfile.GameInfo.ExtPoint != 100_126 {
		t.Fatalf("final credits = %d/%d, want 100180/100126", winnerProfile.GameInfo.ExtPoint, departedProfile.GameInfo.ExtPoint)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, uin := range []uint32{1, 2} {
		var version, count, percent uint32
		var finalized int
		if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent,finalized FROM adventure_reward_ledger WHERE game_id=7 AND uin=?`, uin).
			Scan(&version, &count, &percent, &finalized); err != nil {
			t.Fatal(err)
		}
		if version != adventurereward.ItemUseRuleVersion || count != 8 || percent != 90 || finalized != 1 {
			t.Fatalf("account %d ledger v%d uses=%d percent=%d finalized=%d, want final 8/90", uin, version, count, percent, finalized)
		}
	}
	// The captured-escrow finalizer runs again on room disposal; the already
	// finalized rows must not be paid twice.
	if _, err = service.FinalizeCapturedAdventureRewards(ctx, 7, AdventureSettlementCarry{
		ElapsedMS: 90_000, ShortestStageMS: 11_000, ItemUseCount: 8,
	}); err != nil {
		t.Fatal(err)
	}
	replayed, err := store.Load(ctx, 2)
	if err != nil || replayed.GameInfo.ExtPoint != 100_126 {
		t.Fatalf("escrow retry paid twice: %+v %v", replayed.GameInfo, err)
	}
}

func TestAdventureContributionUsesFinalCreditForDepartedAccounts(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 2)
	ctx := t.Context()
	if err := service.RegisterAdventureParticipants(ctx, []persistence.AdventureReward{
		{UIN: 1, GameID: 7}, {UIN: 2, GameID: 7},
	}); err != nil {
		t.Fatal(err)
	}
	departure := AdventureSettlementRequest{UIN: 2, Settlement: AdventureSettlement{
		Result: game.GameResultLoss, AdventurePoints: 77,
		Reward: &persistence.AdventureReward{UIN: 2, GameID: 7, Ready: true, WholeElapsedMS: 40_000},
	}}
	if _, err := service.ApplyAdventureSettlements(ctx, []AdventureSettlementRequest{departure}); err != nil {
		t.Fatal(err)
	}
	early, err := store.Load(ctx, 2)
	if err != nil || early.GameInfo.ExtPoint != 100_000 {
		t.Fatalf("departure balance = %d, error %v", early.GameInfo.ExtPoint, err)
	}
	winner := itemUseAdventureReward(1, 7, 109, 0, true)
	tiers := map[uint32]adventurereward.ContributionSnapshot{
		1: adventurereward.ContributionSnapshotFor(0, 100),
		2: adventurereward.ContributionSnapshotFor(50, 100),
	}
	winner.Settlement.Reward.ContributionRuleVersion = tiers[1].Version
	winner.Settlement.Reward.ContributionPercent = tiers[1].Percent
	winner.Settlement.Contributions = tiers
	requests := []AdventureSettlementRequest{winner}
	if _, err = service.ApplyAdventureSettlements(ctx, requests); err != nil {
		t.Fatal(err)
	}
	if _, err = service.ApplyAdventureSettlements(ctx, requests); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Winner: 109 -> 218 -> 283 -> 14. Applying 5% first would give 13.
	// Departed account: 77 -> 154 -> 200 -> 260, using its own sealed tier.
	for uin, want := range map[uint32]int64{1: 14, 2: 260} {
		profile, loadErr := store.Load(ctx, uin)
		if loadErr != nil || profile.GameInfo.ExtPoint-100_000 != want {
			t.Fatalf("account %d credit = %d, want %d (error %v)", uin, profile.GameInfo.ExtPoint-100_000, want, loadErr)
		}
		var tier adventurereward.ContributionSnapshot
		if err = db.QueryRowContext(ctx, `SELECT contribution_rule_version, contribution_percent
			FROM adventure_reward_ledger WHERE game_id=7 AND uin=? AND finalized=1`, uin).
			Scan(&tier.Version, &tier.Percent); err != nil || tier != tiers[uin] {
			t.Fatalf("account %d final tier = %+v, error %v", uin, tier, err)
		}
	}
}

// Rows written before this rule must keep their original meaning: no
// retroactive +30%, and a later version-1 request cannot re-scale them.
func TestAdventureItemUseLegacyLedgerRowsKeepOldSemantics(t *testing.T) {
	service, store, path := adventureRewardFixture(t, 1)
	legacy := finalAdventure(1, 7, 100, 40_000, 11_000, true)
	if results, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{legacy}); err != nil {
		t.Fatal(err)
	} else if results[1].Profile.GameInfo.ExtPoint != 100_200 {
		t.Fatalf("legacy row credit = %d, want the original 100200", results[1].Profile.GameInfo.ExtPoint)
	}
	retro := itemUseAdventureReward(1, 7, 100, 0, true)
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{retro}); err != nil {
		t.Fatal(err)
	}
	committed, err := store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if committed.GameInfo.ExtPoint != 100_200 {
		t.Fatalf("legacy settlement received a retroactive item bonus: %+v", committed.GameInfo)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, count, percent uint32
	if err = db.QueryRow(`SELECT item_use_rule_version,item_use_count,item_use_percent FROM adventure_reward_ledger WHERE game_id=7 AND uin=1`).
		Scan(&version, &count, &percent); err != nil {
		t.Fatal(err)
	}
	if version != 0 || count != 0 || percent != 0 {
		t.Fatalf("legacy ledger row was rewritten to v%d uses=%d percent=%d", version, count, percent)
	}
}

// One room settlement is one journey: members cannot carry different snapshots.
func TestAdventureItemUseSettlementRejectsMixedPartySnapshots(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 2)
	first := itemUseAdventureReward(1, 7, 100, 8, true)
	second := itemUseAdventureReward(2, 7, 100, 2, true)
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{first, second}); err == nil {
		t.Fatal("mixed item-use snapshots were accepted")
	}
	for _, uin := range []uint32{1, 2} {
		profile, err := service.repository.Load(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		if profile.GameInfo.ExtPoint != 100_000 {
			t.Fatalf("rejected batch credited account %d: %+v", uin, profile.GameInfo)
		}
	}
}

// An invented or inconsistent snapshot is refused instead of silently paying a
// different multiplier than the recorded count implies.
func TestAdventureItemUseSettlementRejectsInconsistentSnapshot(t *testing.T) {
	service, _, _ := adventureRewardFixture(t, 1)
	request := itemUseAdventureReward(1, 7, 100, 7, true)
	request.Settlement.Reward.ItemUsePercent = 130
	if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err == nil {
		t.Fatal("inconsistent item-use snapshot was accepted")
	}
	profile, err := service.repository.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if profile.GameInfo.ExtPoint != 100_000 {
		t.Fatalf("rejected snapshot credited courage: %+v", profile.GameInfo)
	}
}
