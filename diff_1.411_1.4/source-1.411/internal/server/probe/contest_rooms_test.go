package probe

import (
	"io"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func contestRoomSession(id uint16, kind contests.Kind) *connectionSession {
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = id
	session := &connectionSession{UIN: 1000000 + uint32(id), Profile: profile}
	if kind.Valid() {
		session.contestPlan = &contestPlan{UIN: session.UIN, Kind: kind, MapID: 1650, PreparedAt: time.Now()}
		session.contestReady.Store(true)
	}
	return session
}

func TestContestRoomsVisibleSoloPagedAndReleased(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	speed, damage, normal := contestRoomSession(1, contests.Speedrun), contestRoomSession(2, contests.Damage), contestRoomSession(3, "")
	for i, session := range []*connectionSession{speed, damage, normal} {
		id, err := server.createAllocatedSessionRoom(session, byte(roomstate.GameTypeAdventure), 0, roomstate.Properties{})
		if err != nil || id != []uint16{400, 399, 1}[i] {
			t.Fatalf("room %d: %d %v", i, id, err)
		}
	}
	for _, session := range []*connectionSession{speed, damage} {
		state, _ := server.sessionRoom(session)
		if state.Snapshot().Capacity() != 1 {
			t.Fatal("event capacity is not solo")
		}
		if _, err := server.createAllocatedSessionRoom(session, 2, 0, roomstate.Properties{}); err == nil {
			t.Fatal("duplicate create accepted")
		}
		if _, joined, err := server.enterSessionRoom(session, game.EnterRoomRequest{UIN: session.UIN, RoomID: session.RoomID}); err != nil || joined {
			t.Fatalf("owner reentry failed: joined=%v %v", joined, err)
		}
		peer := contestRoomSession(4, "")
		if _, _, err := server.enterSessionRoom(peer, game.EnterRoomRequest{UIN: peer.UIN, RoomID: session.RoomID}); err == nil {
			t.Fatal("peer entered challenge")
		}
		if err := server.updateSessionRoomRandomMap(session, 0, 0); err == nil {
			t.Fatal("event changed to random map")
		}
		if err := server.updateSessionRoomGameType(session, 0, 0); err == nil {
			t.Fatal("event changed mode")
		}
		entry, err := server.roomLobbyPushEntry(session.Profile.SectionID, session.RoomID, false)
		if err != nil {
			t.Fatal(err)
		}
		players, capacity := game.UnpackRoomPopulation(entry.NumOfPlayer)
		if players != 1 || capacity != 1 || entry.Name == "" {
			t.Fatalf("event lobby card = %+v", entry)
		}
		if _, err := entry.MarshalNetworkBinary(); err != nil {
			t.Fatal(err)
		}
	}
	page, err := server.roomListPage(normal, game.RoomListRequest{GameType: 2, GameMode: game.RoomListFilterAllRooms, StartRoomID: 399, Number: 1})
	if err != nil || len(page) != 1 || page[0].RoomID != 399 || page[0].Name != "赛事-伤害挑战" {
		t.Fatalf("event page: %+v %v", page, err)
	}
	page, err = server.roomListPage(normal, game.RoomListRequest{GameType: 2, GameMode: game.RoomListFilterAllRooms, StartRoomID: 400, Number: 1})
	if err != nil || len(page) != 1 || page[0].RoomID != 400 || page[0].Name != "赛事-速通挑战" {
		t.Fatalf("next event page: %+v %v", page, err)
	}
	if _, err := server.worldState().StartMatchWithID(damage.UIN, 77); err != nil {
		t.Fatal(err)
	}
	page, err = server.roomListPage(normal, game.RoomListRequest{GameType: 2, GameMode: game.RoomListFilterAllRooms, StartRoomID: 399, Number: 1})
	if err != nil || len(page) != 1 || page[0].RoomID != 399 || page[0].RoomFlag&game.RoomListFlagPreparing != 0 {
		t.Fatalf("in-progress event disappeared or became joinable: %+v %v", page, err)
	}
	page, err = server.roomListPage(normal, game.RoomListRequest{GameType: 2, GameMode: game.RoomListFilterAllMaps, Operation: game.RoomListOperationRefresh, StartRoomID: 399, Number: 2})
	if err != nil || len(page) != 1 || page[0].RoomID != 400 {
		t.Fatalf("waiting-room filter changed: %+v %v", page, err)
	}
	if _, err := server.worldState().CompleteMatch(damage.UIN, 77); err != nil {
		t.Fatal(err)
	}
	// World must reject a second player even before the adapter's plan lookup.
	peer := contestRoomSession(5, "")
	if err := server.worldState().EnterLobby(peer.UIN, peer.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, 400, 1, 1); err == nil {
		t.Fatal("domain allowed non-solo membership")
	}
	if _, err := server.leaveSessionRoom(speed, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if server.contestPlanForRoom(400) != nil {
		t.Fatal("departed contest reservation retained")
	}
	entry, err := server.roomLobbyPushEntry(normal.Profile.SectionID, 400, true)
	if err != nil || entry.NumOfPlayer != 0 || entry.RoomFlag != game.RoomListFlagPreparing {
		t.Fatalf("bad deletion push: %+v %v", entry, err)
	}
	if id, err := server.createAllocatedSessionRoom(speed, 2, 0, roomstate.Properties{}); err != nil || id != 2 {
		t.Fatalf("ordinary room after event exit: %d %v", id, err)
	}
	replacement := contestRoomSession(6, contests.Damage)
	if id, err := server.createAllocatedSessionRoom(replacement, 2, 0, roomstate.Properties{}); err != nil || id != 400 {
		t.Fatalf("event number not reused: %d %v", id, err)
	}
	// A stale leave callback cannot delete the new room's ownership binding.
	server.releaseContestRoom(400, &contestPlan{UIN: speed.UIN})
	if p := server.contestPlanForRoom(400); p == nil || p.UIN != replacement.UIN {
		t.Fatal("stale release removed new event")
	}
}

func TestContestRoomsConcurrentKindsDoNotCollide(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	server.worldState() // initialize once before concurrent adapters
	var workers sync.WaitGroup
	start := make(chan struct{})
	for i := uint16(1); i <= 40; i++ {
		workers.Add(1)
		go func(id uint16) {
			defer workers.Done()
			kind := contests.Speedrun
			if id%2 == 0 {
				kind = contests.Damage
			}
			session := contestRoomSession(id, kind)
			<-start
			roomID, err := server.createAllocatedSessionRoom(session, 2, 0, roomstate.Properties{})
			if err != nil {
				t.Error(err)
				return
			}
			p := server.contestPlanForRoom(roomID)
			if roomID < 361 || roomID > 400 || p == nil || p.UIN != session.UIN || p.Kind != kind {
				t.Errorf("wrong binding for room %d", roomID)
			}
		}(i)
	}
	close(start)
	workers.Wait()
	if len(server.contestRooms) != 40 {
		t.Fatalf("bindings=%d", len(server.contestRooms))
	}
}

func TestContestRoomsExpiredPlanFallsBackToNormal(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	session := contestRoomSession(1, contests.Damage)
	session.contestPlan.PreparedAt = time.Now().Add(-3 * time.Minute)
	id, err := server.createAllocatedSessionRoom(session, 2, 0, roomstate.Properties{Name: "ordinary"})
	if err != nil || id != 1 || server.contestPlanForRoom(id) != nil {
		t.Fatalf("expired plan allocated event: %d %v", id, err)
	}
}

func TestContestRoomsQuickJoinStillFindsOrdinaryRoom(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	event, normal, peer := contestRoomSession(1, contests.Speedrun), contestRoomSession(2, ""), contestRoomSession(3, "")
	// An older live event can have a low number. Skip it rather than rejecting
	// quick-join before examining the later ordinary room.
	if err := server.createSessionRoom(event, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := server.createSessionRoom(normal, 2, 2); err != nil {
		t.Fatal(err)
	}
	if err := server.worldState().EnterLobby(peer.UIN, peer.Profile); err != nil {
		t.Fatal(err)
	}
	id, _, err := server.quickJoinSessionRoom(peer, game.JoinRoomRequest{UIN: peer.UIN, GameType: 2})
	if err != nil || id != 2 {
		t.Fatalf("quick join = %d %v", id, err)
	}
}
