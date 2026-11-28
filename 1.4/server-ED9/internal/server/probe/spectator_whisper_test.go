package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func spectatorWhisperRequest(t *testing.T, uin, destination uint32, content string) []byte {
	t.Helper()
	payload := make([]byte, game.AcrossSectionChatHeaderSize+len(content))
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint32(payload[8:12], 1)
	binary.BigEndian.PutUint16(payload[12:14], 2)
	binary.BigEndian.PutUint32(payload[14:18], destination)
	binary.BigEndian.PutUint16(payload[18:20], uint16(len(content)))
	copy(payload[20:], content)
	return testLocalRoutedPacketWithPayload(t, game.ChatAcrossSectionCommand, 3, 0xffff, 1, uin, payload)
}

func TestSpectatorWhisperWatchReturnsCallerTicketAndKeepsTargetSilent(t *testing.T) {
	server, admin, owner, _ := newPatrolLocationTest(t)
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID = 99
	source := strings.Split(server.executeSpectatorScreenCommand(owner, []string{"screen", "source"}), "|")
	if len(source) != 6 || source[2] != "SOURCE" {
		t.Fatal(source)
	}
	adminServer, adminClient := net.Pipe()
	ownerServer, ownerClient := net.Pipe()
	t.Cleanup(func() { adminServer.Close(); adminClient.Close(); ownerServer.Close(); ownerClient.Close() })
	admin.connection, owner.connection = adminServer, ownerServer
	server.liveSessions = map[net.Conn]*connectionSession{adminServer: admin, ownerServer: owner}
	cleanupTestTCPSenders(t, server)
	request := spectatorWhisperRequest(t, admin.UIN, owner.UIN, "/qqt screen watch 63")
	admin.notePacket(request)
	owner.notePacket(spectatorWhisperRequest(t, owner.UIN, admin.UIN, "hello"))
	result := server.handleChatMessage(admin, "private-watch", request)
	if !result.handled || result.postResponse == nil {
		t.Fatal("watch not handled")
	}
	if err := adminClient.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := ownerClient.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	adminRead, ownerRead := readChatPacket(adminClient), readChatPacket(ownerClient)
	result.postResponse()
	got := <-adminRead
	if got.err != nil {
		t.Fatal(got.err)
	}
	notice, err := game.InspectLocalPacket(got.packet)
	if err != nil {
		t.Fatal(err)
	}
	length := int(binary.BigEndian.Uint16(notice.Payload[4:6]))
	view := strings.Split(string(notice.Payload[6:6+length]), "|")
	if len(view) != 6 || view[0] != "QQT_SPECTATE" || view[1] != "1" || view[2] != "VIEW" || view[5] != "63" {
		t.Fatal(view)
	}
	grant := server.screenGrants[view[3]]
	if grant == nil || grant.owner != admin || grant.source != server.screenGrants[source[3]] || !server.screenGrantValid(grant) {
		t.Fatal("private transport changed caller-bound view authorization")
	}
	if got := <-ownerRead; got.err == nil {
		t.Fatalf("source received a spectator whisper: %x", got.packet)
	} else if err, ok := got.err.(net.Error); !ok || !err.Timeout() {
		t.Fatal(got.err)
	}
	if admin.RoomID != 0 || admin.CurrentGameID != 0 || len(state.Snapshot().Members) != 1 {
		t.Fatal("read-only watch changed room membership")
	}
	actions, err := server.playerStore.ModerationActions(t.Context(), 10)
	if err != nil || len(actions) != 1 || actions[0].ActorUIN != admin.UIN || actions[0].TargetUIN != owner.UIN || actions[0].Action != "spectator_request" {
		t.Fatalf("watch audit changed: %+v / %v", actions, err)
	}
}

func TestSpectatorCommandsWithRetainedWhisperRecipientNeverNotifyTarget(t *testing.T) {
	for _, command := range []string{"/qqt screen status", "/qqt screen watch 63", "/qqt screen source", "/qqt screen off", "/kinchat off"} {
		t.Run(command, func(t *testing.T) {
			const actorUIN, peerUIN uint32 = 1_000_001, 1_000_002
			actorServer, actorClient := net.Pipe()
			peerServer, peerClient := net.Pipe()
			t.Cleanup(func() { actorServer.Close(); actorClient.Close(); peerServer.Close(); peerClient.Close() })
			request := spectatorWhisperRequest(t, actorUIN, peerUIN, command)
			actor := newChatSession(actorUIN, 1, 1, 0, actorServer, request)
			peer := newChatSession(peerUIN, 2, 1, 0, peerServer, spectatorWhisperRequest(t, peerUIN, actorUIN, "hello"))
			server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
			result := server.handleChatMessage(actor, "spectator-whisper", request)
			if !result.handled || len(result.response) != 0 {
				t.Fatal("retained-selector control must not acknowledge and echo the raw whisper")
			}
			if err := peerClient.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			if err := actorClient.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			peerRead, actorRead := readChatPacket(peerClient), readChatPacket(actorClient)
			if result.postResponse != nil {
				result.postResponse()
			}
			if got := <-peerRead; got.err == nil {
				t.Fatalf("watched/selected player received a whisper for %q: %x", command, got.packet)
			} else if err, ok := got.err.(net.Error); !ok || !err.Timeout() {
				t.Fatalf("target read: %v, want timeout without a notification", got.err)
			}
			if command == "/kinchat off" {
				actorClient.Close()
				<-actorRead
				return
			}
			got := <-actorRead
			if got.err != nil {
				t.Fatal(got.err)
			}
			packet, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			if packet.Command != game.SectionChatNotifyCommand || !bytes.HasPrefix(packet.Payload[6:], []byte("QQT_SPECTATE|1000001|")) {
				t.Fatalf("screen control did not return a private machine record to its caller: %x", got.packet)
			}
			if strings.Contains(command, "watch") && !bytes.HasPrefix(packet.Payload[6:], []byte("QQT_SPECTATE|1000001|ERR|")) {
				t.Fatal("whisper path bypassed the caller's watch permission")
			}
			if actor.spectatingRoomID.Load() != 0 || peer.spectatingRoomID.Load() != 0 || actor.RoomID != 0 || peer.RoomID != 0 {
				t.Fatal("screen control changed room membership or granted the selected player's authority")
			}
		})
	}
}
