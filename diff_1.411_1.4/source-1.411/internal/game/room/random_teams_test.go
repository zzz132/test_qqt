package room

import "testing"

func TestRandomTeamsPreserveReadinessAndPublishBalancedMatchTeams(t *testing.T) {
	state, err := New(1, Member{PlayerID: 1, TeamID: 8}, MatchSettings{Map: RandomMapSelection(), RandomTeams: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = state.ValidateStart(1); err == nil {
		t.Fatal("single player accepted")
	}
	if _, err = state.Join(Member{PlayerID: 2, TeamID: 8}); err != nil {
		t.Fatal(err)
	}
	if err = state.ValidateStart(1); err == nil {
		t.Fatal("unready peer accepted")
	}
	if _, err = state.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if err = state.ValidateStart(1); err != nil {
		t.Fatalf("same old colors must be allowed: %v", err)
	}
	if err = state.ValidateStart(2); err == nil {
		t.Fatal("non-owner start accepted")
	}
	if err = state.SetMatchTeams(99, map[uint16]byte{1: 1, 2: 2}); err == nil {
		t.Fatal("team mutation before start")
	}
	if _, err = state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	for _, teams := range []map[uint16]byte{{1: 1}, {1: 1, 2: 1}, {1: 1, 3: 2}, {1: 0, 2: 2}} {
		if err = state.SetMatchTeams(99, teams); err == nil {
			t.Fatalf("invalid teams accepted: %v", teams)
		}
		for _, m := range state.Snapshot().Members {
			if m.TeamID != 8 {
				t.Fatal("rejected teams changed room")
			}
		}
	}
	if err = state.SetMatchTeams(99, map[uint16]byte{1: 1, 2: 2}); err != nil {
		t.Fatal(err)
	}
	for _, m := range state.Snapshot().Members {
		if m.TeamID != byte(m.PlayerID) {
			t.Fatalf("team not saved: %+v", m)
		}
	}
}

func TestRandomTeamsRejectOddHumanCountDespiteSoloOrTopologyOptions(t *testing.T) {
	state, err := New(1, Member{PlayerID: 1, TeamID: 1}, MatchSettings{Map: RandomMapSelection(), RandomTeams: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint16{2, 3} {
		if _, err = state.Join(Member{PlayerID: id, TeamID: 1, Ready: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, option := range []StartValidationOptions{{}, {AllowSinglePlayerCompetitive: true}, {DeferCompetitiveTopology: true}, {VirtualCompetitiveTeamIDs: []byte{2}}} {
		if err = state.ValidateStartWithOptions(1, option); err == nil {
			t.Fatal("odd roster accepted")
		}
	}
}
