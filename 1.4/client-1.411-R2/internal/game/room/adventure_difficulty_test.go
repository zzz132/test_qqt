package room

import "testing"

func TestAdventureDifficultyOwnerRevisionReadyAndMatchFreeze(t *testing.T) {
	state, err := New(7, Member{PlayerID: 1, TeamID: 1}, MatchSettings{Map: FixedMapSelection(1623), GameType: GameTypeAdventure})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.Join(Member{PlayerID: 2, TeamID: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = state.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	before := state.Snapshot()
	for _, test := range []struct {
		owner              uint16
		instance, revision uint64
		level              byte
	}{
		{2, before.Signup.Instance, before.Revision, 1}, {1, before.Signup.Instance + 1, before.Revision, 1},
		{1, before.Signup.Instance, before.Revision - 1, 1}, {1, before.Signup.Instance, before.Revision, 10},
	} {
		if _, err = state.SetAdventureDifficulty(test.owner, test.instance, test.revision, test.level); err == nil {
			t.Fatalf("invalid setting accepted: %+v", test)
		}
		if state.Snapshot().Revision != before.Revision {
			t.Fatal("rejected command mutated room")
		}
	}
	if _, err = state.SetAdventureDifficulty(1, before.Signup.Instance, before.Revision, 9); err == nil {
		t.Fatal("retired difficulty accepted")
	}
	after, err := state.SetAdventureDifficulty(1, before.Signup.Instance, before.Revision, 0)
	if err != nil || after.Settings.AdventureDifficulty != 0 || after.Revision != before.Revision || !after.Members[1].Ready {
		t.Fatal("zero reset changed ordinary ready state", after, err)
	}
	if _, err = state.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	playing := state.Snapshot()
	if _, err = state.SetAdventureDifficulty(1, playing.Signup.Instance, playing.Revision, 0); err == nil {
		t.Fatal("in-match settings changed")
	}
}

func TestAdventureDifficultyRejectsCompetitiveAndInvalidSettings(t *testing.T) {
	state, err := New(8, Member{PlayerID: 1, TeamID: 1}, MatchSettings{Map: FixedMapSelection(901), GameType: GameTypeCompetitiveItem})
	if err != nil {
		t.Fatal(err)
	}
	s := state.Snapshot()
	if _, err = state.SetAdventureDifficulty(1, s.Signup.Instance, s.Revision, 1); err == nil {
		t.Fatal("competitive choice accepted")
	}
	settings := s.Settings
	settings.AdventureDifficulty = 1
	if err = settings.Validate(); err == nil {
		t.Fatal("competitive settings carry difficulty")
	}
	settings.GameType = GameTypeAdventure
	settings.AdventureDifficulty = 255
	if err = settings.Validate(); err == nil {
		t.Fatal("invalid difficulty accepted")
	}
}
