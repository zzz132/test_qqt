package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func expectNoAdventurePacket(t *testing.T, connection net.Conn) {
	t.Helper()
	connection.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	var one [1]byte
	if n, err := connection.Read(one[:]); n != 0 || err == nil {
		t.Fatal("unexpected internal state notification")
	}
	connection.SetReadDeadline(time.Time{})
}

func TestAdventureStateReadyHandshakeDeduplicatesBalancesAndKeepsRepliesPrivate(t *testing.T) {
	const owner = uint32(1000001)
	const points = int64(4000161226)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, owner, nil)
	serverEnd, clientEnd := net.Pipe()
	peerServer, peerClient := net.Pipe()
	t.Cleanup(func() { serverEnd.Close(); clientEnd.Close(); peerServer.Close(); peerClient.Close() })
	actor := newChatSession(owner, 1, 1, 0, serverEnd, request)
	peer := newChatSession(owner+1, 2, 1, 0, peerServer, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor, peerServer: peer})
	server.playerStore = openStaffMuteStore(t)
	profile := actor.Profile
	profile.GameInfo.ExtPoint = points
	if err := server.playerStore.Save(t.Context(), owner, profile); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		server.sendAdventureProgress(owner, points)
	}
	expectNoAdventurePacket(t, clientEnd)
	result, recognized := server.handlePlayerFeatureCommand(actor, request, "/qqt pve-tier sync", false)
	if !recognized || !result.handled || result.postResponse == nil || !actor.adventureStateReady.Load() {
		t.Fatal("ready handshake was not accepted")
	}
	clientEnd.SetReadDeadline(time.Now().Add(time.Second))
	packets := readChatPackets(clientEnd, 2)
	result.postResponse()
	for _, prefix := range []string{"QQT_ADVENTURE_TIER|1000001|-1|34|34|0", "QQT_ADVENTURE_PROGRESS|1000001|4000161226|898707647|34|"} {
		frame := <-packets
		if frame.err != nil {
			t.Fatal(frame.err)
		}
		notice, err := game.InspectLocalPacket(frame.packet)
		if err != nil || notice.Command != game.SectionChatNotifyCommand || !bytes.Contains(notice.Payload, []byte(prefix)) {
			t.Fatalf("sync did not preserve actual account state: %+v / %v", notice, err)
		}
	}
	for range 100 {
		server.sendAdventureProgress(owner, points)
	}
	expectNoAdventurePacket(t, clientEnd)
	expectNoAdventurePacket(t, peerClient)
	clientEnd.SetReadDeadline(time.Now().Add(time.Second))
	changed := readChatPacket(clientEnd)
	server.sendAdventureProgress(owner, points+1)
	frame := <-changed
	if frame.err != nil {
		t.Fatal(frame.err)
	}
	notice, err := game.InspectLocalPacket(frame.packet)
	if err != nil || !bytes.Contains(notice.Payload, []byte("|4000161227|")) {
		t.Fatal("changed courage not delivered", err)
	}
	for range 100 {
		server.sendAdventureProgress(owner, points+1)
	}
	expectNoAdventurePacket(t, clientEnd)
	// A different connection must opt in independently, even for the same UIN.
	reconnected := newChatSession(owner, 1, 1, 0, peerServer, request)
	server.sendAdventureProgressToSession(reconnected, owner, points+1, true)
	expectNoAdventurePacket(t, peerClient)
}

func TestHighCourageUnpreparedProfileQueryHasNoMachineChatFollowUp(t *testing.T) {
	server := newChatTestServer(t, nil)
	server.playerStore = openStaffMuteStore(t)
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.ExtPoint = 4000161226
	if err := server.playerStore.Save(t.Context(), 1000002, profile); err != nil {
		t.Fatal(err)
	}
	actor := &connectionSession{UIN: 1000001, Profile: game.DefaultPlayerProfile()}
	payload := binary.BigEndian.AppendUint32(nil, actor.UIN)
	payload = binary.BigEndian.AppendUint32(payload, 123)
	payload = binary.BigEndian.AppendUint32(payload, 1000002)
	packet := testLocalRoutedPacketWithPayload(t, game.FindFriendCommand, 2, 0xffff, 1, actor.UIN, payload)
	result := server.handleLobbyMessage(ListenerConfig{Response: ResponseConfig{QQTPlayerList: true}}, actor, "unprepared", packet)
	if !result.handled || len(result.response) == 0 || len(result.followUp) != 0 {
		t.Fatal("unprepared client should receive only its ordinary native profile")
	}
}

func TestLegacyTierCommandDoesNotLeakMachineRecord(t *testing.T) {
	const uin = uint32(1000001)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, 1, uin, nil)
	serverEnd, clientEnd := net.Pipe()
	t.Cleanup(func() { serverEnd.Close(); clientEnd.Close() })
	actor := newChatSession(uin, 1, 1, 0, serverEnd, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverEnd: actor})
	server.playerStore = openStaffMuteStore(t)
	if err := server.playerStore.Save(t.Context(), uin, actor.Profile); err != nil {
		t.Fatal(err)
	}
	result, ok := server.handlePlayerFeatureCommand(actor, request, "/qqt pve-tier status", false)
	if !ok || result.postResponse == nil {
		t.Fatal("legacy command not handled")
	}
	clientEnd.SetReadDeadline(time.Now().Add(time.Second))
	reply := readChatPacket(clientEnd)
	result.postResponse()
	frame := <-reply
	if frame.err != nil {
		t.Fatal(frame.err)
	}
	notice, err := game.InspectLocalPacket(frame.packet)
	if err != nil || notice.Command != game.AcrossSectionChatNotifyCommand || bytes.Contains(notice.Payload, []byte("QQT_ADVENTURE_")) {
		t.Fatal("machine record leaked to unprepared chat", err)
	}
}
