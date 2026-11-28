package application

import (
	"testing"

	"qqtang/internal/game/adventurereward"
)

func TestFinalAdventureCreditUsesFrozenDamageTierOnce(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tier   adventurereward.ContributionSnapshot
		credit int64
	}{
		{"below", adventurereward.ContributionSnapshotFor(99, 20_000), 500},
		{"exact", adventurereward.ContributionSnapshotFor(100, 20_000), 500},
		{"above", adventurereward.ContributionSnapshotFor(101, 20_000), 13_000},
		{"all_damage", adventurereward.ContributionSnapshotFor(20_000, 20_000), 13_000},
		{"unknown", adventurereward.ContributionSnapshotFor(0, 0), 10_000},
		{"pending_v1_half", adventurereward.ContributionSnapshot{Version: 1, Percent: 50}, 5_000},
		{"pending_v1_neutral", adventurereward.ContributionSnapshot{Version: 1, Percent: 100}, 10_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			const initial = 100_000
			// The low-balance bonus doubles the 5,000 base before contribution.
			request := finalAdventure(1, 7, 5_000, 90_000, 11_000, true)
			reward := request.Settlement.Reward
			reward.ContributionRuleVersion = tc.tier.Version
			reward.ContributionPercent = tc.tier.Percent
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request}); err != nil {
					t.Fatal(err)
				}
				profile, err := store.Load(t.Context(), 1)
				if err != nil {
					t.Fatal(err)
				}
				if got := profile.GameInfo.ExtPoint - initial; got != tc.credit {
					t.Fatalf("credit after attempt %d = %d, want %d", attempt+1, got, tc.credit)
				}
			}
		})
	}
}
