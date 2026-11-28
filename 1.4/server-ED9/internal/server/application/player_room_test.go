package application

import (
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestPlayerRoomRequiresAccountAndCurrentMember(t *testing.T) {
	for _, scenario := range []string{"valid", "missing room", "missing member", "wrong section", "left and reused"} {
		t.Run(scenario, func(t *testing.T) {
			world := NewWorld()
			profile := game.DefaultPlayerProfile()
			profile.PlayerID, profile.SectionID = 2, 2
			if err := world.EnterLobby(1000002, profile); err != nil {
				t.Fatal(err)
			}
			settings := roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeCompetitiveNoItem}
			if _, err := world.CreateRoomWithID(1000002, profile, 17, settings, roomstate.Properties{}); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "missing room":
				delete(world.rooms, 17)
			case "missing member":
				if _, err := world.rooms[17].state.Leave(2, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "wrong section":
				world.rooms[17].sectionID = 3
			case "left and reused":
				if _, err := world.LeaveRoom(1000002, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				profile.PlayerID = 3
				if err := world.EnterLobby(1000003, profile); err != nil {
					t.Fatal(err)
				}
				if _, err := world.CreateRoomWithID(1000003, profile, 17, settings, roomstate.Properties{}); err != nil {
					t.Fatal(err)
				}
			}
			membership, room, valid := world.PlayerRoom(1000002)
			if valid != (scenario == "valid") {
				t.Fatalf("room membership: %+v, %+v, %v", membership, room, valid)
			}
			if valid && (membership.SectionID != 2 || membership.RoomID != 17 || membership.PlayerID != 2 || room.RoomID != 17) {
				t.Fatalf("wrong projection: %+v / %+v", membership, room)
			}
		})
	}
	for _, world := range []*World{nil, NewWorld()} {
		if _, _, valid := world.PlayerRoom(0); valid {
			t.Fatal("zero account accepted")
		}
		if _, _, valid := world.PlayerRoom(1000002); valid {
			t.Fatal("unknown account accepted")
		}
	}
}
