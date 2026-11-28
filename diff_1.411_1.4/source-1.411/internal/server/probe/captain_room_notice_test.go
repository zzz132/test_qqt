package probe

import (
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const captainNoticeExpected = "防挂大队长「夜巡队长」驾到！外挂请退场，高手请带飞！"

func TestCaptainArrivalNoticeContentUsesNicknameVerbatim(t *testing.T) {
	content, ok := captainArrivalContent("夜巡队长")
	if !ok || content != captainNoticeExpected {
		t.Fatalf("content=%q ok=%t", content, ok)
	}
	for _, nickname := range []string{"", "队\n长", "队\x1b[31m长", "队\x7f长"} {
		if got, ok := captainArrivalContent(nickname); ok {
			t.Fatalf("control nickname %q produced %q", nickname, got)
		}
	}
	if got, ok := captainArrivalContent("A队"); !ok || !strings.Contains(got, "「A队」") {
		t.Fatalf("ordinary nickname rewritten: %q %t", got, ok)
	}
}

// drainRoomChatNotices reads framed packets until the read deadline and returns
// the decoded room chat lines.
func drainRoomChatNotices(t *testing.T, connection net.Conn, recipient uint16) []string {
	t.Helper()
	var lines []string
	for {
		if err := connection.SetReadDeadline(time.Now().Add(300 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		header := make([]byte, 4)
		if _, err := io.ReadFull(connection, header); err != nil {
			return lines
		}
		length := int(binary.BigEndian.Uint32(header))
		packet := make([]byte, length)
		copy(packet, header)
		if _, err := io.ReadFull(connection, packet[4:]); err != nil {
			return lines
		}
		inspection, err := game.InspectLocalPacket(packet)
		if err != nil || inspection.Command != game.RoomChatNotifyCommand {
			continue
		}
		decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(inspection.Payload)
		if err != nil {
			continue
		}
		if strings.Contains(string(decoded), captainNoticeExpected) &&
			(len(inspection.Payload) < 4 || binary.BigEndian.Uint16(inspection.Payload[:2]) != game.RoomChatSystemSourcePlayerID ||
				binary.BigEndian.Uint16(inspection.Payload[2:4]) != recipient) {
			t.Fatalf("captain notice is not addressed to player %d", recipient)
		}
		lines = append(lines, string(decoded))
	}
}

func captainNoticeJoinRequest(t *testing.T, session *connectionSession, roomID uint16) []byte {
	t.Helper()
	body := make([]byte, 27)
	binary.BigEndian.PutUint32(body, session.UIN)
	binary.BigEndian.PutUint16(body[8:10], roomID)
	body[10] = 1
	return testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 3, 0xffff, session.Profile.PlayerID, session.UIN, body)
}

func TestCaptainArrivalNoticeFiresOnceOnSuccessfulJoinIncludingCaptain(t *testing.T) {
	for _, test := range []struct {
		name     string
		identity game.PlayerIdentity
		want     bool
	}{
		{"captain", game.IdentityAntiCheatCaptain, true},
		{"patrol", game.IdentityPatrol, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ownerServer, ownerClient := net.Pipe()
			captainServer, captainClient := net.Pipe()
			t.Cleanup(func() {
				_ = ownerServer.Close()
				_ = ownerClient.Close()
				_ = captainServer.Close()
				_ = captainClient.Close()
			})
			const ownerUIN, captainUIN = 1_000_301, 1_000_302
			owner := newChatSession(ownerUIN, 1, 1, 0, ownerServer, taskPacketForTest(t, game.TaskActionCommand, ownerUIN, 2, 2))
			captain := newChatSession(captainUIN, 2, 1, 0, captainServer, taskPacketForTest(t, game.TaskActionCommand, captainUIN, 2, 2))
			captain.Profile.Identity = game.IdentityWithStaffPerks(uint32(test.identity))
			captain.Profile.Nickname = "夜巡队长"
			server := newChatTestServer(t, map[net.Conn]*connectionSession{ownerServer: owner, captainServer: captain})
			if err := server.createSessionRoom(owner, 1, byte(roomstate.GameTypeChat)); err != nil {
				t.Fatal(err)
			}
			roomID := owner.RoomID
			if roomID == 0 {
				t.Fatal("owner room was not created")
			}
			result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, captain, "captain-notice", captainNoticeJoinRequest(t, captain, roomID))
			if !strings.HasPrefix(result.result, "qqt_enter_room_") || len(result.response) == 0 || result.postResponse == nil {
				t.Fatalf("join result=%q response=%d post=%t", result.result, len(result.response), result.postResponse != nil)
			}
			result.postResponse()
			for _, client := range []struct {
				name       string
				connection net.Conn
				playerID   uint16
			}{{"captain", captainClient, 2}, {"owner", ownerClient, 1}} {
				name := client.name
				lines := drainRoomChatNotices(t, client.connection, client.playerID)
				found := 0
				for _, line := range lines {
					if strings.Contains(line, captainNoticeExpected) {
						found++
					}
				}
				if test.want && found != 1 {
					t.Fatalf("%s received %d captain notices, lines=%q", name, found, lines)
				}
				if !test.want && found != 0 {
					t.Fatalf("%s received unexpected captain notice: %q", name, lines)
				}
			}
			// Re-entering the retained room is not a new join and must stay silent.
			again := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, captain, "captain-notice", captainNoticeJoinRequest(t, captain, roomID))
			if again.postResponse != nil {
				again.postResponse()
			}
			found := 0
			for _, line := range drainRoomChatNotices(t, captainClient, 2) {
				if strings.Contains(line, captainNoticeExpected) {
					found++
				}
			}
			if found != 0 {
				t.Fatalf("re-entry repeated the arrival notice %d times", found)
			}
			// A failed join never announces.
			failed := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, captain, "captain-notice", captainNoticeJoinRequest(t, captain, roomID+1))
			if failed.postResponse != nil {
				failed.postResponse()
			}
			if found := strings.Count(strings.Join(drainRoomChatNotices(t, captainClient, 2), "|"), captainNoticeExpected); found != 0 {
				t.Fatalf("failed join announced the captain %d times", found)
			}
		})
	}
}

func TestCaptainArrivalNoticeAfterRoomCreation(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	t.Cleanup(func() { _ = serverConn.Close(); _ = clientConn.Close() })
	const uin = 1_000_301
	request := adventureCreateRoomRequest(t, uin)
	actor := newChatSession(uin, 1, 1, 0, serverConn, request)
	actor.Profile.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain))
	actor.Profile.Nickname = "夜巡队长"
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverConn: actor})
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTCreateRoomSuccess: true}}, actor, "captain-create", request)
	if !strings.HasPrefix(result.result, "qqt_create_room_success_") || result.postResponse == nil {
		t.Fatalf("create result=%q post=%t", result.result, result.postResponse != nil)
	}
	result.postResponse()
	if got := strings.Count(strings.Join(drainRoomChatNotices(t, clientConn, 1), "|"), captainNoticeExpected); got != 1 {
		t.Fatalf("newly created room got %d notices", got)
	}
}
