package room

import (
	"reflect"
	"sync"
	"testing"
)

func ownerTransferRoom(t *testing.T) *State {
	t.Helper()
	s, err := New(11, Member{PlayerID: 80, TeamID: 1, SeatID: 2}, MatchSettings{Map: FixedMapSelection(1623), GameType: GameTypeAdventure, AdventureDifficulty: 7})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []Member{{PlayerID: 90, SeatID: 1, TeamID: 2}, {PlayerID: 3, SeatID: 4, TeamID: 1}, {PlayerID: 2, SeatID: 3, TeamID: 2}} {
		if _, err = s.Join(m); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestRoomOwnerTransferUsesSeatOrderAndWraps(t *testing.T) {
	s := ownerTransferRoom(t)
	before := s.Snapshot()
	for _, want := range []uint16{2, 3, 90, 80, 2} {
		b := s.Snapshot()
		after, err := s.TransferNextOwner(b.OwnerID, b.Signup.Instance, b.Revision)
		if err != nil || after.OwnerID != want {
			t.Fatalf("owner=%d want=%d err=%v", after.OwnerID, want, err)
		}
		if after.Revision != b.Revision+1 || after.Signup.Instance != b.Signup.Instance || after.Signup.Epoch != b.Signup.Epoch+1 {
			t.Fatal("invalid generation transition")
		}
		if !reflect.DeepEqual(after.Settings, before.Settings) || !reflect.DeepEqual(after.Properties, before.Properties) || !reflect.DeepEqual(after.LockedSeats, before.LockedSeats) || !reflect.DeepEqual(after.Members, before.Members) {
			t.Fatal("transfer changed room configuration, seats, teams, roles or membership")
		}
	}
}

func TestRoomOwnerTransferRejectsStaleUnauthorizedAndPlaying(t *testing.T) {
	for _, scenario := range []string{"non_owner", "outsider", "wrong_instance", "stale_revision", "playing", "settling", "solo"} {
		t.Run(scenario, func(t *testing.T) {
			s := ownerTransferRoom(t)
			b := s.Snapshot()
			actor, instance, revision := b.OwnerID, b.Signup.Instance, b.Revision
			switch scenario {
			case "non_owner":
				actor = 2
			case "outsider":
				actor = 999
			case "wrong_instance":
				instance++
			case "stale_revision":
				revision--
			case "playing", "settling":
				if _, err := s.StartMatch(77); err != nil {
					t.Fatal(err)
				}
				if scenario == "settling" {
					if _, err := s.BeginSettlement(77); err != nil {
						t.Fatal(err)
					}
				}
			case "solo":
				for _, id := range []uint16{2, 3, 90} {
					if _, err := s.Leave(id, LeaveVoluntary); err != nil {
						t.Fatal(err)
					}
				}
			}
			b = s.Snapshot()
			if scenario == "playing" || scenario == "settling" || scenario == "solo" {
				revision = b.Revision
			}
			if _, err := s.TransferNextOwner(actor, instance, revision); err == nil {
				t.Fatal("invalid handover succeeded")
			}
			if !reflect.DeepEqual(s.Snapshot(), b) {
				t.Fatal("rejection changed state")
			}
		})
	}
}

func TestRoomOwnerTransferClearsReadyAndRevokesSignup(t *testing.T) {
	s := ownerTransferRoom(t)
	s.mu.Lock()
	s.signup.Phase = SignupOpen
	s.signup.Enrolled = []uint16{80, 2, 3, 90}
	for id, m := range s.members {
		m.Ready = true
		s.members[id] = m
	}
	s.mu.Unlock()
	b := s.Snapshot()
	a, err := s.TransferNextOwner(b.OwnerID, b.Signup.Instance, b.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if a.Signup.Phase != SignupDraft || a.Signup.Reason != "owner_changed" || len(a.Signup.Enrolled) != 0 {
		t.Fatal("old signup authorization retained")
	}
	for _, m := range a.Members {
		if m.Ready {
			t.Fatal("old readiness retained")
		}
	}
	if _, err = s.UpdateMatchSettings(80, a.Settings); err == nil {
		t.Fatal("former owner retained settings authority")
	}
	if _, err = s.UpdateMatchSettings(2, a.Settings); err != nil {
		t.Fatal("new owner cannot change settings", err)
	}
}

func TestRoomOwnerTransferDuplicateConcurrentRequestCommitsOnce(t *testing.T) {
	s := ownerTransferRoom(t)
	b := s.Snapshot()
	var wg sync.WaitGroup
	results := make(chan bool, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.TransferNextOwner(b.OwnerID, b.Signup.Instance, b.Revision)
			results <- err == nil
		}()
	}
	wg.Wait()
	close(results)
	n := 0
	for ok := range results {
		if ok {
			n++
		}
	}
	if n != 1 || s.Snapshot().OwnerID != 2 || s.Snapshot().Revision != b.Revision+1 {
		t.Fatal("duplicate transfer committed", n)
	}
}
