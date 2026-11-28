package application

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func newbieSettlementFixture(t *testing.T, experiences map[uint32]int64) (*PlayerService, *persistence.PlayerStore) {
	t.Helper()
	service, store, _ := adventureRewardFixture(t, 0)
	for uin, experience := range experiences {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.ExtPoint = experience
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	return service, store
}

func newbieFinalRequest(uin, gameID, whole uint32, won bool) AdventureSettlementRequest {
	request := finalAdventure(uin, gameID, 100, whole, 11000, won)
	return request
}

func TestNewbiePointsPerVeteranPerNewbieOnlyOnStrictVictory(t *testing.T) {
	service, store := newbieSettlementFixture(t, map[uint32]int64{
		1: 0, 2: 1_000_000_000, 3: 2_000_000_001, 4: 3_000_000_000,
	})
	requests := []AdventureSettlementRequest{
		newbieFinalRequest(1, 7, 150_001, true),
		newbieFinalRequest(2, 7, 150_001, true),
		newbieFinalRequest(3, 7, 150_001, true),
		newbieFinalRequest(4, 7, 150_001, true),
	}
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	week := game.NewbieWeekKey(time.Now())
	for _, uin := range []uint32{1, 2} {
		if points, err := store.NewbieWeekPoints(t.Context(), uin, week); err != nil || points != 0 {
			t.Fatalf("newbie %d points = %d %v", uin, points, err)
		}
	}
	for _, uin := range []uint32{3, 4} {
		if points, err := store.NewbieWeekPoints(t.Context(), uin, week); err != nil || points != 2 {
			t.Fatalf("veteran %d points = %d %v, want 2 (one per newbie)", uin, points, err)
		}
	}
	// Replaying the same settlement must not award a second time.
	if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
		t.Fatal(err)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 3, week); points != 2 {
		t.Fatalf("replay duplicated points: %d", points)
	}
}

func TestNewbiePointsStrictTimeAndExperienceBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		whole  uint32
		won    bool
		expect uint32
	}{
		{"exactly150s", 150_000, true, 0},
		{"150s+1ms", 150_001, true, 1},
		{"loss", 150_001, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, store := newbieSettlementFixture(t, map[uint32]int64{
				1: 0, 2: 2_000_000_000, 3: 2_000_000_001,
			})
			requests := []AdventureSettlementRequest{
				newbieFinalRequest(1, 9, tc.whole, tc.won),
				newbieFinalRequest(2, 9, tc.whole, tc.won),
				newbieFinalRequest(3, 9, tc.whole, tc.won),
			}
			if _, err := service.ApplyAdventureSettlements(t.Context(), requests); err != nil {
				t.Fatal(err)
			}
			week := game.NewbieWeekKey(time.Now())
			if points, _ := store.NewbieWeekPoints(t.Context(), 3, week); points != tc.expect {
				t.Fatalf("veteran points = %d, want %d", points, tc.expect)
			}
			if points, _ := store.NewbieWeekPoints(t.Context(), 2, week); points != 0 {
				t.Fatalf("exactly 2e9 was classified as a veteran: %d", points)
			}
		})
	}
}

func TestNewbieClassificationUsesPreRewardSnapshotAcrossTwoBillion(t *testing.T) {
	service, store := newbieSettlementFixture(t, map[uint32]int64{
		1: 1_999_999_999, // newbie before this match; reward crosses 2e9
		2: 3_000_000_000, // veteran
		3: 2_000_000_000, // exactly 2e9: neither interval
	})
	requests := []AdventureSettlementRequest{
		newbieFinalRequest(1, 11, 600_000, true),
		newbieFinalRequest(2, 11, 600_000, true),
		newbieFinalRequest(3, 11, 600_000, true),
	}
	results, err := service.ApplyAdventureSettlements(t.Context(), requests)
	if err != nil {
		t.Fatal(err)
	}
	if results[1].Profile.GameInfo.ExtPoint <= game.NewbieVeteranExperience {
		t.Fatalf("test did not cross 2e9 after reward: %d", results[1].Profile.GameInfo.ExtPoint)
	}
	week := game.NewbieWeekKey(time.Now())
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, week); points != 0 {
		t.Fatalf("pre-reward newbie received veteran points: %d", points)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 2, week); points != 1 {
		t.Fatalf("veteran points = %d, want 1 from the pre-reward newbie", points)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 3, week); points != 0 {
		t.Fatalf("exactly 2e9 was classified as a veteran: %d", points)
	}
}
