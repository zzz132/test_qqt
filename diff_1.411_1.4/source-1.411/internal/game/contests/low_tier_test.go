package contests

import "testing"

func TestLowTierRankUsesActualHPAheadOfTimeAndKeepsEligibility(t *testing.T) {
	makeRow := func(uin uint32, hp uint32, tier byte, elapsed uint64) Result {
		r := resultFor(uin, LowTier, elapsed)
		r.CombatHP = hp
		r.CombatTier = &tier
		return r
	}
	lowSlow := makeRow(1, 1400, 9, 100000)
	highFast := makeRow(2, 1700, 10, 1000)
	lowFast := makeRow(3, 1400, 9, 50000)
	tie := makeRow(4, 1400, 9, 50000)
	failed := makeRow(5, 300, 0, 1)
	failed.Status = "failed"
	missing := makeRow(6, 300, 0, 1)
	missing.CombatTier = nil
	incomplete := makeRow(7, 300, 0, 1)
	incomplete.InformationComplete = false
	rows := Rank(LowTier, []Result{highFast, tie, failed, missing, lowSlow, lowFast, incomplete})
	for i, want := range []uint32{3, 4, 1, 2} {
		if len(rows) != 4 || rows[i].Result.UIN != want || rows[i].Rank != i+1 {
			t.Fatalf("ranking: %+v", rows)
		}
	}
	lowFast.VideoComplete = false
	rows = Rank(LowTier, []Result{lowFast, lowSlow})
	if !rows[0].PendingFirstPlace || rows[0].Rank != 0 || rows[1].Rank != 1 {
		t.Fatalf("video eligibility: %+v", rows)
	}
	for _, tc := range []struct {
		rank  int
		bonus uint32
	}{{0, 0}, {1, 30}, {3, 30}, {4, 25}, {6, 25}, {7, 20}, {10, 20}, {11, 0}} {
		if got := CouragePercent(LowTier, tc.rank); got != tc.bonus {
			t.Fatalf("rank %d=%d", tc.rank, got)
		}
	}
}
