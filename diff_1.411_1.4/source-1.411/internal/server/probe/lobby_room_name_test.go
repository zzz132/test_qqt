package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	lobbystate "qqtang/internal/game/lobby"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestLobbyRoomNameGBKProjection(t *testing.T) {
	for _, test := range []struct{ label, name, want string }{
		{"empty", "", "欢乐QQ堂"},
		{"short_chinese", "正常房间", "正常房间"},
		{"spaces_preserved", " A 房 ", " A 房 "},
		{"replacement_character", "普通房间\uFFFD", "普通房间?"},
		{"emoji", "来玩😀吧", "来玩?吧"},
		{"invalid_utf8", string([]byte{'a', 0x81, 0xff, 'b'}), "a??b"},
		{"controls", "a\x00\t\n\r\x1f\x7f\u0085b", "a???????b"},
		{"gbk_euro", "欧元€", "欧元€"},
		{"nineteen_ascii", strings.Repeat("a", 19), strings.Repeat("a", 19)},
		{"twenty_ascii", strings.Repeat("a", 20), strings.Repeat("a", 19)},
		{"nine_chinese_one_ascii", strings.Repeat("糖", 9) + "a", strings.Repeat("糖", 9) + "a"},
		{"ten_chinese", strings.Repeat("糖", 10), strings.Repeat("糖", 9)},
		{"do_not_split_or_skip_character", strings.Repeat("a", 18) + "糖z", strings.Repeat("a", 18)},
		{"replacement_fills_last_byte", strings.Repeat("糖", 9) + "😀z", strings.Repeat("糖", 9) + "?"},
		{"bounded_long_input", strings.Repeat("😀", 4096), strings.Repeat("?", 19)},
	} {
		t.Run(test.label, func(t *testing.T) {
			room := lobbystate.RoomSummary{Name: test.name, RoomID: 317, MapID: 1612, Players: 2, MaxPlayers: 8,
				Phase: lobbystate.RoomPhasePreparing, HasPassword: true, UsesFreeRule: true, IsVIP: true,
				GameType: byte(roomstate.GameTypeAdventure), ContinueID: 0x12345678}
			before := room
			entry, err := roomListEntry(room)
			if err != nil {
				t.Fatal(err)
			}
			want := game.RoomListEntry{Name: test.want, RoomID: 317, MapID: 1612, NumOfPlayer: 0x28,
				RoomFlag: game.RoomListFlagPreparing | game.RoomListFlagPassword | game.RoomListFlagFreeRule | game.RoomListFlagVIP,
				GameType: byte(roomstate.GameTypeAdventure), ContinueID: 0x12345678}
			if entry != want || room != before {
				t.Fatalf("display projection=%+v, want %+v; authoritative summary changed=%v", entry, want, room != before)
			}
			encoded, err := entry.MarshalNetworkBinary()
			if err != nil || len(encoded) == 0 {
				t.Fatalf("strict ROOM_INFO encoding: %x / %v", encoded, err)
			}
		})
	}
}

func TestLobbyRoomNameGBKPreservesStrictValidation(t *testing.T) {
	valid := lobbystate.RoomSummary{Name: "坏😀", RoomID: 1, Phase: lobbystate.RoomPhasePreparing, MaxPlayers: 4}
	for label, mutate := range map[string]func(*lobbystate.RoomSummary){
		"map_overflow":       func(r *lobbystate.RoomSummary) { r.MapID = math.MaxUint16 + 1 },
		"unknown_phase":      func(r *lobbystate.RoomSummary) { r.Phase = 99 },
		"invalid_population": func(r *lobbystate.RoomSummary) { r.Players = 5 },
	} {
		t.Run(label, func(t *testing.T) {
			bad := valid
			mutate(&bad)
			if _, err := roomListEntry(bad); err == nil {
				t.Fatal("display repair bypassed an unrelated room invariant")
			}
		})
	}
	// The wire encoders must keep rejecting unprojected, invalid input. Only
	// the selected display projection may repair a name.
	for label, build := range map[string]func([]game.RoomListEntry) ([]byte, error){"list": game.BuildRoomListPayload, "push": game.BuildRoomPushPayload} {
		t.Run(label, func(t *testing.T) {
			for _, name := range []string{"坏\uFFFD", "😀", strings.Repeat("a", 20), strings.Repeat("糖", 10)} {
				if _, err := build([]game.RoomListEntry{{Name: name, RoomID: 1}}); err == nil {
					t.Fatalf("strict encoder accepted unprojected name %q", name)
				}
			}
			if _, err := build([]game.RoomListEntry{{Name: "正常", RoomID: 0}}); err == nil {
				t.Fatal("strict encoder accepted zero room identity")
			}
		})
	}
}

