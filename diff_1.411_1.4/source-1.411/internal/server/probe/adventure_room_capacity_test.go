package probe

import (
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestAdventureFifthPeerRejectedWithoutChangingRoom(t *testing.T) {
	server, _, _ := newRoomPeerUDPTestServer(t)
	for id := uint16(3); id <= 5; id++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = id
		uin := uint32(1_000_000) + uint32(id)
		if err := server.worldState().EnterLobby(uin, profile); err != nil {
			t.Fatal(err)
		}
		room, _ := server.worldState().Room(7)
		before := room.Snapshot()
		_, err := server.worldState().JoinRoom(uin, profile, 7, profile.GameInfo.RoleID, 1)
		if id <= 4 {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err == nil || !reflect.DeepEqual(before, room.Snapshot()) {
			t.Fatal("fifth adventure participant joined or rejection changed the room")
		}
	}
}
