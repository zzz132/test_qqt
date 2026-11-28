package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
)

func TestAdventureChatDispatchMixedClientsAndModeSwitch(t *testing.T) {
	const actorUIN, peerUIN uint32 = 1000001, 1000002
	payload := make([]byte, game.SectionChatHeaderSize+5)
	binary.BigEndian.PutUint32(payload, actorUIN)
	binary.BigEndian.PutUint16(payload[8:], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:], 5)
	copy(payload[16:], "hello")
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, actorUIN, payload)
	binary.BigEndian.PutUint32(payload, peerUIN)
	peerTemplate := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 2, peerUIN, payload)
	a, ac := net.Pipe()
	p, pc := net.Pipe()
	defer a.Close()
	defer ac.Close()
	defer p.Close()
	defer pc.Close()
	actor := newChatSession(actorUIN, 1, 1, 0, a, request)
	peer := newChatSession(peerUIN, 2, 1, 0, p, peerTemplate)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: actor, p: peer})
	actor.Profile.GameInfo.Point = 12345
	actor.Profile.GameInfo.ExtPoint = 47195712785
	actor.adventureIconsReady.Store(true)
	actor.lobbyGameType.Store(2)
	peer.lobbyGameType.Store(2)
	for _, step := range []struct {
		ready bool
		mode  uint32
		want  uint32
	}{{false, 2, 12345}, {true, 2, 1700000040}, {true, 0, 12345}, {true, 2, 1700000040}} {
		peer.adventureIconsReady.Store(step.ready)
		peer.lobbyGameType.Store(step.mode)
		result := server.handleChatMessage(actor, "icons", request)
		if result.postResponse == nil {
			t.Fatalf("chat rejected: %+v", result)
		}
		ar, pr := readChatPacket(ac), readChatPacket(pc)
		result.postResponse()
		for _, item := range []struct {
			read <-chan chatPacketRead
			want uint32
		}{{ar, 1700000040}, {pr, step.want}} {
			got := <-item.read
			if got.err != nil {
				t.Fatal(got.err)
			}
			packet, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			end := 6 + int(binary.BigEndian.Uint16(packet.Payload[4:6]))
			if point := binary.BigEndian.Uint32(packet.Payload[end+12 : end+16]); point != item.want {
				t.Fatalf("chat badge %d want %d", point, item.want)
			}
		}
	}
	if actor.Profile.GameInfo.Point != 12345 || actor.Profile.GameInfo.ExtPoint != 47195712785 {
		t.Fatal("display token mutated balances")
	}
	// New sockets do not inherit an old connection's opt-in.
	fresh := newChatSession(peerUIN, 2, 1, 0, p, peerTemplate)
	if fresh.adventureIconsReady.Load() {
		t.Fatal("new connection is already opted in")
	}
	// The private handshake carries no public text and is safe to retry.
	for i := 0; i < 2; i++ {
		result, handled := server.handlePlayerFeatureCommand(fresh, peerTemplate, "/qqt adventure-icons ready", false)
		if !handled || !fresh.adventureIconsReady.Load() || result.postResponse != nil || len(result.response) == 0 {
			t.Fatal("bad icon handshake")
		}
	}
}

func TestAdventureRoomBadgePreservesLongContentAndOldClients(t *testing.T) {
	const uin uint32 = 1000001
	packet := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, 1, uin, make([]byte, 12))
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	session := newChatSession(uin, 1, 1, 1, a, packet)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: session})
	note := game.RoomChatNotification{SourcePlayerID: 1, Nickname: "玩家", Content: strings.Repeat("x", 500)}
	for _, step := range []struct{ ready, adventure, want bool }{{false, true, false}, {true, true, true}, {true, false, false}} {
		session.adventureIconsReady.Store(step.ready)
		raw, err := server.adventureChatAudience().buildRoom(packet, note, 47195712785, step.adventure)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := game.InspectLocalPacket(raw)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(decoded.Payload, []byte("/<level=1700000040>")) != step.want {
			t.Fatal("wrong room badge")
		}
		if !bytes.HasSuffix(decoded.Payload, []byte(note.Content)) {
			t.Fatal("chat text truncated")
		}
	}
}

func TestAdventureRoomInitializationHandshakeEnablesSelfAndPeerIcons(t *testing.T) {
	const actorUIN, peerUIN uint32 = 1000001, 1000002
	request := func(uin uint32, playerID uint16, content string) []byte {
		payload := make([]byte, game.RoomChatHeaderSize+len(content))
		binary.BigEndian.PutUint32(payload, uin)
		binary.BigEndian.PutUint16(payload[10:], uint16(len(content)))
		copy(payload[12:], content)
		return testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, playerID, uin, payload)
	}
	a, ac := net.Pipe()
	p, pc := net.Pipe()
	defer a.Close()
	defer ac.Close()
	defer p.Close()
	defer pc.Close()
	actor := newChatSession(actorUIN, 1, 1, 0, a, request(actorUIN, 1, "hello"))
	peer := newChatSession(peerUIN, 2, 1, 0, p, request(peerUIN, 2, "hello"))
	server := newChatTestServer(t, map[net.Conn]*connectionSession{a: actor, p: peer})
	actor.Profile.GameInfo.Point = 12345
	actor.Profile.GameInfo.ExtPoint = 47195712785
	if err := server.createSessionRoom(actor, 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(peer.UIN, peer.Profile, actor.RoomID, peer.selectedRoleID(), 1); err != nil {
		t.Fatal(err)
	}
	peer.setRoomID(actor.RoomID)
	// Neither client has sent lobby chat or a Return-key event. Initialization
	// announces on the room socket; the server consumes it without public text.
	for _, step := range []struct {
		hello               *connectionSession
		wantActor, wantPeer bool
	}{{nil, false, false}, {actor, true, false}, {peer, true, true}, {peer, true, true}} {
		if step.hello != nil {
			packet := request(step.hello.UIN, step.hello.Profile.PlayerID, "/qqt adventure-icons ready")
			result := server.handleChatMessage(step.hello, "init-ready", packet)
			if !result.handled || len(result.response) == 0 || result.postResponse != nil {
				t.Fatalf("initialization handshake leaked or failed: %+v", result)
			}
		}
		result := server.handleChatMessage(actor, "pve-chat", request(actorUIN, actor.Profile.PlayerID, "hello"))
		if result.postResponse == nil {
			t.Fatalf("room message rejected: %+v", result)
		}
		ar, pr := readChatPacket(ac), readChatPacket(pc)
		result.postResponse()
		for _, receiver := range []struct {
			read <-chan chatPacketRead
			want bool
		}{{ar, step.wantActor}, {pr, step.wantPeer}} {
			got := <-receiver.read
			if got.err != nil {
				t.Fatal(got.err)
			}
			packet, err := game.InspectLocalPacket(got.packet)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(packet.Payload, []byte("/<level=1700000040>")) != receiver.want || !bytes.HasSuffix(packet.Payload, []byte("hello")) {
				t.Fatalf("wrong initialization-dependent badge: %x", packet.Payload)
			}
		}
	}
	if actor.Profile.GameInfo.Point != 12345 || actor.Profile.GameInfo.ExtPoint != 47195712785 {
		t.Fatal("icon handshake changed competitive points or courage")
	}
}