// Decode the existing ROOM_INFO wire contract independently of the display
// helper, including one terminating NUL and every field following NameLen.
func lobbyRoomNameWireEntries(t *testing.T, packet []byte, command uint16) []game.RoomListEntry {
	t.Helper()
	parsed, err := game.InspectLocalPacket(packet)
	if err != nil || parsed.Command != command {
		t.Fatalf("lobby response command=%04x: %v", parsed.Command, err)
	}
	payload := parsed.Payload
	offset, trailer := 2, 0
	if command == game.RoomListCommand {
		offset, trailer = 5, 3
	}
	if len(payload) < offset {
		t.Fatalf("short lobby payload: %x", payload)
	}
	countAt := offset - 2
	count := int(binary.BigEndian.Uint16(payload[countAt:offset]))
	entries := make([]game.RoomListEntry, 0, count)
	for range count {
		if offset >= len(payload) {
			t.Fatal("missing counted room entry")
		}
		n := int(payload[offset])
		if n < 1 || n > game.RoomNameMaximumBytes || offset+1+n+11 > len(payload) {
			t.Fatalf("invalid ROOM_INFO name length %d", n)
		}
		slot := payload[offset+1 : offset+1+n]
		if slot[n-1] != 0 || bytes.Count(slot, []byte{0}) != 1 {
			t.Fatalf("room name is not one terminated C string: %x", slot)
		}
		name, err := simplifiedchinese.GBK.NewDecoder().Bytes(slot[:n-1])
		if err != nil || !utf8.Valid(name) || strings.ContainsRune(string(name), utf8.RuneError) || strings.IndexFunc(string(name), unicode.IsControl) >= 0 {
			t.Fatalf("unsafe display name %q: %v", name, err)
		}
		fields := payload[offset+1+n:]
		entries = append(entries, game.RoomListEntry{Name: string(name), RoomID: binary.BigEndian.Uint16(fields[:2]),
			RoomFlag: game.RoomListFlag(fields[2]), MapID: binary.BigEndian.Uint16(fields[3:5]),
			NumOfPlayer: fields[5], GameType: fields[6], ContinueID: binary.BigEndian.Uint32(fields[7:11])})
		offset += 1 + n + 11
	}
	if offset+trailer != len(payload) {
		t.Fatalf("room entries lost their packet boundary: consumed=%d trailer=%d bytes=%d", offset, trailer, len(payload))
	}
	return entries
}

