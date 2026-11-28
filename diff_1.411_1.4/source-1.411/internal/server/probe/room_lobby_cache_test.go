package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func lobbyCacheCount(server *Server, uin uint32) (accounts, rooms int) {
	server.roomLobbyCache.mu.Lock()
	defer server.roomLobbyCache.mu.Unlock()
	return len(server.roomLobbyCache.pending), len(server.roomLobbyCache.pending[uin].roomIDs)
}

func assertLobbySenderAbsent(t *testing.T, server *Server, session *connectionSession) {
	t.Helper()
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	if server.tcpSenders[session.connection] != nil {
		t.Fatal("in-room session received an unused lobby update")
	}
}

func TestRoomLobbyCacheDefersOnlyInRoomAndResumesWithoutAnotherMutation(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "before", roomstate.GameTypeAdventure)
	inRoom, returned := roomLobbyRecipient(t, server, 10, 1, true)
	inRoom.setRoomID(9)
	_, browsing := roomLobbyRecipient(t, server, 20, 1, true)
	for index := 0; index < 5; index++ {
		name := fmt.Sprintf("latest_%d", index)
		if _, err := server.worldState().UpdateRoomProperties(1001, roomstate.Properties{Name: name}); err != nil {
			t.Fatal(err)
		}
		server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
		current, err := server.roomLobbyPushEntry(1, 1, false)
		if err != nil {
			t.Fatal(err)
		}
		assertRoomLobbyPayload(t, browsing, 20, 1, []game.RoomListEntry{current})
		server.flushDeferredRoomLobbyUpdates()
		assertLobbySenderAbsent(t, server, inRoom)
	}
	if accounts, rooms := lobbyCacheCount(server, 10); accounts != 1 || rooms != 1 {
		t.Fatalf("pending = %d accounts, %d rooms, want 1/1", accounts, rooms)
	}
	inRoom.setRoomID(0)
	server.flushDeferredRoomLobbyUpdates()
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, returned, 10, 1, []game.RoomListEntry{current})
	if accounts, _ := lobbyCacheCount(server, 10); accounts != 0 {
		t.Fatal("successful resume retained stale pending entries")
	}
}

func TestRoomLobbyCacheResolvesDeletionAndReusedRoomFromCurrentSection(t *testing.T) {
	for _, otherSection := range []bool{false, true} {
		t.Run(fmt.Sprint(otherSection), func(t *testing.T) {
			server := newRoomLobbyCoalescerServer(t)
			createRoomLobbyFixture(t, server, 1001, 1, 1, "old1", roomstate.GameTypeAdventure)
			createRoomLobbyFixture(t, server, 1002, 1, 2, "old2", roomstate.GameTypeAdventure)
			session, client := roomLobbyRecipient(t, server, 10, 1, true)
			session.setRoomID(9)
			server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0), lobbyMutationForTest(1, 2, 0)})
			for _, uin := range []uint32{1001, 1002} {
				if _, err := server.worldState().LeaveRoom(uin, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			}
			section := uint16(1)
			if otherSection {
				section = 2
			}
			createRoomLobbyFixture(t, server, 1003, section, 1, "replacement", roomstate.GameTypeCompetitiveNoItem)
			session.setRoomID(0)
			server.flushDeferredRoomLobbyUpdates()
			first := game.RoomListEntry{RoomID: 1, RoomFlag: game.RoomListFlagPreparing}
			if !otherSection {
				first, _ = server.roomLobbyPushEntry(1, 1, false)
			}
			assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{first, {RoomID: 2, RoomFlag: game.RoomListFlagPreparing}})
		})
	}
}

func TestRoomLobbyCacheFollowsPrimaryConnectionContinuation(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	previous, _ := roomLobbyRecipient(t, server, 10, 1, true)
	previous.setRoomID(9)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	continued, client := roomLobbyRecipient(t, server, 10, 1, true)
	previous.setUIN(0) // The live-session ownership transfer is atomic in production.
	continued.setRoomID(0)
	server.flushDeferredRoomLobbyUpdates()
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{current})
	assertLobbySenderAbsent(t, server, previous)
}

func TestRoomLobbyCacheDropsDepartedAccountsAndChangedSections(t *testing.T) {
	for _, change := range []string{"logout", "section", "closed"} {
		t.Run(change, func(t *testing.T) {
			server := newRoomLobbyCoalescerServer(t)
			createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
			session, _ := roomLobbyRecipient(t, server, 10, 1, true)
			session.setRoomID(9)
			server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
			switch change {
			case "logout":
				session.setUIN(0)
			case "section":
				session.liveSectionID.Store(2)
			case "closed":
				session.transportClosed.Store(true)
			}
			server.flushDeferredRoomLobbyUpdates()
			if count, _ := lobbyCacheCount(server, 10); count != 0 {
				t.Fatal("departed identity leaked deferred work")
			}
			assertLobbySenderAbsent(t, server, session)
		})
	}
}

