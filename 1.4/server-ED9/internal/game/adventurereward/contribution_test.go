package adventurereward

import "testing"

func TestContributionExactThresholds(t *testing.T) {
	for _, tc := range []struct {
		name          string
		damage, total uint64
		percent       uint32
		known         bool
	}{
		{"zero", 0, 20_000, 5, true},
		{"just below half percent", 99, 20_000, 5, true},
		{"exactly half percent", 100, 20_000, 5, true},
		{"just above half percent", 101, 20_000, 130, true},
		{"nondivisible total below threshold", 1, 201, 5, true},
		{"nondivisible total above threshold", 1, 199, 130, true},
		{"one percent", 100, 10_000, 130, true},
		{"ninety six percent", 96, 100, 130, true},
		{"solo", 100, 100, 130, true},
		{"unmeasured", 0, 0, 100, false},
		{"invalid", 101, 100, 100, false},
		{"large numerator", ^uint64(0), ^uint64(0), 130, true},
		{"large denominator below threshold", ^uint64(0) / 200, ^uint64(0), 5, true},
		{"large denominator above threshold", ^uint64(0)/200 + 1, ^uint64(0), 130, true},
		{"large exact boundary", ^uint64(0) / 200, ^uint64(0) / 200 * 200, 5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, known := ContributionPercent(tc.damage, tc.total)
			if p != tc.percent || known != tc.known {
				t.Fatalf("(%d,%d) = (%d,%t), want (%d,%t)", tc.damage, tc.total, p, known, tc.percent, tc.known)
			}
		})
	}
}

func TestContributionAppliesOnceAndSaturates(t *testing.T) {
	for _, tc := range []struct {
		value, want   uint32
		damage, total uint64
	}{
		{10_000, 500, 99, 20_000},
		{10_000, 500, 100, 20_000},
		{10_000, 13_000, 101, 20_000},
		{10_000, 13_000, 20_000, 20_000},
		{1000, 50, 0, 100},
		{500, 25, 0, 100},
		{1000, 1000, 0, 0},
		{1000, 1000, 101, 100},
		{0, 0, 50, 100},
		{3, 3, 1, 101},
		{^uint32(0), 214748364, 1, 201},
		{^uint32(0), ^uint32(0), 50, 100},
	} {
		snapshot := ContributionSnapshotFor(tc.damage, tc.total)
		got := ContributionExperienceAward(tc.value, snapshot.Percent)
		if got != tc.want {
			t.Fatalf("(%d,%d,%d) = %d, want %d", tc.value, tc.damage, tc.total, got, tc.want)
		}
	}
}

func TestContributionSnapshotDistinguishesMeasuredZeroFromUnknown(t *testing.T) {
	if snapshot := ContributionSnapshotFor(0, 100); snapshot != (ContributionSnapshot{Version: ContributionRuleVersion, Percent: 5}) {
		t.Fatalf("zero-damage snapshot = %+v", snapshot)
	}
	for _, evidence := range [][2]uint64{{0, 0}, {101, 100}} {
		if snapshot := ContributionSnapshotFor(evidence[0], evidence[1]); snapshot != (ContributionSnapshot{}) {
			t.Fatalf("unknown evidence %v produced snapshot %+v", evidence, snapshot)
		}
	}
}

func TestContributionSnapshotValidation(t *testing.T) {
	for _, tc := range []struct {
		version, percent uint32
		valid            bool
	}{
		{0, 0, true}, {0, 5, false}, {1, 5, true}, {1, 50, true},
		{1, 100, true}, {1, 130, true}, {1, 10, false}, {1, 0, false},
		{2, 5, true}, {2, 130, true}, {2, 50, false}, {2, 100, false},
		{2, 0, false}, {3, 5, false},
	} {
		if got := ContributionSnapshotValid(tc.version, tc.percent); got != tc.valid {
			t.Fatalf("(%d,%d) valid=%t, want %t", tc.version, tc.percent, got, tc.valid)
		}
	}
}
