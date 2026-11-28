package application

import (
	"sync"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestWorldContestRoomsSharePoolAndReuseReleasedNumbers(t *testing.T) {
	world := NewWorld()
	settings := roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1650), GameType: roomstate.GameTypeAdventure, PlayerLimit: 1}
	seen := make(map[uint16]uint32)
	for i := 1; i <= 400; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i)
		uin := uint32(1000000 + i)
		if err := world.EnterLobby(uin, profile); err != nil {
			t.Fatal(err)
		}
		create := world.CreateRoomWithTeam
		want := uint16((i + 1) / 2)
		if i%2 == 0 {
			create = world.CreateContestRoomWithTeam
			want = uint16(401 - i/2)
		}
		created, err := create(uin, profile, 1, settings, roomstate.Properties{})
		if err != nil || created.RoomID != want {
			t.Fatalf("create %d = %d, want %d: %v", i, created.RoomID, want, err)
		}
		if seen[created.RoomID] != 0 {
			t.Fatalf("duplicate room %d", created.RoomID)
		}
		seen[created.RoomID] = uin
		if _, err := create(uin, profile, 1, settings, roomstate.Properties{}); err == nil {
			t.Fatal("duplicate creation succeeded")
		}
	}
	extra := game.DefaultPlayerProfile()
	extra.PlayerID = 401
	const extraUIN = uint32(1000401)
	if err := world.EnterLobby(extraUIN, extra); err != nil {
		t.Fatal(err)
	}
	if _, err := world.CreateContestRoomWithTeam(extraUIN, extra, 1, settings, roomstate.Properties{}); err == nil {
		t.Fatal("full event pool overflowed")
	}
	if _, err := world.CreateRoom(extraUIN, extra, settings, roomstate.Properties{}); err == nil {
		t.Fatal("full normal pool overflowed")
	}
	for _, id := range []uint16{1, 400} {
		if _, err := world.LeaveRoom(seen[id], roomstate.LeaveVoluntary); err != nil {
			t.Fatal(err)
		}
	}
	created, err := world.CreateContestRoomWithTeam(extraUIN, extra, 1, settings, roomstate.Properties{})
	if err != nil || created.RoomID != 400 {
		t.Fatalf("event reuse = %d %v", created.RoomID, err)
	}
	if _, err = world.LeaveRoom(extraUIN, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	created, err = world.CreateRoom(extraUIN, extra, settings, roomstate.Properties{})
	if err != nil || created.RoomID != 1 {
		t.Fatalf("normal reuse = %d %v", created.RoomID, err)
	}
}

func TestWorldContestRoomsConcurrentAllocation(t *testing.T) {
	world := NewWorld()
	const count = 80
	start := make(chan struct{})
	results := make(chan uint16, count)
	var workers sync.WaitGroup
	for i := 1; i <= count; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			profile := game.DefaultPlayerProfile()
			profile.PlayerID = uint16(i)
			uin := uint32(1000000 + i)
			if err := world.EnterLobby(uin, profile); err != nil {
				t.Error(err)
				return
			}
			<-start
			create := world.CreateRoomWithTeam
			if i%2 == 0 {
				create = world.CreateContestRoomWithTeam
			}
			created, err := create(uin, profile, 1, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1650), GameType: roomstate.GameTypeAdventure}, roomstate.Properties{})
			if err != nil {
				t.Error(err)
				return
			}
			if (i%2 == 0 && created.RoomID < 361) || (i%2 != 0 && created.RoomID > 40) {
				t.Errorf("wrong allocation direction: %d", created.RoomID)
			}
			results <- created.RoomID
		}(i)
	}
	close(start)
	workers.Wait()
	close(results)
	seen := make(map[uint16]bool)
	for id := range results {
		if seen[id] {
			t.Errorf("duplicate room %d", id)
		}
		seen[id] = true
	}
	if len(seen) != count {
		t.Fatalf("rooms = %d", len(seen))
	}
}

func TestWorldContestRoomsRespectLoginPoolAndCeiling(t *testing.T) {
	for _, tc := range []struct{ first, count, want uint16 }{{1, 2, 2}, {100, 50, 149}, {300, 200, 400}, {401, 100, 0}, {65500, 36, 0}} {
		world := NewWorld()
		profile := game.DefaultPlayerProfile()
		profile.MinimumRoomID, profile.RoomCount = tc.first, tc.count
		if err := world.EnterLobby(1000001, profile); err != nil {
			t.Fatal(err)
		}
		created, err := world.CreateContestRoomWithTeam(1000001, profile, 1, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(1650), GameType: roomstate.GameTypeAdventure}, roomstate.Properties{})
		if created.RoomID != tc.want || (err != nil) != (tc.want == 0) {
			t.Fatalf("pool %+v: id=%d err=%v", tc, created.RoomID, err)
		}
	}
}
