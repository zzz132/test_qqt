package petplan

import "testing"

func TestPetRewardGroupProcAddsOneBaseAndPreservesCredit(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		base                    uint32
		bps                     int64
		proc                    bool
		credit, want, remainder uint32
	}{
		{"fixed_group", 100, 10000, false, 0, 200, 0},
		{"triggered_group", 100, 10000, true, 0, 300, 0},
		{"half_percent", 1, 50, false, 0, 1, 50},
		{"proc_half_percent", 1, 50, true, 9750, 2, 9800},
		{"credit_not_a_bonus", 1, 2500, true, 7500, 3, 0},
		{"generic_negative_without_business_veto", 100, -10000, true, 0, 100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, rest := RewardWithRemainder(tc.base, tc.bps, tc.proc, tc.credit)
			if value != tc.want || rest != tc.remainder {
				t.Fatalf("pet group got %d/%d want %d/%d", value, rest, tc.want, tc.remainder)
			}
		})
	}
}
