package application

import (
	"testing"

	"qqtang/internal/protocol/game"
)

// Both ordinary rewards and short-win deductions must leave competitive
// experience/degree unchanged, including after the database is loaded again.
func TestAdventureSettlementPreservesCompetitiveExperience(t *testing.T) {
	for _, tc := range []struct {
		name  string
		whole uint32
		won   bool
	}{
		{"short_win_penalty", 34000, true},
		{"under_one_minute", 45000, true},
		{"normal_win", 120000, true},
		{"normal_loss", 120000, false},
		{"over_ten_minutes", 600001, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, _ := adventureRewardFixture(t, 1)
			before, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			request := finalAdventure(1, 7, 100, tc.whole, 11000, tc.won)
			result, err := service.ApplyAdventureSettlements(t.Context(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			check := func(info game.GameInfo) {
				t.Helper()
				if info.Point != before.GameInfo.Point || info.Degree != before.GameInfo.Degree {
					t.Fatalf("adventure changed competitive experience/degree: before=%d/%d after=%d/%d", before.GameInfo.Point, before.GameInfo.Degree, info.Point, info.Degree)
				}
			}
			check(result[1].Profile.GameInfo)
			committed, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			check(committed.GameInfo)
		})
	}
}
