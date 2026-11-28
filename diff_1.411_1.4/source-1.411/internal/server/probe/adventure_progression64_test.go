package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"testing"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestHighCourageProfileQueryAddsExactPrivateFollowUp(t *testing.T) {
	store := openStaffMuteStore(t)
	const friendUIN uint32 = 1000002
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	profile.GameInfo.ExtPoint = game.MaxAdventureExperience
	if err := store.Save(t.Context(), friendUIN, profile); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	requester := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	requester.adventureStateReady.Store(true)
	payload := binary.BigEndian.AppendUint32(nil, requester.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 123)
	payload = binary.BigEndian.AppendUint32(payload, friendUIN)
	packet := testLocalRoutedPacketWithPayload(t, game.FindFriendCommand, 2, 0xffff, 1, requester.UIN, payload)
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTPlayerList: true}}, requester, "progress-test", packet)
	if !result.handled || len(result.response) == 0 || len(result.followUp) == 0 {
		t.Fatalf("profile response/follow-up = %+v", result)
	}
	notice, err := game.InspectLocalPacket(result.followUp)
	if err != nil || notice.Command != game.SectionChatNotifyCommand || binary.BigEndian.Uint32(notice.Payload[len(notice.Payload)-24:]) != 0 ||
		!bytes.Contains(notice.Payload, []byte("QQT_ADVENTURE_PROGRESS|1000002|10000000000000|1428326799|40|47195712785|10000000000000")) {
		t.Fatalf("profile query did not return target's exact courage from server source: %+v / %v", notice, err)
	}
	loaded, err := store.Load(t.Context(), friendUIN)
	if err != nil || loaded.GameInfo.ExtPoint != game.MaxAdventureExperience {
		t.Fatal("profile query persisted wire projection")
	}
}

func TestCourageAboveOldCapKeepsExactRecordAndStore(t *testing.T) {
	// 47195712785 is now only the level-40 threshold, not the lifetime cap.
	// Values on both sides must reach the client exactly and must never be
	// replaced by the DWORD projection in the stored profile.
	for _, points := range []int64{47_195_712_784, 47_195_712_785, 5_000_000_000_000, game.MaxAdventureExperience} {
		store := openStaffMuteStore(t)
		const friendUIN uint32 = 1000002
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = 2
		profile.GameInfo.ExtPoint = points
		if err := store.Save(t.Context(), friendUIN, profile); err != nil {
			t.Fatal(err)
		}
		server := &Server{playerStore: store, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
		requester := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
		requester.adventureStateReady.Store(true)
		payload := binary.BigEndian.AppendUint32(nil, requester.UIN)
		payload = binary.BigEndian.AppendUint32(payload, 123)
		payload = binary.BigEndian.AppendUint32(payload, friendUIN)
		packet := testLocalRoutedPacketWithPayload(t, game.FindFriendCommand, 2, 0xffff, 1, requester.UIN, payload)
		result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTPlayerList: true}}, requester, "progress-cap-test", packet)
		if !result.handled || len(result.followUp) == 0 {
			t.Fatalf("profile response for %d = %+v", points, result)
		}
		notice, err := game.InspectLocalPacket(result.followUp)
		want := fmt.Sprintf("QQT_ADVENTURE_PROGRESS|1000002|%d|%d|", points, game.AdventureClientPoints(points))
		if err != nil || !bytes.Contains(notice.Payload, []byte(want)) {
			t.Fatalf("profile query did not return exact %d: %+v / %v", points, notice, err)
		}
		loaded, err := store.Load(t.Context(), friendUIN)
		if err != nil || loaded.GameInfo.ExtPoint != points {
			t.Fatalf("profile query stored the projection for %d: %+v / %v", points, loaded.GameInfo, err)
		}
	}
}

func TestAdventurePartyKeepsFullCourageUntilGameBeginProjection(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	values := []int64{game.MaxAdventureExperience, game.AdventureRanks()[35].MinPoints, 5_200_000}
	var owner *connectionSession
	for index, points := range values {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(index + 1)
		profile.GameInfo.ExtPoint = points
		session := &connectionSession{UIN: uint32(1000001 + index), Profile: profile, CurrentGameID: 7}
		connection, other := net.Pipe()
		t.Cleanup(func() { connection.Close(); other.Close() })
		session.setUIN(session.UIN)
		if owner == nil {
			owner = session
			if err := server.createSessionRoom(owner, 1, 2); err != nil {
				t.Fatal(err)
			}
		} else {
			session.RoomID = owner.RoomID
			if _, err := server.worldState().AttachMember(owner.RoomID, roomstate.Member{PlayerID: profile.PlayerID, RoleID: 9, TeamID: 2}); err != nil {
				t.Fatal(err)
			}
		}
		session.setRoomID(owner.RoomID)
		server.liveSessions[connection] = session
	}
	participants, err := server.localAdventureParticipants(owner)
	if err != nil || len(participants) != 3 {
		t.Fatalf("party = %+v / %v", participants, err)
	}
	for _, participant := range participants {
		if participant.ExtPoint != values[participant.PlayerID-1] {
			t.Fatal("courage projected or truncated before gameplay serialization")
		}
	}
	data, err := server.newAdventureGameData(owner, 7, mapdata.AdventureMap{ID: 1602}, owner.Profile.PlayerID, participants)
	if err != nil || len(data.Players) != 3 {
		t.Fatalf("game begin = %+v / %v", data, err)
	}
	for _, player := range data.Players {
		if player.ExtPoint != game.AdventureClientPoints(values[player.PlayerID-1]) {
			t.Fatal("party member does not receive the shared 40-level projection")
		}
	}
	// The old competitive transport uses this field for competitive points.
	// Its encoder must not treat that unrelated balance as adventure courage.
	competitive := game.PlayerGameInfo{PlayerID: 1, RoleID: 9, TeamID: 1, ExtPoint: game.MaxPlayerExperience}
	wire, err := competitive.AppendNetworkBinary(nil)
	if err != nil || binary.BigEndian.Uint32(wire[8:12]) != game.MaxPlayerExperience {
		t.Fatal("competitive balance changed")
	}
}
