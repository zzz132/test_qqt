package probe

import (
	"bytes"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestRoomPeerUDPPresenceResolvesOwnerAfterWaitingForSender(t *testing.T) {
	server, _, previous := newRoomPeerUDPTestServer(t)
	serverSocket, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { serverSocket.Close(); client.Close() })
	newServer, newClient := net.Pipe()
	t.Cleanup(func() { newServer.Close(); newClient.Close() })
	go io.Copy(io.Discard, newClient)
	current := &connectionSession{Profile: previous.Profile}
	if !server.registerLiveSession(current, newServer, "replacement", "127.0.0.1:18000", "127.0.0.1:42002") {
		t.Fatal("replacement TCP registration failed")
	}
	current.setRoomID(previous.RoomID)
	header := game.LegacyUDPControlHeader{PlayerID: previous.routingPlayerID(), UIN: previous.UIN,
		Type: game.LegacyUDPPresenceType, PacketNumber: 10}
	packet := game.LegacyUDPControlPacket{Header: header, Presence: &game.LegacyUDPEndpoint{}}
	data, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	mutex := server.roomPeerUDPSenderMutex(previous.UIN)
	mutex.Lock()
	locked := true
	defer func() {
		if locked {
			mutex.Unlock()
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.handleLegacyUDPPresence(serverSocket, "game-udp", "queued-presence", serverSocket.LocalAddr().String(), client.LocalAddr().(*net.UDPAddr), packet, data)
	}()
	// Wait for an actual blocked handler rather than guessing with a sleep.
	deadline := time.Now().Add(3 * time.Second)
	for {
		stack := make([]byte, 64<<10)
		n := runtime.Stack(stack, true)
		// Full-suite fixtures can leave enough active goroutines to truncate
		// 64KB before this handler's stack. Inspect all stacks before deciding
		// whether it has reached the held lock; retain the blocked-state check.
		for n == len(stack) {
			stack = make([]byte, len(stack)*2)
			n = runtime.Stack(stack, true)
		}
		blocked := false
		for _, goroutine := range strings.Split(string(stack[:n]), "\n\n") {
			// A runnable handler may merely be entering a mutex helper. Only
			// retire the owner once it actually waits on the held sender lock,
			// after its first validation (not on authMu or the mutex-map lock).
			if strings.Contains(goroutine, "handleLegacyUDPPresence") &&
				strings.Contains(goroutine, "[sync.Mutex.Lock]:") &&
				!strings.Contains(goroutine, "touchAuthenticatedSession") &&
				!strings.Contains(goroutine, "roomPeerUDPSenderMutex(") {
				blocked = true
			}
		}
		if blocked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("presence did not wait for sender lock")
		}
		runtime.Gosched()
	}
	// Model a completed, authenticated same-account handoff while the original
	// request waits. Its owner must be resolved when registration can commit.
	previous.liveUIN.Store(0)
	current.setUIN(header.UIN)
	mutex.Unlock()
	locked = false
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("presence handler stalled")
	}
	expectLegacyUDPPresenceObserved(t, client, serverSocket, packet)
	if server.roomPeerUDPPresence[header.UIN].Session != current {
		t.Fatal("queued Type-1 presence retained the retired TCP owner")
	}
}