func TestLobbyRoomNameGBKListAndHello(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	const badName = "坏\uFFFD😀房"
	createRoomLobbyFixture(t, server, 1001, 1, 1, "正常房", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 1002, 1, 2, badName, roomstate.GameTypeAdventure)
	session, _ := roomLobbyRecipient(t, server, 10, 1, true)
	config := ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}
	payload := make([]byte, 15)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint16(payload[9:11], 1)
	binary.BigEndian.PutUint16(payload[11:13], game.RoomListMaximumCount)
	payload[13], payload[14] = byte(game.RoomListFilterAllRooms), byte(roomstate.GameTypeAdventure)
	request := testLocalRoutedPacketWithPayload(t, game.RoomListCommand, 2, 0xffff, 1, session.UIN, payload)
	list := server.handleLobbyMessage(config, session, "gbk-list", request)
	want := []game.RoomListEntry{
		{Name: "正常房", RoomID: 1, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
		{Name: "坏??房", RoomID: 2, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
	}
	if got := lobbyRoomNameWireEntries(t, list.response, game.RoomListCommand); !reflect.DeepEqual(got, want) {
		t.Fatalf("ROOM_LIST lost/changed a room: %+v, want %+v", got, want)
	}
	hello := make([]byte, 10)
	binary.BigEndian.PutUint32(hello, session.UIN)
	request = testLocalRoutedPacketWithPayload(t, game.HelloCommand, 2, 0xffff, 1, session.UIN, hello)
	full := server.handleRoomMessage(config, session, "gbk-full-refresh", request)
	if got := lobbyRoomNameWireEntries(t, full.followUp, game.RoomPushCommand); !reflect.DeepEqual(got, want) {
		t.Fatalf("HELLO full push lost/changed a room: %+v", got)
	}
	state, _ := server.worldState().Room(2)
	if state.Snapshot().Properties.Name != badName {
		t.Fatal("display repair mutated the authoritative name")
	}
}

func TestLobbyRoomNameGBKCoalescedAndReusedDeferredRoom(t *testing.T) {
	for _, deferred := range []bool{false, true} {
		t.Run(map[bool]string{false: "coalesced", true: "deferred_reused_id"}[deferred], func(t *testing.T) {
			server := newRoomLobbyCoalescerServer(t)
			createRoomLobbyFixture(t, server, 1001, 1, 1, "正常房", roomstate.GameTypeAdventure)
			createRoomLobbyFixture(t, server, 1002, 1, 2, "旧\uFFFD", roomstate.GameTypeAdventure)
			session, client := roomLobbyRecipient(t, server, 10, 1, true)
			if deferred {
				session.setRoomID(9)
			}
			server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0), lobbyMutationForTest(1, 2, 0), lobbyMutationForTest(1, 3, 0)})
			badName, displayed := "旧\uFFFD", "旧?"
			if deferred {
				if _, err := server.worldState().LeaveRoom(1002, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				badName, displayed = "新😀房", "新?房"
				createRoomLobbyFixture(t, server, 1003, 1, 2, badName, roomstate.GameTypeAdventure)
				session.setRoomID(0)
				server.flushDeferredRoomLobbyUpdates()
			}
			read := <-readChatPackets(client, 1)
			if read.err != nil {
				t.Fatal(read.err)
			}
			got := lobbyRoomNameWireEntries(t, read.packet, game.RoomPushCommand)
			want := []game.RoomListEntry{
				{Name: "正常房", RoomID: 1, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
				{Name: displayed, RoomID: 2, RoomFlag: game.RoomListFlagPreparing, MapID: uint16(roomstate.DefaultAdventureMapID), NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)},
				{RoomID: 3, RoomFlag: game.RoomListFlagPreparing},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("push lost current/tombstone identities: %+v, want %+v", got, want)
			}
			state, _ := server.worldState().Room(2)
			if state.Snapshot().Properties.Name != badName {
				t.Fatal("push repair wrote back the name")
			}
		})
	}
}

