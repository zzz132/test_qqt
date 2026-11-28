package application

import (
	"context"
	"database/sql"
	"math"
	"testing"

	"qqtang/internal/protocol/game"
)

// The positive courage cap is independent of the level-40 threshold, while
// deductions keep the old negative floor. Each case uses a fresh real SQLite
// fixture and one final settlement to prove the stored balance and ledger
// credit, then replays the same settlement to prove idempotency.
func TestFinalSettlementUsesDecoupledCourageCapAndKeepsDebtFloor(t *testing.T) {
	oldCap := game.FinalAdventureLevelPoints
	newCap := game.MaxAdventureExperience
	if oldCap != 47_195_712_785 || newCap != 10_000_000_000_000 || game.MinAdventureExperience != -47_195_712_785 {
		t.Fatalf("cap/threshold/floor = %d/%d/%d", newCap, oldCap, game.MinAdventureExperience)
	}
	for _, tc := range []struct {
		name    string
		balance int64
		awarded uint32
		after   int64
	}{
		{"old_cap_minus_one_is_not_a_cap", oldCap - 1, 100, oldCap + 99},
		{"old_cap_threshold_is_not_a_cap", oldCap, 100, oldCap + 100},
		{"new_cap_minus_one_applies_one", newCap - 1, 1, newCap},
		{"new_cap_saturates", newCap, 0, newCap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store, path := adventureRewardFixture(t, 1)
			if err := service.UpdateStoredProfile(context.Background(), 1, func(profile *game.PlayerProfile) error {
				profile.GameInfo.ExtPoint = tc.balance
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			request := finalAdventure(1, 7, 100, 60000, 11000, true)
			results, err := service.ApplyAdventureSettlements(context.Background(), []AdventureSettlementRequest{request})
			if err != nil {
				t.Fatal(err)
			}
			if got := results[1].Profile.GameInfo.ExtPoint; got != tc.after {
				t.Fatalf("balance %d settled to %d, want %d", tc.balance, got, tc.after)
			}
			if results[1].Profile.GameInfo.Point != 100000 || results[1].Profile.GameInfo.Degree != game.CompetitiveRankForPoints(100000).Degree {
				t.Fatalf("adventure settlement changed competitive state: %+v", results[1].Profile.GameInfo)
			}
			if _, err := service.ApplyAdventureSettlements(context.Background(), []AdventureSettlementRequest{request}); err != nil {
				t.Fatal(err)
			}
			committed, err := store.Load(context.Background(), 1)
			if err != nil || committed.GameInfo.ExtPoint != tc.after {
				t.Fatalf("settlement replay changed %d: %+v / %v", tc.after, committed.GameInfo, err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var rows int
			var awarded uint32
			if err = db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(awarded_experience), 0) FROM adventure_reward_ledger WHERE uin = 1 AND finalized = 1`).Scan(&rows, &awarded); err != nil {
				t.Fatal(err)
			}
			if rows != 1 || awarded != tc.awarded {
				t.Fatalf("ledger rows/credit = %d/%d, want 1/%d", rows, awarded, tc.awarded)
			}
		})
	}
	// A huge penalty from the raised cap still stops at the old debt floor.
	if got := subtractAdventurePenalty(newCap, math.MaxUint32, 3000); got != game.MinAdventureExperience {
		t.Fatalf("deduction floor = %d, want %d", got, game.MinAdventureExperience)
	}
}
