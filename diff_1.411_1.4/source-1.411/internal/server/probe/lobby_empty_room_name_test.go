package probe

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	lobbystate "qqtang/internal/game/lobby"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func emptyRoomNameListEntry(t *testing.T, roomID uint16, name, want string) {
	t.Helper()
	room := lobbystate.RoomSummary{
		Name: name, RoomID: roomID, MapID: 1612, Players: 2, MaxPlayers: 8,
		Phase: lobbystate.RoomPhasePreparing, HasPassword: true, UsesFreeRule: true, IsVIP: true,
		GameType: byte(roomstate.GameTypeAdventure), ContinueID: 0x12345678,
	}
	before := room
	entry, err := roomListEntry(room)
	if err != nil {
		t.Fatal(err)
	}
	wantEntry := game.RoomListEntry{
		Name: want, RoomID: roomID, MapID: 1612, NumOfPlayer: 0x28,
		RoomFlag: game.RoomListFlagPreparing | game.RoomListFlagPassword | game.RoomListFlagFreeRule | game.RoomListFlagVIP,
		GameType: byte(roomstate.GameTypeAdventure), ContinueID: 0x12345678,
	}
	if entry != wantEntry {
		t.Fatalf("display projection = %+v, want %+v", entry, wantEntry)
	}
	if room != before {
		t.Fatal("display projection mutated the authoritative room summary")
	}
	encoded, err := entry.MarshalNetworkBinary()
	if err != nil {
		t.Fatalf("strict ROOM_INFO encoding: %v", err)
	}
	nameLength := int(encoded[0])
	if nameLength < 1 || nameLength > game.RoomNameMaximumBytes {
		t.Fatalf("wire name length %d outside 1..%d", nameLength, game.RoomNameMaximumBytes)
	}
	slot := encoded[1 : 1+nameLength]
	if slot[nameLength-1] != 0 || bytes.Count(slot, []byte{0}) != 1 {
		t.Fatalf("room name is not one terminated C string: %x", slot)
	}
	decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(slot[:nameLength-1])
	if err != nil || string(decoded) != want {
		t.Fatalf("wire room name = %q / %v, want %q", decoded, err, want)
	}
}

func TestEmptyLobbyRoomNameProjectionBoundaries(t *testing.T) {
	for _, test := range []struct {
		label  string
		roomID uint16
		name   string
		want   string
	}{
		{"empty", 317, "", "欢乐QQ堂"},
		{"ascii_spaces", 317, "   ", "欢乐QQ堂"},
		{"tabs_and_newlines", 317, "\t\r\n", "欢乐QQ堂"},
		{"full_width_spaces", 317, "\u3000 \u3000", "欢乐QQ堂"},
		{"normal_chinese", 317, "正常房间", "正常房间"},
		{"padded_name", 317, " A 房 ", " A 房 "},
		{"nineteen_bytes", 317, strings.Repeat("糖", 9) + "a", strings.Repeat("糖", 9) + "a"},
		{"twenty_chinese_bytes_truncated", 317, strings.Repeat("糖", 10), strings.Repeat("糖", 9)},
		{"twenty_ascii_bytes_truncated", 317, strings.Repeat("a", 20), strings.Repeat("a", 19)},
		{"truncated_ascii_display_is_blank", 317, strings.Repeat(" ", 19) + "a", "欢乐QQ堂"},
		{"truncated_full_width_display_is_blank", 317, strings.Repeat("\u3000", 9) + " a", "欢乐QQ堂"},
		{"blank_maximum_room_id", 65535, " ", "欢乐QQ堂"},
	} {
		t.Run(test.label, func(t *testing.T) {
			emptyRoomNameListEntry(t, test.roomID, test.name, test.want)
		})
	}
}

