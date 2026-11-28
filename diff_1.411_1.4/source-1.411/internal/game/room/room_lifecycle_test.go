package room

import "testing"

func TestRoomLifecycleOwnerAutomaticReadyDoesNotBecomeStart(t *testing.T) {
	state, err := New(7, Member{PlayerID: 1, TeamID: 1}, MatchSettings{GameType: GameTypeAdventure, Map: FixedMapSelection(1601)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.Join(Member{PlayerID: 2, TeamID: 1}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		before := state.Snapshot()
		after, err := state.TransferNextOwner(before.OwnerID, before.Signup.Instance, before.Revision)
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < 3; n++ {
			s, err := state.SetReady(after.OwnerID, true)
			if err != nil || s.Revision != after.Revision || s.Phase != PhasePreparing || s.ActiveGameID != 0 {
				t.Fatal("automatic READY changed owner or started a match", s, err)
			}
			for _, m := range s.Members {
				if m.PlayerID == s.OwnerID && m.Ready {
					t.Fatal("owner remained ready")
				}
			}
		}
		peer := uint16(1)
		if after.OwnerID == 1 {
			peer = 2
		}
		if _, err = state.SetReady(peer, true); err != nil {
			t.Fatal(err)
		}
		if err = state.ValidateStart(after.OwnerID); err != nil {
			t.Fatal("successor cannot start", err)
		}
	}
	s := state.Snapshot()
	if _, err = state.StartMatch(88); err != nil {
		t.Fatal(err)
	}
	if _, err = state.TransferNextOwner(s.OwnerID, s.Signup.Instance, s.Revision); err == nil {
		t.Fatal("transfer raced past GAME_START")
	}
	if _, err = state.SetReady(s.OwnerID, true); err == nil {
		t.Fatal("READY mutated running game")
	}
}

func TestRoomLifecycleCachedDifficultyIsNeutralAtBothAdmissionEntrypoints(t *testing.T) {
	settings := MatchSettings{GameType: GameTypeAdventure, Map: FixedMapSelection(1601), AdventureDifficulty: 9}
	state, err := New(7, Member{PlayerID: 1, TeamID: 1}, settings)
	if err != nil {
		t.Fatal(err)
	}
	before := state.Snapshot()
	if before.Settings.AdventureDifficulty != 0 {
		t.Fatal("constructor restored retired cached difficulty")
	}
	for level := byte(1); level <= 9; level++ {
		if _, err := state.SetAdventureDifficulty(1, before.Signup.Instance, before.Revision, level); err == nil {
			t.Fatal("nonzero request accepted", level)
		}
		if after := state.Snapshot(); after.Revision != before.Revision || after.Settings.AdventureDifficulty != 0 {
			t.Fatal("refusal changed room", after)
		}
	}
	after, err := state.UpdateMatchSettings(1, settings)
	if err != nil || after.Settings.AdventureDifficulty != 0 {
		t.Fatal("old map/settings cache restored difficulty", after, err)
	}
}

func TestRoomLifecycleAllStandardModesRejectUnbalancedTeams(t *testing.T) {
	for _, mode := range []byte{1, 2, 3, 4, 5, 6, 7, 8, 9} {
		s, err := New(7, Member{PlayerID: 1, TeamID: 1}, MatchSettings{GameType: GameTypeCompetitiveNoItem, Map: FixedMapSelection(1001), CompetitiveMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []uint16{2, 3} {
			if _, err = s.Join(Member{PlayerID: id, TeamID: 2}); err != nil {
				t.Fatal(err)
			}
			if _, err = s.SetReady(id, true); err != nil {
				t.Fatal(err)
			}
		}
		if err = s.ValidateStart(1); err == nil {
			t.Fatalf("mode%d asymmetric admission=%v", mode, err)
		}
	}
}
