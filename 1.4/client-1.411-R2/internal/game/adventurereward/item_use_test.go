package adventurereward

import (
	"math"
	"testing"
)

func TestItemUseExperiencePercentCoversEveryBoundary(t *testing.T) {
	for _, tc := range []struct{ uses, want uint32 }{
		{0, 130}, {1, 125}, {2, 120}, {3, 115}, {4, 110}, {5, 105},
		{6, 100}, {7, 95}, {8, 90}, {9, 90}, {64, 90},
		{math.MaxUint32, 90},
	} {
		if got := ItemUseExperiencePercent(tc.uses); got != tc.want {
			t.Fatalf("%d uses = %d%%, want %d%%", tc.uses, got, tc.want)
		}
	}
}

func TestItemUseExperienceAwardScalesOnceAndSaturates(t *testing.T) {
	for _, tc := range []struct {
		award, percent, want uint32
	}{
		{0, 130, 0},
		{100, 130, 130},
		{101, 125, 126}, // 126.25 floors to 126
		{1000, 90, 900},
		{1000, 100, 1000},
		{1000, 0, 1000}, // an unset snapshot is the legacy identity
		{7, 95, 6},      // 6.65 floors to 6
		{math.MaxUint32, 130, math.MaxUint32},
	} {
		if got := ItemUseExperienceAward(tc.award, tc.percent); got != tc.want {
			t.Fatalf("award %d at %d%% = %d, want %d", tc.award, tc.percent, got, tc.want)
		}
	}
}

func TestItemUseSnapshotOnlyAcceptsLegacyOrCurrentRule(t *testing.T) {
	for _, tc := range []struct {
		version, uses, percent uint32
		valid                  bool
	}{
		{0, 0, 0, true},
		{0, 3, 115, false},
		{1, 0, 130, true},
		{1, 7, 95, true},
		{1, 80, 90, true},
		{1, 7, 130, false},
		{1, 7, 0, false},
		{2, 0, 130, false},
		{2, 0, 0, false},
	} {
		if got := ItemUseSnapshotValid(tc.version, tc.uses, tc.percent); got != tc.valid {
			t.Fatalf("snapshot v%d uses=%d percent=%d valid=%t, want %t", tc.version, tc.uses, tc.percent, got, tc.valid)
		}
	}
}