func emptyRoomNameLobbyEntries() []game.RoomListEntry {
	return []game.RoomListEntry{
		{Name: "欢乐QQ堂", RoomID: 1, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
		{Name: "欢乐QQ堂", RoomID: 2, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
		{Name: "正常房", RoomID: 3, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
	}
}

func TestEmptyLobbyRoomNameListHelloAndIncrementalPush(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 1002, 1, 2, " \u3000\t", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 1003, 1, 3, "正常房", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, true)
	config := ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}
	want := emptyRoomNameLobbyEntries()

	payload := make([]byte, 15)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint16(payload[9:11], 1)
	binary.BigEndian.PutUint16(payload[11:13], game.RoomListMaximumCount)
	payload[13], payload[14] = byte(game.RoomListFilterAllRooms), byte(roomstate.GameTypeAdventure)
	request := testLocalRoutedPacketWithPayload(t, game.RoomListCommand, 2, 0xffff, 1, session.UIN, payload)
	list := server.handleLobbyMessage(config, session, "empty-name-list", request)
	if got := lobbyRoomNameWireEntries(t, list.response, game.RoomListCommand); !reflect.DeepEqual(got, want) {
		t.Fatalf("ROOM_LIST lost or renamed rooms: %+v, want %+v", got, want)
	}

	hello := make([]byte, 10)
	binary.BigEndian.PutUint32(hello, session.UIN)
	request = testLocalRoutedPacketWithPayload(t, game.HelloCommand, 2, 0xffff, 1, session.UIN, hello)
	full := server.handleRoomMessage(config, session, "empty-name-hello", request)
	if got := lobbyRoomNameWireEntries(t, full.followUp, game.RoomPushCommand); !reflect.DeepEqual(got, want) {
		t.Fatalf("HELLO push lost or renamed rooms: %+v, want %+v", got, want)
	}

	// The absent room 4 must remain an unnamed tombstone even though rooms 1
	// and 2 receive generated display names in the same batch.
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{
		lobbyMutationForTest(1, 1, 0), lobbyMutationForTest(1, 2, 0),
		lobbyMutationForTest(1, 3, 0), lobbyMutationForTest(1, 4, 0),
	})
	read := <-readChatPackets(client, 1)
	if read.err != nil {
		t.Fatal(read.err)
	}
	wantPush := append(append([]game.RoomListEntry(nil), want...), game.RoomListEntry{RoomID: 4, RoomFlag: game.RoomListFlagPreparing})
	if got := lobbyRoomNameWireEntries(t, read.packet, game.RoomPushCommand); !reflect.DeepEqual(got, wantPush) {
		t.Fatalf("incremental push lost or renamed rooms: %+v, want %+v", got, wantPush)
	}
	for roomID, name := range map[uint16]string{1: "", 2: " \u3000\t", 3: "正常房"} {
		state, ok := server.worldState().Room(roomID)
		if !ok {
			t.Fatalf("authoritative room %d disappeared", roomID)
		}
		if state.Snapshot().Properties.Name != name {
			t.Fatalf("authoritative room %d name = %q, want %q", roomID, state.Snapshot().Properties.Name, name)
		}
	}
}