// QQTPPP registers once before the hall TCP socket is replaced. The
// continuation must retain both directions without a second Type-1 request.
func TestRoomPeerUDPContinuationRetainsRegisteredReceiver(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	serverSocket := listenRoomPeerUDPTest(t)
	actorSocket := listenRoomPeerUDPTest(t)
	peerSocket := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { serverSocket.Close(); actorSocket.Close(); peerSocket.Close() })
	for index, player := range []*connectionSession{actor, peer} {
		client := []*net.UDPConn{actorSocket, peerSocket}[index]
		endpoint := client.LocalAddr().(*net.UDPAddr)
		request := game.LegacyUDPControlPacket{
			Header: game.LegacyUDPControlHeader{PlayerID: player.routingPlayerID(), UIN: player.UIN,
				Type: game.LegacyUDPPresenceType, PacketNumber: 10},
			Presence: &game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: uint16(endpoint.Port)},
		}
		data, err := request.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(serverSocket, "game-udp", "presence", serverSocket.LocalAddr().String(), endpoint, data)
		expectLegacyUDPPresenceObserved(t, client, serverSocket, request)
	}
	// Exercise the actual authenticated socket handoff used by navigation.
	replacementServer, replacementClient := net.Pipe()
	t.Cleanup(func() { replacementServer.Close(); replacementClient.Close() })
	go io.Copy(io.Discard, replacementClient)
	replacement := &connectionSession{}
	if !server.registerLiveSession(replacement, replacementServer, "replacement", "127.0.0.1:18000", "127.0.0.1:42002") {
		t.Fatal("replacement TCP registration failed")
	}
	if err := server.bindSessionContinuation(replacement, peer.UIN); err != nil {
		t.Fatal(err)
	}
	if !server.promoteSessionContinuation(peer, "peer") {
		t.Fatal("continuation was not promoted")
	}
	server.unregisterLiveSession(peer.connection)
	if presence := server.roomPeerUDPPresence[peer.UIN]; presence.Session != replacement ||
		presence.Address.Port != peerSocket.LocalAddr().(*net.UDPAddr).Port || presence.PacketNumber != 10 {
		t.Fatalf("continuation changed or failed to retain the original registration: %+v", presence)
	}
	if state := server.roomPeerUDPSequences[peer.UIN]; state == nil || !state.Active || state.Generation != 1 || state.OutputHighWater != 10 {
		t.Fatalf("continuation reset the native sequence: %+v", state)
	}
	actor.CurrentGameID, replacement.CurrentGameID = 77, 77
	for _, direction := range []struct {
		sender, recipient   *connectionSession
		source, destination *net.UDPConn
	}{{actor, replacement, actorSocket, peerSocket}, {replacement, actor, peerSocket, actorSocket}} {
		body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{
			Index: 1, Package: game.GameplayDataPackage{
				GameID: 77, PlayerID: direction.sender.routingPlayerID(), Time: 100, MessageIndexes: []uint32{1},
				Messages: []game.BattleMessageData{{Time: 100, DataID: 0x1001, Sequence: 1, GameTime: 100, Data: []byte{1, 2, 3}}},
			},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		packet := game.LegacyUDPControlPacket{
			Header: game.LegacyUDPControlHeader{PlayerID: direction.sender.routingPlayerID(), UIN: direction.sender.UIN,
				Type: game.LegacyUDPMulticastType, PacketNumber: 11},
			Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{
				PlayerID: direction.recipient.routingPlayerID(), UIN: direction.recipient.UIN,
			}}, Data: body},
		}
		data, err := packet.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(serverSocket, "game-udp", "after-handoff", serverSocket.LocalAddr().String(), direction.source.LocalAddr().(*net.UDPAddr), data)
		direction.destination.SetReadDeadline(time.Now().Add(time.Second))
		got := make([]byte, 1024)
		n, _, err := direction.destination.ReadFromUDP(got)
		if err != nil {
			t.Fatalf("first-entry UDP event to UIN %d lost after TCP handoff: %v", direction.recipient.UIN, err)
		}
		if !bytes.Equal(got[:n], data) {
			t.Fatal("handoff changed the native event packet")
		}
	}
}

func TestRoomPeerUDPPresenceTransferDoesNotRebindUnrelatedIdentity(t *testing.T) {
	for _, scenario := range []string{"different_account", "different_player", "different_host", "different_owner", "same_session", "nil_session"} {
		t.Run(scenario, func(t *testing.T) {
			previous := &connectionSession{Profile: game.DefaultPlayerProfile(), remoteAddress: "192.0.2.10:41001"}
			previous.Profile.PlayerID = 1
			previous.setUIN(1_000_001)
			current := &connectionSession{Profile: previous.Profile, remoteAddress: "192.0.2.10:42001"}
			current.setUIN(previous.UIN)
			owner := previous
			switch scenario {
			case "different_account":
				current.setUIN(1_000_002)
			case "different_player":
				current.livePlayerID.Store(2)
			case "different_host":
				current.remoteAddress = "192.0.2.11:42001"
			case "different_owner":
				owner = &connectionSession{}
			case "same_session":
				current = previous
			case "nil_session":
				current = nil
			}
			server := &Server{roomPeerUDPPresence: map[uint32]roomPeerUDPEndpoint{previous.UIN: {PlayerID: 1, Session: owner}}}
			server.transferRoomPeerUDPPresence(previous, current)
			if server.roomPeerUDPPresence[previous.UIN].Session != owner {
				t.Fatal("unrelated identity inherited a registered UDP endpoint")
			}
		})
	}
}
