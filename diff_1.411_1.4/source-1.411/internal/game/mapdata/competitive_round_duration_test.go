package mapdata

import (
	"fmt"
	"testing"
)

func TestCompetitiveRoundDurationKeepsNativeRulesOutsideFootballBoss(t *testing.T) {
	for _, mapID := range []uint32{0, 1, 701, 702, 703, 1001, 1201, 1601} {
		for _, rule := range competitiveRuleSpecs {
			for _, boss := range []bool{false, true} {
				t.Run(fmt.Sprintf("map%d_rule%d_boss%t", mapID, rule.NativeID, boss), func(t *testing.T) {
					want := rule.RoundDurationMS
					if boss && rule.NativeID == 2 && (mapID == 701 || mapID == 702) {
						want = 270_000
					}
					entry := CompetitiveMap{ID: mapID, NativeRule: rule.NativeID}
					if got := entry.RoundDurationMS(boss); got != want {
						t.Fatalf("duration = %d, want %d", got, want)
					}
				})
			}
		}
	}
	for _, rule := range []uint32{0, 12, 99} {
		if got := (CompetitiveMap{ID: 701, NativeRule: rule}).RoundDurationMS(true); got != 0 {
			t.Fatalf("unregistered competitive rule %d has duration %d", rule, got)
		}
	}
}