// TestEmptyLobbyRoomNameDeferredReuseKeepsReplacement ensures a deferred
// empty-name card is re-projected from current state (removal or ID reuse)
// rather than replaying a cached display name.
func TestEmptyLobbyRoomNameDeferredReuseKeepsReplacement(t *testing.T) {
	for _, test := range []struct {
		label    string
		recreate bool
	}{
		{"removed_stays_tombstone", false},
		{"reused_id_keeps_replacement", true},
	} {
		t.Run(test.label, func(t *testing.T) {
			server := newRoomLobbyCoalescerServer(t)
			createRoomLobbyFixture(t, server, 1001, 1, 1, "", roomstate.GameTypeAdventure)
			session, client := roomLobbyRecipient(t, server, 10, 1, true)
			session.setRoomID(9)
			server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
			if _, err := server.worldState().LeaveRoom(1001, roomstate.LeaveVoluntary); err != nil {
				t.Fatal(err)
			}
			want := game.RoomListEntry{RoomID: 1, RoomFlag: game.RoomListFlagPreparing}
			if test.recreate {
				createRoomLobbyFixture(t, server, 1002, 1, 1, "复用房", roomstate.GameTypeAdventure)
				want = game.RoomListEntry{Name: "复用房", RoomID: 1, RoomFlag: game.RoomListFlagPreparing,
					MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)}
			}
			session.setRoomID(0)
			server.flushDeferredRoomLobbyUpdates()
			read := <-readChatPackets(client, 1)
			if read.err != nil {
				t.Fatal(read.err)
			}
			got := lobbyRoomNameWireEntries(t, read.packet, game.RoomPushCommand)
			if !reflect.DeepEqual(got, []game.RoomListEntry{want}) {
				t.Fatalf("deferred push = %+v, want %+v", got, want)
			}
			if !test.recreate && got[0].Name != "" {
				t.Fatalf("deletion tombstone gained a display name: %+v", got[0])
			}
		})
	}
}

