package mapdata

import (
	"errors"
	"fmt"
	"testing"
)

func TestNativeCompetitiveTeamLayouts(t *testing.T) {
	for _, spec := range CompetitiveRuleSpecs() {
		balanced := spec.NativeID == 3 || spec.NativeID == 6 || spec.NativeID == 7 || spec.NativeID == 8 || spec.NativeID == 13
		if spec.BalancedTeams != balanced {
			t.Fatalf("rule %d balanced-team policy = %t, want %t", spec.NativeID, spec.BalancedTeams, balanced)
		}
		entry := CompetitiveMap{NativeRule: spec.NativeID}
		for _, tc := range []struct {
			name  string
			teams []byte
			valid bool
		}{
			{"1v1", []byte{1, 8}, true},
			{"2v2", []byte{3, 8, 3, 8}, true},
			{"3v3", []byte{2, 4, 2, 4, 2, 4}, true},
			{"4v4", []byte{8, 5, 8, 5, 8, 5, 8, 5}, true},
			{"3v1", []byte{1, 1, 1, 2}, false},
			{"4v2", []byte{1, 1, 1, 1, 2, 2}, false},
			{"5v1", []byte{1, 1, 1, 1, 1, 2}, false},
			{"7v1", []byte{1, 1, 1, 1, 1, 1, 1, 2}, false},
			{"one_color", []byte{3, 3, 3, 3}, false},
			{"three_equal_teams", []byte{1, 2, 3, 1, 2, 3}, false},
			{"four_equal_teams", []byte{1, 2, 3, 4}, false},
			{"5v5", []byte{1, 1, 1, 1, 1, 2, 2, 2, 2, 2}, false},
			{"zero_color", []byte{0, 1}, false},
			{"invalid_color", []byte{1, 9}, false},
		} {
			t.Run(fmt.Sprintf("rule_%d/%s", spec.NativeID, tc.name), func(t *testing.T) {
				err := entry.ValidateParticipantTeams(tc.teams)
				if (err == nil) != (!balanced || tc.valid) {
					t.Fatalf("teams %v: %v", tc.teams, err)
				}
				if err != nil {
					var layoutError *NativeTeamLayoutError
					if !errors.As(err, &layoutError) || layoutError.NativeRule != spec.NativeID {
						t.Fatalf("missing layout diagnostic: %v", err)
					}
				}
			})
		}
	}
}

func TestNativeCompetitiveParticipantCount(t *testing.T) {
	for _, spec := range CompetitiveRuleSpecs() {
		entry := CompetitiveMap{NativeRule: spec.NativeID}
		for _, count := range []int{1, 2, 3, 4, 5, 6, 7, 8} {
			err := entry.ValidateParticipantCount(count)
			wantRejected := (spec.NativeID == 3 || spec.NativeID == 6 || spec.NativeID == 7 || spec.NativeID == 8 || spec.NativeID == 13) && count%2 != 0
			if (err != nil) != wantRejected {
				t.Fatalf("rule %d count %d: %v", spec.NativeID, count, err)
			}
			if err != nil {
				var countError *NativeParticipantCountError
				if !errors.As(err, &countError) || countError.Count != count || countError.NativeRule != spec.NativeID {
					t.Fatalf("lost rejection details: %v", err)
				}
			}
		}
	}
}

func TestRandomMapsRespectNativeParticipantCount(t *testing.T) {
	catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
		1: {ID: 1, NativeRule: 1, Selectable: true, PlayerLimit: 8},
		3: {ID: 3, NativeRule: 3, Selectable: true, PlayerLimit: 8},
		6: {ID: 6, NativeRule: 6, Selectable: true, PlayerLimit: 8},
	}}
	for _, mode := range []uint32{3, 6} {
		_, err := catalog.RandomEligibleCompetitive(mode, 3, 0, 0, false)
		var countError *NativeParticipantCountError
		if !errors.As(err, &countError) {
			t.Fatalf("mode %d did not reject odd count: %v", mode, err)
		}
		if _, err = catalog.RandomEligibleCompetitive(mode, 4, 0, 0, false); err != nil {
			t.Fatalf("mode %d rejected four players: %v", mode, err)
		}
	}
	if got, err := catalog.RandomEligibleTeamMap(3, 0, 0, false); err == nil {
		t.Fatalf("three-player team pool selected incompatible map %+v", got)
	}
	for i := 0; i < 8; i++ {
		got, err := catalog.randomEligibleCompetitive([]uint32{1, 3, 6}, 3, 0, 0, false)
		if err != nil || got.ID != 1 {
			t.Fatalf("mixed pool selected an incompatible map: %+v %v", got, err)
		}
	}
}
