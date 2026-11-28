package mapdata

import (
	"errors"
	"fmt"
	"testing"
)

func TestFootballTreasureRoomTeamRules(t *testing.T) {
	for _, spec := range CompetitiveRuleSpecs() {
		if spec.StandardBalancedTeams != (spec.NativeID == 2 || spec.NativeID == 5) || spec.FreeEqualTeams != (spec.NativeID == 5) {
			t.Fatalf("unexpected room policy: %+v", spec)
		}
	}
	for _, tc := range []struct {
		name                                 string
		teams                                []byte
		standard, footballFree, treasureFree bool
	}{
		{"1v1", []byte{1, 8}, true, true, true},
		{"2v2", []byte{1, 8, 1, 8}, true, true, true},
		{"3v3", []byte{1, 8, 1, 8, 1, 8}, true, true, true},
		{"4v4", []byte{1, 8, 1, 8, 1, 8, 1, 8}, true, true, true},
		{"5v1", []byte{1, 1, 1, 1, 1, 8}, false, true, false},
		{"2v1", []byte{1, 1, 8}, false, true, false},
		{"1v1v1", []byte{1, 4, 8}, false, true, true},
		{"2v2v2", []byte{1, 4, 8, 1, 4, 8}, false, true, true},
		{"2v2v1", []byte{1, 4, 8, 1, 4}, false, true, false},
		{"four_teams", []byte{1, 3, 5, 8}, false, true, true},
		{"eight_teams", []byte{1, 2, 3, 4, 5, 6, 7, 8}, false, true, true},
	} {
		for _, rule := range []uint32{2, 5} {
			for _, free := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/free_%t/%s", rule, free, tc.name), func(t *testing.T) {
					want := tc.standard
					if free {
						want = tc.footballFree
						if rule == 5 {
							want = tc.treasureFree
						}
					}
					err := (CompetitiveMap{NativeRule: rule}).ValidateRoomParticipantTeams(tc.teams, free)
					if (err == nil) != want {
						t.Fatalf("teams=%v: %v, want accepted=%t", tc.teams, err, want)
					}
					if err != nil {
						var layout *NativeTeamLayoutError
						if !errors.As(err, &layout) || layout.AllowMultipleTeams != (rule == 5 && free) {
							t.Fatalf("wrong diagnostic: %v", err)
						}
					}
				})
			}
		}
	}
	// The constrained policies reject empty/one-color/invalid/oversize rosters.
	for _, teams := range [][]byte{nil, {1}, {1, 1}, {0, 1}, {1, 9}, {1, 1, 1, 1, 1, 8, 8, 8, 8, 8}} {
		for _, rule := range []uint32{2, 5} {
			for _, free := range []bool{false, true} {
				if free && rule == 2 {
					continue
				} // Generic room validation owns free football topology.
				if err := (CompetitiveMap{NativeRule: rule}).ValidateRoomParticipantTeams(teams, free); err == nil {
					t.Fatalf("accepted %v, rule=%d free=%t", teams, rule, free)
				}
			}
		}
	}
}
