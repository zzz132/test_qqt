package probe

import (
	"fmt"
	"io"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomListPagesAndEnterRoomBeyond100(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	profile := game.DefaultPlayerProfile()
	for index := uint16(1); index <= 400; index++ {
		profile.PlayerID = index
		uin := uint32(1_000_000) + uint32(index)
		if err := server.worldState().EnterLobby(uin, profile); err != nil {
			t.Fatal(err)
		}
		_, err := server.worldState().CreateRoom(uin, profile,
			roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeAdventure},
			roomstate.Properties{Name: fmt.Sprintf("room%03d", index)})
		if err != nil {
			t.Fatal(err)
		}
	}
	profile.PlayerID = 401
	session := &connectionSession{UIN: 1_000_401, Profile: profile}
	if err := server.worldState().EnterLobby(session.UIN, profile); err != nil {
		t.Fatal(err)
	}
	for _, first := range []uint16{97, 101, 393} {
		entries, err := server.roomListPage(session, game.RoomListRequest{
			StartRoomID: first, Number: 8, GameType: byte(roomstate.GameTypeAdventure), GameMode: game.RoomListFilterAllRooms,
		})
		if err != nil || len(entries) != 8 {
			t.Fatalf("page %d: %d rooms, %v", first, len(entries), err)
		}
		for index, entry := range entries {
			if entry.RoomID != first+uint16(index) {
				t.Fatalf("page %d: unexpected ID %d", first, entry.RoomID)
			}
		}
	}
	if _, _, err := server.enterSessionRoom(session, game.EnterRoomRequest{UIN: session.UIN, RoomID: 400}); err != nil {
		t.Fatalf("could not enter room 400: %v", err)
	}
	if session.RoomID != 400 {
		t.Fatalf("entered room = %d", session.RoomID)
	}
}
