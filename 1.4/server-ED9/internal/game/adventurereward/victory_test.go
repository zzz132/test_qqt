package adventurereward

import "testing"

func TestJourneyPartyBonusOnlyMentoringHasFortyPercentCap(t *testing.T) {
	for _, tc := range []struct{ humans, low, want uint32 }{{0, 0, 0}, {1, 0, 0}, {1, 1, 10}, {2, 0, 0}, {2, 1, 10}, {2, 2, 20}, {8, 0, 0}, {8, 8, 40}, {9, 8, 0}, {2, 3, 0}} {
		if got := PartyBonusPercent(tc.humans, tc.low); got != tc.want {
			t.Fatalf("party %d low %d: got %d want %d", tc.humans, tc.low, got, tc.want)
		}
	}
}

func TestMentoringAndKnownDamageLeaderShareBaseAndCap(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		humans, low uint32
		highest     *bool
		want        uint32
	}{{1, 0, nil, 0}, {1, 0, &no, 0}, {1, 0, &yes, 10}, {2, 1, &yes, 20},
		{8, 3, &yes, 40}, {8, 4, &yes, 40}, {8, 8, &yes, 40}, {8, 3, nil, 30}, {0, 0, &yes, 0}, {2, 3, &yes, 0}} {
		if got := MentoringAndDamageBonusPercent(tc.humans, tc.low, tc.highest); got != tc.want {
			t.Fatalf("humans%d low%d highest%v got%d want%d", tc.humans, tc.low, tc.highest, got, tc.want)
		}
	}
}
