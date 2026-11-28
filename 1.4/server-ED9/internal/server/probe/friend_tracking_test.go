package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestFriendTrackingRequiresDirectedFriendAndCurrentPresence(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "friends.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	requester := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	friend := &connectionSession{UIN: 1000002, Profile: game.DefaultPlayerProfile()}
	friend.Profile.PlayerID = 2
	friend.Profile.SectionID = 2
	friend.setUIN(1000002)
	for _, session := range []*connectionSession{requester, friend} {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: map[net.Conn]*connectionSession{nil: friend}}
	query := func() string {
		return server.executeFriendTrackCommand(requester, []string{"friend-track", "7", "1000002"})
	}
	if got := query(); got != "QQT_FRIEND_TRACK|7|1000002|not_friend|0|0|0|0" {
		t.Fatal(got)
	}
	// B adding A must not authorize A to track B.
	add := func(owner, target uint32) {
		t.Helper()
		if _, err := store.RequestFriend(t.Context(), owner, target, "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AnswerFriendRequest(t.Context(), target, owner, true); err != nil {
			t.Fatal(err)
		}
	}
	add(friend.UIN, requester.UIN)
	if !strings.Contains(query(), "|not_friend|") {
		t.Fatal("reverse friendship authorized tracking")
	}
	add(requester.UIN, friend.UIN)
	if got := query(); got != "QQT_FRIEND_TRACK|7|1000002|ok|2|0|1|0" {
		t.Fatal(got)
	}
	if err := server.createSessionRoom(friend, 17, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	room, _ := server.worldState().Room(17)
	properties := room.Snapshot().Properties
	properties.HasPassword = true
	properties.Flag |= roomstate.PropertyFlagPassword
	copy(properties.Password[:], "secret")
	if _, err := room.UpdateProperties(friend.Profile.PlayerID, properties); err != nil {
		t.Fatal(err)
	}
	if got := query(); got != "QQT_FRIEND_TRACK|7|1000002|ok|2|17|2|1" {
		t.Fatal(got)
	}
	if _, err := room.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	if got := query(); got != "QQT_FRIEND_TRACK|7|1000002|ok|2|17|3|1" {
		t.Fatal(got)
	}
	requester.CurrentGameID = 9
	if !strings.Contains(query(), "|in_game|") {
		t.Fatal("in-game requester allowed")
	}
	requester.CurrentGameID = 0
	friend.setUIN(0)
	if !strings.Contains(query(), "|offline|") {
		t.Fatal("stale room counted as online")
	}
	friend.setUIN(1000002)
	if err := store.RemoveFriend(t.Context(), requester.UIN, friend.UIN); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query(), "|not_friend|") {
		t.Fatal("deleted friendship still authorized")
	}
}

func TestFriendTrackingRejectsMalformedRequests(t *testing.T) {
	server := &Server{}
	for _, args := range [][]string{
		{"friend-track"}, {"friend-track", "-1", "2"},
		{"friend-track", "4294967296", "2"}, {"friend-track", "1", "0"},
		{"friend-track", "1", "1"}, {"friend-track", "1", "2", "extra"},
	} {
		if got := server.executeFriendTrackCommand(&connectionSession{UIN: 1}, args); !strings.Contains(got, "|invalid|") {
			t.Fatalf("%v: %s", args, got)
		}
	}
	if got := server.executeFriendTrackCommand(nil, []string{"friend-track", "1", "2"}); !strings.Contains(got, "|invalid|") {
		t.Fatal(got)
	}
	for _, text := range []string{"hello /qqt friend-track 1 2", "/qqt friend-tracking 1 2", "/qqt petcodex"} {
		if isFriendTrackCommand(text) {
			t.Fatal("unrelated command exempted:", text)
		}
	}
}

func TestFriendTrackingReplyIsPrivateAndOnlyTrackingBypassesMute(t *testing.T) {
	for _, inRoom := range []bool{false, true} {
		t.Run(fmt.Sprintf("room=%t", inRoom), func(t *testing.T) {
			packet := func(content string) []byte {
				command, header := uint16(game.SectionChatCommand), game.SectionChatHeaderSize
				if inRoom {
					command, header = game.RoomChatCommand, game.RoomChatHeaderSize
				}
				payload := make([]byte, header+len(content))
				binary.BigEndian.PutUint32(payload[0:4], 1000001)
				binary.BigEndian.PutUint32(payload[4:8], 123)
				if inRoom {
					binary.BigEndian.PutUint16(payload[10:12], uint16(len(content)))
				} else {
					binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
					binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
					binary.BigEndian.PutUint16(payload[14:16], uint16(len(content)))
				}
				copy(payload[header:], content)
				return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 1, 1000001, payload)
			}
			request := packet("/qqt friend-track 7 1000002")
			actorServer, actorClient := net.Pipe()
			peerServer, peerClient := net.Pipe()
			otherServer, otherClient := net.Pipe()
			t.Cleanup(func() {
				actorServer.Close()
				actorClient.Close()
				peerServer.Close()
				peerClient.Close()
				otherServer.Close()
				otherClient.Close()
			})
			roomID := uint16(0)
			if inRoom {
				roomID = 1
			}
			actor := newChatSession(1000001, 1, 1, roomID, actorServer, request)
			actor.Profile.MutedUntil = time.Now().Add(time.Hour).Unix()
			peer := newChatSession(1000002, 2, 1, roomID, peerServer, request)
			// A second session with the same UIN must not consume the reply.
			other := newChatSession(1000001, 1, 1, roomID, otherServer, request)
			server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer, otherServer: other})
			for _, content := range []string{"hello", "/qqt petcodex", "/qqt friend-tracking 7 1000002"} {
				result := server.handleChatMessage(actor, "muted", packet(content))
				if !result.handled || len(result.response) != 0 {
					t.Fatalf("mute bypassed by %q: %+v", content, result)
				}
			}
			result := server.handleChatMessage(actor, "tracking", request)
			if !result.handled || len(result.response) == 0 || result.postResponse == nil {
				t.Fatalf("tracking was blocked: %+v", result)
			}
			actorClient.SetReadDeadline(time.Now().Add(2 * time.Second))
			read := readChatPacket(actorClient)
			result.postResponse()
			got := <-read
			if got.err != nil {
				t.Fatal(got.err)
			}
			inspection, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			body := inspection.Payload
			if inspection.Command != game.SectionChatNotifyCommand || len(body) < 6 {
				t.Fatalf("tracking notification must have reserved system source: %+v", inspection)
			}
			length := int(binary.BigEndian.Uint16(body[4:6]))
			if len(body) < 6+length || string(body[6:6+length]) != "QQT_FRIEND_TRACK|7|1000002|unavailable|0|0|0|0" {
				t.Fatalf("tracking content: %x", body)
			}
			metadata := body[6+length:]
			if len(metadata) != 24 || binary.BigEndian.Uint32(metadata[:4]) != 0 || binary.BigEndian.Uint32(metadata[4:8]) != game.SectionChatSmallBugleIdentity {
				t.Fatalf("tracking notification cannot enter the native private queue: %x", metadata)
			}
			peerClient.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			if _, err := peerClient.Read(make([]byte, 1)); err == nil {
				t.Fatal("tracking response reached a peer")
			}
			otherClient.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			if _, err := otherClient.Read(make([]byte, 1)); err == nil {
				t.Fatal("tracking response reached another connection with the same UIN")
			}
		})
	}
}
