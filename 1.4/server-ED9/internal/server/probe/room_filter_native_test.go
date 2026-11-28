package probe

import (
	"encoding/binary"
	"io"
	"testing"

	lobbystate "qqtang/internal/game/lobby"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// These are literal uiSelRoom.pyc menu IDs, also observed at the retail
// QQTSection request boundary. Deriving them from the decoder would hide drift.
var nativeRoomFilterModes = []byte{1, 2, 3, 4, 5, 6, 7, 8, 13}

func TestRoomFilterNativeMenuRequestsAcrossMixedRooms(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	wantRooms := make(map[byte][]uint16)
	for round := 0; round < 3; round++ {
		for _, mode := range nativeRoomFilterModes {
			id := uint16(round*20) + uint16(mode)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID = id
			session := &connectionSession{UIN: 1000000 + uint32(id), Profile: profile}
			if err := server.createSessionRoom(session, id, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
				t.Fatal(err)
			}
			_, err := server.worldState().UpdateMatchSettings(sessionWorldUIN(session), roomstate.MatchSettings{
				Map: roomstate.FixedMapSelection(1000 + uint32(mode)), GameType: roomstate.GameTypeCompetitiveNoItem, CompetitiveMode: mode,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantRooms[mode] = append(wantRooms[mode], id)
		}
	}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 100
	viewer := &connectionSession{UIN: 1000100, Profile: profile}
	if err := server.worldState().EnterLobby(viewer.UIN, viewer.Profile); err != nil {
		t.Fatal(err)
	}
	for _, mode := range nativeRoomFilterModes {
		for page, roomID := range wantRooms[mode] {
			payload := make([]byte, 15)
			binary.BigEndian.PutUint32(payload, viewer.UIN)
			payload[8] = 2 // retail waiting-room selection
			binary.BigEndian.PutUint16(payload[9:], roomID)
			binary.BigEndian.PutUint16(payload[11:], 1)
			payload[13], payload[14] = mode, byte(roomstate.GameTypeCompetitiveNoItem)
			packet := testLocalRoutedPacketWithPayload(t, game.RoomListCommand, 3, 1, profile.PlayerID, viewer.UIN, payload)
			request, err := game.DecodeLocalRoomListRequest(packet)
			if err != nil {
				t.Fatal(err)
			}
			entries, err := server.roomListPage(viewer, request)
			if err != nil || len(entries) != 1 || entries[0].RoomID != roomID {
				t.Fatalf("native menu %d page %d: %+v / %v, want room %d", mode, page, entries, err, roomID)
			}
			response, err := game.BuildRoomListResponse(packet, entries)
			if err != nil {
				t.Fatal(err)
			}
			wire, err := game.InspectLocalPacket(response)
			if err != nil || wire.Payload[len(wire.Payload)-3] != mode || wire.Payload[2] != 2 {
				t.Fatalf("native menu %d response lost its exact mode/operation: %+v / %v", mode, wire, err)
			}
		}
	}
}

func TestRoomFilterNativeStatesClassesAndUnknownModes(t *testing.T) {
	for _, mode := range nativeRoomFilterModes {
		for _, class := range []byte{0, 1, 3} {
			room := lobbystate.RoomSummary{RoomID: 1, GameType: class, GameMode: mode, Phase: lobbystate.RoomPhasePreparing}
			for _, selected := range nativeRoomFilterModes {
				request := game.RoomListRequest{GameType: class, GameMode: game.RoomListGameModeFilter(selected), Operation: 2}
				if got := roomMatchesListRequest(room, request); got != (selected == mode) {
					t.Fatalf("class %d menu %d room mode %d match=%t", class, selected, mode, got)
				}
			}
			room.Phase = lobbystate.RoomPhaseInMatch
			if !roomMatchesListRequest(room, game.RoomListRequest{GameType: class, GameMode: 0, Operation: 1}) ||
				roomMatchesListRequest(room, game.RoomListRequest{GameType: class, GameMode: 0, Operation: 2}) ||
				roomMatchesListRequest(room, game.RoomListRequest{GameType: 2, GameMode: 0, Operation: 1}) {
				t.Fatalf("class/state boundary changed: %+v", room)
			}
		}
	}
	room := lobbystate.RoomSummary{GameType: 0, GameMode: 1, Phase: lobbystate.RoomPhasePreparing}
	for _, unknown := range []byte{9, 10, 11, 12, 14, 15, 255} {
		if roomMatchesListRequest(room, game.RoomListRequest{GameType: 0, GameMode: game.RoomListGameModeFilter(unknown), Operation: 2}) {
			t.Fatalf("unknown mode %d exposed a room", unknown)
		}
	}
}
