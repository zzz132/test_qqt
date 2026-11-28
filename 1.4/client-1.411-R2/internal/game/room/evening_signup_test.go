package room

import "testing"

func TestEveningSignupConfigurationFreezeAndHostMigration(t *testing.T) {
	settings := MatchSettings{Map: FixedMapSelection(212), GameType: GameTypeCompetitiveNoItem}
	state, err := New(7, Member{PlayerID: 1, TeamID: 1}, settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.Join(Member{PlayerID: 2, TeamID: 2}); err != nil {
		t.Fatal(err)
	}
	change := func(id uint16, action string) Snapshot {
		t.Helper()
		s := state.Snapshot()
		out, e := state.ChangeSignup(id, s.Signup.Instance, s.Signup.Epoch, action)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	opened := change(1, "open")
	if _, err = state.Join(Member{PlayerID: 3, TeamID: 2, Ready: true}); err != nil {
		t.Fatal(err)
	}
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == 3 && member.Ready {
			t.Fatal("new member imported readiness before enrollment")
		}
	}
	if _, err = state.Leave(3, LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if _, err = state.SetReady(2, true); err == nil {
		t.Fatal("unregistered native ready accepted")
	}
	change(2, "join")
	change(2, "ready")
	if _, err = state.UpdateMatchSettings(1, settings); err != nil {
		t.Fatal(err)
	}
	if !state.Snapshot().Signup.Contains(2) {
		t.Fatal("identical configuration cleared consent")
	}
	settings.Map = FixedMapSelection(216)
	if _, err = state.UpdateMatchSettings(1, settings); err != nil {
		t.Fatal(err)
	}
	s := state.Snapshot()
	if len(s.Signup.Enrolled) != 0 || s.Signup.Phase != SignupDraft || s.Members[1].Ready {
		t.Fatal("configuration retained enrollment/ready")
	}
	if _, err = state.ChangeSignup(2, opened.Signup.Instance, opened.Signup.Epoch, "join"); err == nil {
		t.Fatal("stale config accepted")
	}
	change(1, "open")
	change(2, "join")
	change(2, "ready")
	frozen, err := state.StartMatch(77)
	if err != nil {
		t.Fatal(err)
	}
	if frozen.Signup.Phase != SignupFrozen || len(frozen.Signup.FrozenPlayers) != 2 || frozen.Signup.FrozenSettings.Map.MapID != 216 {
		t.Fatal("start did not freeze")
	}
	if _, err = state.ChangeSignup(2, frozen.Signup.Instance, frozen.Signup.Epoch, "leave"); err == nil {
		t.Fatal("active roster changed")
	}
	if _, err = state.CompleteMatch(77); err != nil {
		t.Fatal(err)
	}
	change(1, "open")
	change(2, "join")
	if _, err = state.Leave(1, LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	s = state.Snapshot()
	if s.OwnerID != 2 || s.Signup.Phase != SignupDraft || len(s.Signup.Enrolled) != 0 {
		t.Fatal("new host inherited old offer")
	}
	another, err := New(7, Member{PlayerID: 2, TeamID: 1}, settings)
	if err != nil {
		t.Fatal(err)
	}
	if another.Snapshot().Signup.Instance == s.Signup.Instance {
		t.Fatal("reused room retained instance")
	}
}
