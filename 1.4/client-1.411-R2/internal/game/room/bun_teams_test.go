package room

import (
	"fmt"
	"reflect"
	"testing"
)

func TestBunStartRequiresExactlyTwoEqualCamps(t *testing.T) {
	layouts := [][]byte{{1, 8}, {1, 1, 8, 8}, {1, 1, 1, 8, 8, 8}, {1, 1, 1, 1, 8, 8, 8, 8},
		{1, 8, 8}, {1, 8, 8, 8}, {1, 1, 8, 8, 8}, {1, 1, 8, 8, 8, 8}, {1, 1, 1, 8, 8, 8, 8}, {1, 1, 1}, {1, 2, 3}}
	for _, free := range []bool{false, true} {
		for _, teams := range layouts {
			t.Run(fmt.Sprintf("%v/free_%t", teams, free), func(t *testing.T) {
				state, err := New(11, Member{PlayerID: 1, TeamID: teams[0]}, MatchSettings{GameType: GameTypeCompetitiveNoItem, Map: FixedMapSelection(801), CompetitiveMode: 3})
				if err != nil {
					t.Fatal(err)
				}
				for i, team := range teams[1:] {
					if _, err = state.Join(Member{PlayerID: uint16(i + 2), TeamID: team, Ready: true}); err != nil {
						t.Fatal(err)
					}
				}
				if free {
					if _, err = state.UpdateProperties(1, Properties{Flag: PropertyFlagFreeRule}); err != nil {
						t.Fatal(err)
					}
				}
				before := state.Snapshot()
				countA, countB := 0, 0
				for _, team := range teams {
					if team == 1 {
						countA++
					} else if team == 8 {
						countB++
					}
				}
				allowed := countA > 0 && countA == countB && countA+countB == len(teams)
				if err = state.ValidateStart(1); (err == nil) != allowed {
					t.Fatalf("ValidateStart=%v allowed=%t", err, allowed)
				}
				if after := state.Snapshot(); !reflect.DeepEqual(before, after) {
					t.Fatal("validation mutated ready flags or room state", before, after)
				}
				if state.ValidateStart(2) == nil {
					t.Fatal("nonowner started Bun")
				}
				if allowed {
					if _, err = state.SetReady(2, false); err != nil {
						t.Fatal(err)
					}
					if state.ValidateStart(1) == nil {
						t.Fatal("unready Bun peer started")
					}
				}
			})
		}
	}
}

func TestBunVirtualProjectionStillUsesEqualTeamsAndRandomHumanGate(t *testing.T) {
	for _, free := range []bool{false, true} {
		s, err := New(12, Member{PlayerID: 1, TeamID: 1}, MatchSettings{GameType: GameTypeCompetitiveNoItem, Map: FixedMapSelection(801), CompetitiveMode: 3})
		if err != nil {
			t.Fatal(err)
		}
		if free {
			if _, err = s.UpdateProperties(1, Properties{Flag: PropertyFlagFreeRule}); err != nil {
				t.Fatal(err)
			}
		}
		if err = s.ValidateStartWithOptions(1, StartValidationOptions{VirtualCompetitiveTeamIDs: []byte{8}}); err != nil {
			t.Fatal("balanced virtual roster rejected", err)
		}
		for _, virtual := range [][]byte{{8, 8}, {1}, {9}, {1, 1, 1, 1, 1, 1, 1, 8}} {
			before := s.Snapshot()
			if s.ValidateStartWithOptions(1, StartValidationOptions{VirtualCompetitiveTeamIDs: virtual}) == nil {
				t.Fatal("bad projection accepted", virtual)
			}
			if !reflect.DeepEqual(before, s.Snapshot()) {
				t.Fatal("rejected projection mutated members")
			}
		}
		if _, err = s.Join(Member{PlayerID: 2, TeamID: 1, Ready: true}); err != nil {
			t.Fatal(err)
		}
		settings := s.Snapshot().Settings
		settings.RandomTeams = true
		if _, err = s.UpdateMatchSettings(1, settings); err != nil {
			t.Fatal(err)
		}
		if s.ValidateStartWithOptions(1, StartValidationOptions{VirtualCompetitiveTeamIDs: []byte{8, 8}}) == nil {
			t.Fatal("random humans accepted virtual players")
		}
		if len(s.Snapshot().Members) != 2 {
			t.Fatal("virtual players leaked into membership")
		}
	}
}