func TestEmptyLobbyRoomNameQuickJoinAndFriendLocation(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "empty-room-name.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	server := &Server{playerStore: store, liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	t.Cleanup(server.roomActors.close)

	const ownerUIN uint32 = 1_000_001
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.PlayerID, ownerProfile.SectionID = 1, 2
	ownerProfile.Nickname = "空名房主"
	if err := store.Save(context.Background(), ownerUIN, ownerProfile); err != nil {
		t.Fatal(err)
	}
	owner := &connectionSession{UIN: ownerUIN, Profile: ownerProfile}
	owner.setUIN(ownerUIN)
	server.liveSessions[&net.TCPConn{}] = owner
	if err := server.createSessionRoom(owner, 17, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	state, ok := server.worldState().Room(17)
	if !ok || state.Snapshot().Properties.Name != "" {
		t.Fatal("fixture room must start without an authoritative name")
	}

	requester := &connectionSession{UIN: 1_000_004, Profile: game.PlayerProfile{PlayerID: 4, SectionID: 1, Nickname: "查询者"}}
	const wantName = "欢乐QQ堂"
	friend, err := server.findFriendResponse(requester, ownerUIN)
	if err != nil {
		t.Fatal(err)
	}
	if friend.Status != game.FindFriendStatusInRoom || friend.RoomID != 17 || friend.RoomName != wantName ||
		friend.PlayerID != ownerProfile.PlayerID || friend.SectionID != ownerProfile.SectionID || friend.PlayerName != ownerProfile.Nickname {
		t.Fatalf("find-friend location = %+v, want room 17/%q", friend, wantName)
	}
	nameBytes, err := simplifiedchinese.GBK.NewEncoder().String(wantName)
	if err != nil {
		t.Fatal(err)
	}
	wantSlot := make([]byte, game.RoomNameMaximumBytes)
	copy(wantSlot, nameBytes)
	packet, err := friend.MarshalNetworkBinary()
	if err != nil || len(packet) < 64 || !bytes.Equal(packet[44:64], wantSlot) {
		t.Fatalf("find-friend name slot does not match %q: %x / %v", wantName, packet, err)
	}

	peerProfile := game.DefaultPlayerProfile()
	peerProfile.PlayerID, peerProfile.SectionID = 2, 2
	peerProfile.Nickname = "路人"
	peer := &connectionSession{UIN: 1_000_002, Profile: peerProfile}
	peer.setUIN(peer.UIN)
	if err := store.Save(context.Background(), peer.UIN, peerProfile); err != nil {
		t.Fatal(err)
	}
	roomID, joined, err := server.quickJoinSessionRoom(peer, game.JoinRoomRequest{UIN: peer.UIN, GameType: byte(roomstate.GameTypeAdventure)})
	if err != nil || roomID != 17 || joined.RoomID != 17 || joined.RoomName != wantName || joined.RoomName != friend.RoomName {
		t.Fatalf("quick join = %d/%+v, friend = %+v / %v", roomID, joined, friend, err)
	}
	packet, err = joined.MarshalNetworkBinary()
	if err != nil || len(packet) < 24 || !bytes.Equal(packet[4:24], wantSlot) {
		t.Fatalf("quick-join name slot does not match %q: %x / %v", wantName, packet, err)
	}

	const offlineUIN uint32 = 1_000_005
	offlineProfile := game.DefaultPlayerProfile()
	offlineProfile.PlayerID, offlineProfile.SectionID = 5, 2
	offlineProfile.Nickname = "离线好友"
	if err := store.Save(context.Background(), offlineUIN, offlineProfile); err != nil {
		t.Fatal(err)
	}
	offline, err := server.findFriendResponse(requester, offlineUIN)
	if err != nil || offline.Status != game.FindFriendStatusOffline || offline.RoomID != 0 || offline.RoomName != "" {
		t.Fatalf("offline friend gained a room: %+v / %v", offline, err)
	}
	packet, err = offline.MarshalNetworkBinary()
	if err != nil || len(packet) < 64 || !bytes.Equal(packet[44:64], make([]byte, game.RoomNameMaximumBytes)) {
		t.Fatalf("offline friend name slot is not empty: %x / %v", packet, err)
	}

	const lobbyUIN uint32 = 1_000_003
	lobbyProfile := game.DefaultPlayerProfile()
	lobbyProfile.PlayerID, lobbyProfile.SectionID = 3, 2
	lobbyProfile.Nickname = "大厅好友"
	if err := store.Save(context.Background(), lobbyUIN, lobbyProfile); err != nil {
		t.Fatal(err)
	}
	lobby := &connectionSession{UIN: lobbyUIN, Profile: lobbyProfile}
	lobby.setUIN(lobbyUIN)
	server.liveSessions[&net.TCPConn{}] = lobby
	lobbyFriend, err := server.findFriendResponse(requester, lobbyUIN)
	if err != nil || lobbyFriend.Status != game.FindFriendStatusOnline || lobbyFriend.RoomID != 0 || lobbyFriend.RoomName != "" {
		t.Fatalf("lobby friend gained a room: %+v / %v", lobbyFriend, err)
	}
	packet, err = lobbyFriend.MarshalNetworkBinary()
	if err != nil || len(packet) < 64 || !bytes.Equal(packet[44:64], make([]byte, game.RoomNameMaximumBytes)) {
		t.Fatalf("lobby friend name slot is not empty: %x / %v", packet, err)
	}
}

func TestEmptyModifyRoomNameDoesNotEraseAuthoritativeName(t *testing.T) {
	server := &Server{logWriter: io.Discard}
	session := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
	if err := server.createSessionRoom(session, 1, byte(roomstate.GameTypeAdventure)); err != nil {
		t.Fatal(err)
	}
	state, ok := server.worldState().Room(1)
	if !ok {
		t.Fatal("room 1 is missing")
	}
	properties := state.Snapshot().Properties
	properties.Name = "旧房名"
	if _, err := state.UpdateProperties(session.Profile.PlayerID, properties); err != nil {
		t.Fatal(err)
	}
	// The native client's initialization capture carries ApplyName with an
	// empty slot. It must remain a name no-op rather than erasing the room card.
	updated, err := server.updateSessionRoomProperties(session, game.ModifyRoomRequest{
		UIN: session.UIN, Flags: game.ModifyRoomNameChanged,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Properties.Name != "旧房名" {
		t.Fatalf("empty ApplyName erased authoritative name: %q", updated.Properties.Name)
	}
	entries, err := server.roomListEntries(session)
	if err != nil || len(entries) != 1 || entries[0].Name != "旧房名" {
		t.Fatalf("room list after empty ApplyName = %+v / %v", entries, err)
	}
}