func TestLobbyRoomNameGBKDeferredSplitPreservesEveryID(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "正常房", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 1002, 1, game.RoomListMaximumCount, "坏😀", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, true)
	session.setRoomID(9)
	batch := make([]roomLobbyMutation, game.RoomListMaximumCount)
	for index := range batch {
		batch[index] = lobbyMutationForTest(1, uint16(index+1), 0)
	}
	server.sendRoomLobbySectionMutations(batch)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, game.RoomListMaximumCount+1, 0)})
	var all []game.RoomListEntry
	for _, count := range []int{game.RoomListMaximumCount, 1} {
		read := <-readChatPackets(client, 1)
		if read.err != nil {
			t.Fatal(read.err)
		}
		entries := lobbyRoomNameWireEntries(t, read.packet, game.RoomPushCommand)
		if len(entries) != count {
			t.Fatalf("split=%d, want %d", len(entries), count)
		}
		all = append(all, entries...)
	}
	for index, entry := range all {
		if entry.RoomID != uint16(index+1) {
			t.Fatalf("room identity lost/duplicated across split: index=%d entry=%+v", index, entry)
		}
	}
	if all[0].Name != "正常房" || all[game.RoomListMaximumCount-1].Name != "坏?" || all[game.RoomListMaximumCount].Name != "" {
		t.Fatalf("split display projection: first=%+v boundary=%+v last=%+v", all[0], all[game.RoomListMaximumCount-1], all[game.RoomListMaximumCount])
	}
	if accounts, _ := lobbyCacheCount(server, session.UIN); accounts != 0 {
		t.Fatal("successful split left deferred IDs stuck")
	}
}

func TestLobbyRoomNameGBKFindFriendAndQuickJoin(t *testing.T) {
	for _, test := range []struct{ label, name, want string }{
		{"empty", "", "欢乐QQ堂"},
		{"ascii_whitespace", " \t ", "欢乐QQ堂"},
		{"full_width_space", "\u3000\u3000", "欢乐QQ堂"},
		{"legal", "正常房", "正常房"},
		{"nineteen_bytes", strings.Repeat("糖", 9) + "a", strings.Repeat("糖", 9) + "a"},
		{"twenty_bytes_gets_terminator", strings.Repeat("糖", 10), strings.Repeat("糖", 9)},
		{"unsupported", "坏\uFFFD😀", "坏??"},
	} {
		t.Run(test.label, func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			t.Cleanup(server.roomActors.close)
			createRoomLobbyFixture(t, server, 1001, 1, 9, test.name, roomstate.GameTypeAdventure)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID, profile.SectionID = 2, 1
			profile.Nickname = "糖友"
			session := &connectionSession{UIN: 1002, Profile: profile}
			if err := server.worldState().EnterLobby(session.UIN, profile); err != nil {
				t.Fatal(err)
			}
			roomID, joined, err := server.quickJoinSessionRoom(session, game.JoinRoomRequest{UIN: session.UIN, GameType: byte(roomstate.GameTypeAdventure)})
			if err != nil || roomID != 9 || joined.RoomName != test.want || joined.RoomID != 9 {
				t.Fatalf("quick join projection room=%d/%+v: %v", roomID, joined, err)
			}
			packet, err := joined.MarshalNetworkBinary()
			if err != nil || len(packet) == 0 {
				t.Fatalf("strict quick-join packet failed: %v", err)
			}
			nameBytes, err := simplifiedchinese.GBK.NewEncoder().String(test.want)
			if err != nil {
				t.Fatal(err)
			}
			wantSlot := make([]byte, game.RoomNameMaximumBytes)
			copy(wantSlot, nameBytes)
			if len(packet) < 24 || !bytes.Equal(packet[4:24], wantSlot) {
				t.Fatal("quick-join changed the expected GBK name bytes or lost NUL padding")
			}
			friend := findFriendResponseProjection(session.UIN, profile, game.FindFriendStatusInRoom, roomID, test.name)
			if friend.RoomName != test.want || friend.RoomID != roomID || friend.FriendUIN != session.UIN || friend.PlayerName != profile.Nickname || friend.PlayerID != profile.PlayerID {
				t.Fatalf("find-friend projection changed identity/display: %+v", friend)
			}
			if packet, err = friend.MarshalNetworkBinary(); err != nil || len(packet) == 0 {
				t.Fatalf("strict find-friend packet failed: %v", err)
			}
			if len(packet) < 64 || !bytes.Equal(packet[44:64], wantSlot) {
				t.Fatal("find-friend changed the expected GBK name bytes or lost NUL padding")
			}
			state, _ := server.worldState().Room(roomID)
			if state.Snapshot().Properties.Name != test.name {
				t.Fatal("join/friend repair mutated authoritative name")
			}
		})
	}
}