func TestRoomLobbyCacheKeepsPendingWhenNoTemplateOrQueueRejects(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, false)
	session.setRoomID(9)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	session.setRoomID(0)
	server.flushDeferredRoomLobbyUpdates()
	if _, rooms := lobbyCacheCount(server, 10); rooms != 1 {
		t.Fatal("missing template consumed the pending update")
	}
	session.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, 10))
	// A stopped writer rejects enqueue without acknowledging cache delivery.
	server.tcpSenders = map[net.Conn]*tcpSender{session.connection: {closed: true}}
	server.flushDeferredRoomLobbyUpdates()
	if _, rooms := lobbyCacheCount(server, 10); rooms != 1 {
		t.Fatal("queue rejection consumed the pending update")
	}
	delete(server.tcpSenders, session.connection)
	server.flushDeferredRoomLobbyUpdates()
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{current})
}

func TestRoomLobbyCacheCompatibilityRollbackAndExclusion(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	server.config.DisableRoomLobbyLazyUpdates = true
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, true)
	session.setRoomID(9)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{current})
	if accounts, _ := lobbyCacheCount(server, 10); accounts != 0 {
		t.Fatal("rollback deferred a native continuous update")
	}
	server.config.DisableRoomLobbyLazyUpdates = false
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 10)})
	if accounts, _ := lobbyCacheCount(server, 10); accounts != 0 {
		t.Fatal("excluded actor was queued for deferred delivery")
	}
}

func TestRoomLobbyCacheBoundedIDChurnFallsBackWithoutLosingTombstones(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, true)
	session.setRoomID(9)
	batch := make([]roomLobbyMutation, game.RoomListMaximumCount)
	for i := range batch {
		batch[i] = lobbyMutationForTest(1, uint16(i+1), 0)
	}
	server.sendRoomLobbySectionMutations(batch)
	if _, rooms := lobbyCacheCount(server, 10); rooms != game.RoomListMaximumCount {
		t.Fatalf("bounded pending rooms = %d", rooms)
	}
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, game.RoomListMaximumCount+1, 0)})
	for _, wantCount := range []int{game.RoomListMaximumCount, 1} {
		got := <-readChatPackets(client, 1)
		if got.err != nil {
			t.Fatal(got.err)
		}
		packet, err := game.InspectLocalPacket(got.packet)
		if err != nil || packet.Command != game.RoomPushCommand || int(binary.BigEndian.Uint16(packet.Payload[:2])) != wantCount {
			t.Fatalf("churn fallback packet = %+v, %v", packet, err)
		}
	}
	if accounts, _ := lobbyCacheCount(server, 10); accounts != 0 {
		t.Fatal("completed fallback retained pending cards")
	}
}

func TestRoomLobbyCacheTimerResumesAndStops(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	session, client := roomLobbyRecipient(t, server, 10, 1, true)
	session.setRoomID(9)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	server.wg.Add(1)
	done := make(chan struct{})
	go func() { server.runRoomLobbyCache(ctx); close(done) }()
	session.setRoomID(0)
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{current})
	server.roomLobbyCache.close()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cache worker did not stop")
	}
	server.flushDeferredRoomLobbyUpdates()
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	if accounts, _ := lobbyCacheCount(server, 10); accounts != 0 {
		t.Fatal("closed cache accepted deferred work")
	}
}

func TestRoomLobbyCache1200PlayersMergeThirtyBackgroundUpdates(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 4001, 1, 1, "current", roomstate.GameTypeAdventure)
	const players, windows = 1200, 30
	sessions := make([]*connectionSession, players)
	clients := make([]net.Conn, players)
	for i := range sessions {
		sessions[i], clients[i] = roomLobbyRecipient(t, server, uint32(10000+i), 1, true)
		sessions[i].setRoomID(uint16(1 + i/8))
		_ = clients[i].SetReadDeadline(time.Now().Add(30 * time.Second))
	}
	for index := 0; index < windows; index++ {
		if _, err := server.worldState().UpdateRoomProperties(4001, roomstate.Properties{Name: fmt.Sprintf("round_%d", index)}); err != nil {
			t.Fatal(err)
		}
		server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	}
	for _, session := range sessions {
		assertLobbySenderAbsent(t, server, session)
		session.setRoomID(0)
	}
	if accounts, rooms := lobbyCacheCount(server, 10000); accounts != players || rooms != 1 {
		t.Fatalf("1200-player pending = %d/%d", accounts, rooms)
	}
	server.flushDeferredRoomLobbyUpdates()
	current, _ := server.roomLobbyPushEntry(1, 1, false)
	for i, client := range clients {
		assertRoomLobbyPayload(t, client, uint32(10000+i), 1, []game.RoomListEntry{current})
	}
	if accounts, _ := lobbyCacheCount(server, 10000); accounts != 0 {
		t.Fatal("resumed accounts retained pending work")
	}
	t.Logf("synthetic lobby-card deliveries: legacy=%d, deferred=%d, saved=%d; not UDP/gameplay or a public capacity test", players*windows, players, players*(windows-1))
}
