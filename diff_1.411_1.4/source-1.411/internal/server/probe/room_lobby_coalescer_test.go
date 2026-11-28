package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/application"
)

func lobbyMutationForTest(sectionID, roomID uint16, excludedUIN uint32) roomLobbyMutation {
	return roomLobbyMutation{roomLobbyKey: roomLobbyKey{sectionID: sectionID, roomID: roomID}, excludedUIN: excludedUIN, result: "test_lobby_coalesced"}
}

func flushLobbyForTest(t *testing.T, coalescer *roomLobbyCoalescer, deliver func([]roomLobbyMutation)) {
	t.Helper()
	coalescer.mu.Lock()
	next := coalescer.next
	if next != nil {
		next.timer.Stop()
	}
	coalescer.mu.Unlock()
	if next == nil {
		t.Fatal("no pending coalescing window")
	}
	coalescer.flush(next, deliver)
}

func TestRoomLobbyCoalescerOneSecondWindowDoesNotReset(t *testing.T) {
	var coalescer roomLobbyCoalescer
	t.Cleanup(coalescer.close)
	if roomLobbyPushInterval != time.Second {
		t.Fatal("default lobby window must be one second")
	}
	delivered := make(chan time.Time, 2)
	deliver := func(batch []roomLobbyMutation) {
		if len(batch) != 1 {
			t.Errorf("burst produced %d records, want one", len(batch))
		}
		delivered <- time.Now()
	}
	start := time.Now()
	coalescer.enqueue(lobbyMutationForTest(1, 1, 0), deliver)
	coalescer.mu.Lock()
	first := coalescer.next
	coalescer.mu.Unlock()
	for index := 0; index < 1000; index++ {
		coalescer.enqueue(lobbyMutationForTest(1, 1, 0), deliver)
	}
	coalescer.mu.Lock()
	unchanged := coalescer.next == first && len(coalescer.pending) == 1
	coalescer.mu.Unlock()
	if !unchanged {
		t.Fatal("repeated mutations reset the deadline or grew the dirty set")
	}
	for window := 0; window < 2; window++ {
		select {
		case at := <-delivered:
			if at.Sub(start) < roomLobbyPushInterval {
				t.Fatalf("window %d delivered early after %s", window, at.Sub(start))
			}
		case <-time.After(4 * time.Second):
			t.Fatal("one-second coalescer never delivered")
		}
		if window == 0 {
			start = time.Now()
			coalescer.enqueue(lobbyMutationForTest(1, 1, 0), deliver)
		}
	}
	coalescer.close()
	coalescer.mu.Lock()
	defer coalescer.mu.Unlock()
	if coalescer.next != nil || len(coalescer.pending) != 0 {
		t.Fatal("idle coalescer retained work")
	}
}

func TestRoomLobbyCoalescerIntersectsExcludedAccounts(t *testing.T) {
	for _, test := range []struct {
		name string
		uins []uint32
		want uint32
	}{
		{"same", []uint32{10, 10, 10}, 10},
		{"different", []uint32{10, 20}, 0},
		{"earlier_all", []uint32{0, 10}, 0},
		{"later_all", []uint32{10, 0}, 0},
		{"never_restore", []uint32{10, 20, 20}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var coalescer roomLobbyCoalescer
			t.Cleanup(coalescer.close)
			deliver := func(batch []roomLobbyMutation) {
				if len(batch) != 1 || batch[0].excludedUIN != test.want {
					t.Errorf("coalesced routing = %+v, want excluded %d", batch, test.want)
				}
			}
			for _, uin := range test.uins {
				coalescer.enqueue(lobbyMutationForTest(1, 1, uin), deliver)
			}
			flushLobbyForTest(t, &coalescer, deliver)
		})
	}
}

func TestRoomLobbyCoalescerBoundsPendingAndReleasesOnShutdown(t *testing.T) {
	var coalescer roomLobbyCoalescer
	t.Cleanup(coalescer.close)
	deliver := func([]roomLobbyMutation) { t.Error("cancelled batch delivered") }
	for roomID := uint16(1); roomID <= game.RoomListMaximumCount; roomID++ {
		coalescer.enqueue(lobbyMutationForTest(1, roomID, 0), deliver)
	}
	coalescer.mu.Lock()
	coalescer.next.timer.Stop()
	old := coalescer.next
	coalescer.mu.Unlock()
	// Existing keys must still merge even when a new key would backpressure.
	coalescer.enqueue(lobbyMutationForTest(1, 1, 10), deliver)
	returned := make(chan struct{})
	go func() {
		coalescer.enqueue(lobbyMutationForTest(2, 1, 0), deliver)
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("overflow bypassed the fixed pending bound")
	case <-time.After(30 * time.Millisecond):
	}
	coalescer.mu.Lock()
	count := len(coalescer.pending)
	coalescer.mu.Unlock()
	if count != game.RoomListMaximumCount {
		t.Fatalf("pending count = %d", count)
	}
	coalescer.close()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not unblock a producer")
	}
	coalescer.flush(old, deliver)
	coalescer.enqueue(lobbyMutationForTest(1, 1, 0), deliver)
	coalescer.mu.Lock()
	defer coalescer.mu.Unlock()
	if coalescer.next != nil || coalescer.pending != nil {
		t.Fatal("shutdown rearmed work")
	}
}

func TestRoomLobbyCoalescerSerialFlushWithoutHoldingMutex(t *testing.T) {
	var coalescer roomLobbyCoalescer
	entered, release, flushed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(coalescer.close)
	t.Cleanup(unblock)
	var deliver func([]roomLobbyMutation)
	deliver = func([]roomLobbyMutation) {
		// This would deadlock if projection/delivery ran under the mutex.
		coalescer.enqueue(lobbyMutationForTest(1, 2, 0), deliver)
		close(entered)
		<-release
	}
	coalescer.enqueue(lobbyMutationForTest(1, 1, 0), deliver)
	coalescer.mu.Lock()
	old := coalescer.next
	old.timer.Stop()
	coalescer.mu.Unlock()
	go func() { coalescer.flush(old, deliver); close(flushed) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("delivery held the coalescer mutex")
	}
	coalescer.mu.Lock()
	serial := coalescer.flushing && coalescer.next == nil && len(coalescer.pending) == 1
	coalescer.mu.Unlock()
	if !serial {
		t.Fatal("a second timer was armed during an active delivery")
	}
	closed := make(chan struct{})
	go func() { coalescer.close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("close returned while a delivery was active")
	case <-time.After(30 * time.Millisecond):
	}
	unblock()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("close failed to drain active delivery")
	}
	<-flushed
	coalescer.flush(old, deliver) // stale callback cannot deliver the next window
}

func TestRoomLobbyCoalescerOverflowDrainsWithoutDroppingKeys(t *testing.T) {
	var coalescer roomLobbyCoalescer
	t.Cleanup(coalescer.close)
	batches := make(chan []roomLobbyMutation, 2)
	deliver := func(batch []roomLobbyMutation) { batches <- batch }
	for roomID := uint16(1); roomID <= game.RoomListMaximumCount; roomID++ {
		coalescer.enqueue(lobbyMutationForTest(1, roomID, 0), deliver)
	}
	coalescer.mu.Lock()
	old := coalescer.next
	old.timer.Stop()
	coalescer.mu.Unlock()
	returned := make(chan struct{})
	go func() {
		coalescer.enqueue(lobbyMutationForTest(2, 1, 0), deliver)
		close(returned)
	}()
	select {
	case <-returned:
		t.Fatal("overflow skipped backpressure")
	case <-time.After(30 * time.Millisecond):
	}
	coalescer.flush(old, deliver)
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("draining the full batch failed to wake a producer")
	}
	first := <-batches
	if len(first) != game.RoomListMaximumCount {
		t.Fatalf("first batch lost keys: %d", len(first))
	}
	for index, mutation := range first {
		if mutation.sectionID != 1 || mutation.roomID != uint16(index+1) {
			t.Fatalf("first batch key %d = %+v", index, mutation)
		}
	}
	coalescer.flush(old, func([]roomLobbyMutation) { t.Error("stale callback stole the newer batch") })
	flushLobbyForTest(t, &coalescer, deliver)
	second := <-batches
	if len(second) != 1 || second[0].sectionID != 2 || second[0].roomID != 1 {
		t.Fatalf("overflow key was dropped or rerouted: %+v", second)
	}
}

func newRoomLobbyCoalescerServer(t *testing.T) *Server {
	t.Helper()
	server := &Server{world: application.NewWorld(), logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	t.Cleanup(func() {
		server.roomLobbyPushes.close()
		for connection := range server.liveSessions {
			server.stopTCP(connection)
		}
		server.wg.Wait()
	})
	return server
}

func roomLobbyRecipient(t *testing.T, server *Server, uin uint32, sectionID uint16, template bool) (*connectionSession, net.Conn) {
	t.Helper()
	connection, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	profile := game.DefaultPlayerProfile()
	profile.SectionID = sectionID
	session := &connectionSession{Profile: profile, connection: connection, connectionID: fmt.Sprint(uin)}
	session.setUIN(uin)
	session.liveSectionID.Store(uint32(sectionID))
	if template {
		session.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, sectionID, uin))
	}
	server.liveSessions[connection] = session
	return session, client
}

func createRoomLobbyFixture(t *testing.T, server *Server, uin uint32, sectionID, roomID uint16, name string, gameType roomstate.GameType) {
	t.Helper()
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.SectionID = uint16(uin), sectionID
	if err := server.worldState().EnterLobby(uin, profile); err != nil {
		t.Fatal(err)
	}
	_, err := server.worldState().CreateRoomWithID(uin, profile, roomID,
		roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: gameType}, roomstate.Properties{Name: name})
	if err != nil {
		t.Fatal(err)
	}
}

func assertRoomLobbyPayload(t *testing.T, client net.Conn, uin uint32, sectionID uint16, want []game.RoomListEntry) {
	t.Helper()
	read := <-readChatPackets(client, 1)
	if read.err != nil {
		t.Fatal(read.err)
	}
	packet, err := game.InspectLocalPacket(read.packet)
	if err != nil || packet.Command != game.RoomPushCommand || packet.EnvelopeUIN != uin || packet.SectionID != sectionID {
		t.Fatalf("lobby packet = %+v, %v", packet, err)
	}
	wantPayload, err := game.BuildRoomPushPayload(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(packet.Payload, wantPayload) {
		t.Fatalf("lobby payload = %x, want %x", packet.Payload, wantPayload)
	}
}

func TestRoomLobbyCoalescerBatchesCurrentCardsAndFiltersEachRecipient(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "old", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 1002, 1, 2, "stable", roomstate.GameTypeAdventure)
	_, first := roomLobbyRecipient(t, server, 10, 1, true)
	_, second := roomLobbyRecipient(t, server, 20, 1, true)
	other, _ := roomLobbyRecipient(t, server, 30, 2, true)
	auxiliary, _ := roomLobbyRecipient(t, server, 0, 1, false)
	untemplated, _ := roomLobbyRecipient(t, server, 40, 1, false)
	server.broadcastRoomLobbyMutationExcept(1, 1, false, 10, "first")
	if _, err := server.worldState().UpdateRoomProperties(1001, roomstate.Properties{Name: "newest"}); err != nil {
		t.Fatal(err)
	}
	server.broadcastRoomLobbyMutationExcept(1, 1, false, 20, "second")
	server.broadcastRoomLobbyMutationExcept(1, 2, false, 10, "stable")
	server.broadcastRoomLobbyMutationExcept(1, 2, false, 10, "stable_again")
	server.liveMu.RLock()
	premature := len(server.tcpSenders)
	server.liveMu.RUnlock()
	if premature != 0 {
		t.Fatal("event broadcast sent before the coalescing window")
	}
	flushLobbyForTest(t, &server.roomLobbyPushes, server.flushRoomLobbyMutations)
	newest, err := server.roomLobbyPushEntry(1, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	stable, err := server.roomLobbyPushEntry(1, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	assertRoomLobbyPayload(t, first, 10, 1, []game.RoomListEntry{newest})
	assertRoomLobbyPayload(t, second, 20, 1, []game.RoomListEntry{newest, stable})
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	for _, session := range []*connectionSession{other, auxiliary, untemplated} {
		if server.tcpSenders[session.connection] != nil {
			t.Errorf("unexpected sender for ineligible session %s", session.connectionID)
		}
	}
}

func TestRoomLobbyCoalescerFinalRemovalAndReusedGenerations(t *testing.T) {
	for _, scenario := range []string{"removed", "same_section", "different_section", "reused_then_removed"} {
		t.Run(scenario, func(t *testing.T) {
			server := newRoomLobbyCoalescerServer(t)
			createRoomLobbyFixture(t, server, 1001, 1, 1, "old", roomstate.GameTypeAdventure)
			_, first := roomLobbyRecipient(t, server, 10, 1, true)
			_, second := roomLobbyRecipient(t, server, 20, 2, true)
			server.broadcastRoomLobbyMutation(1, 1, false, "old_creation")
			oldState, _ := server.worldState().Room(1)
			if _, err := server.worldState().LeaveRoom(1001, roomstate.LeaveVoluntary); err != nil {
				t.Fatal(err)
			}
			server.broadcastRoomLobbyMutation(1, 1, true, "old_removal")
			sectionID := uint16(1)
			if scenario == "different_section" {
				sectionID = 2
			}
			if scenario != "removed" {
				createRoomLobbyFixture(t, server, 1002, sectionID, 1, "replacement", roomstate.GameTypeCompetitiveNoItem)
				newState, _ := server.worldState().Room(1)
				if oldState == newState {
					t.Fatal("fixture did not replace the room generation")
				}
				server.broadcastRoomLobbyMutation(sectionID, 1, false, "replacement")
				// Even a late old tombstone cannot delete a replacement card.
				server.broadcastRoomLobbyMutation(1, 1, true, "late_old_removal")
			}
			if scenario == "reused_then_removed" {
				if _, err := server.worldState().LeaveRoom(1002, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
				server.broadcastRoomLobbyMutation(1, 1, true, "final_removal")
			}
			flushLobbyForTest(t, &server.roomLobbyPushes, server.flushRoomLobbyMutations)
			want := game.RoomListEntry{RoomID: 1, RoomFlag: game.RoomListFlagPreparing}
			if scenario == "same_section" {
				var err error
				want, err = server.roomLobbyPushEntry(1, 1, false)
				if err != nil {
					t.Fatal(err)
				}
			}
			assertRoomLobbyPayload(t, first, 10, 1, []game.RoomListEntry{want})
			if scenario == "different_section" {
				entry, err := server.roomLobbyPushEntry(2, 1, false)
				if err != nil {
					t.Fatal(err)
				}
				assertRoomLobbyPayload(t, second, 20, 2, []game.RoomListEntry{entry})
			}
		})
	}
}

func TestRoomLobbyCoalescerExplicitAndFullRefreshStayImmediate(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "current", roomstate.GameTypeAdventure)
	session, _ := roomLobbyRecipient(t, server, 10, 1, true)
	server.broadcastRoomLobbyMutation(1, 1, false, "pending")
	server.roomLobbyPushes.mu.Lock()
	next := server.roomLobbyPushes.next
	next.timer.Stop() // A request must complete even if no background flush runs.
	server.roomLobbyPushes.mu.Unlock()
	config := ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}
	payload := make([]byte, 15)
	binary.BigEndian.PutUint32(payload, session.UIN)
	binary.BigEndian.PutUint16(payload[9:11], 1)
	binary.BigEndian.PutUint16(payload[11:13], game.RoomListMaximumCount)
	payload[13], payload[14] = byte(game.RoomListFilterAllRooms), byte(roomstate.GameTypeAdventure)
	request := testLocalRoutedPacketWithPayload(t, game.RoomListCommand, 2, 0xffff, 1, session.UIN, payload)
	result := server.handleLobbyMessage(config, session, "explicit", request)
	parsed, err := game.InspectLocalPacket(result.response)
	if err != nil || parsed.Command != game.RoomListCommand || len(parsed.Payload) < 5 || binary.BigEndian.Uint16(parsed.Payload[3:5]) != 1 {
		t.Fatalf("immediate ROOM_LIST = %+v, %v", parsed, err)
	}
	hello := make([]byte, 10)
	binary.BigEndian.PutUint32(hello, session.UIN)
	request = testLocalRoutedPacketWithPayload(t, game.HelloCommand, 2, 0xffff, 1, session.UIN, hello)
	result = server.handleRoomMessage(config, session, "full", request)
	ack, err := game.InspectLocalPacket(result.response)
	if err != nil || ack.Command != game.HelloCommand {
		t.Fatalf("immediate HELLO = %+v, %v", ack, err)
	}
	parsed, err = game.InspectLocalPacket(result.followUp)
	if err != nil || parsed.Command != game.RoomPushCommand || binary.BigEndian.Uint16(parsed.Payload[:2]) != 1 {
		t.Fatalf("immediate full push = %+v, %v", parsed, err)
	}
	server.roomLobbyPushes.mu.Lock()
	defer server.roomLobbyPushes.mu.Unlock()
	if server.roomLobbyPushes.next != next || len(server.roomLobbyPushes.pending) != 1 {
		t.Fatal("explicit refresh reset or consumed the coalesced event window")
	}
}

func TestRoomLobbyCoalescerReuseDuringInflightRemovalKeepsWireOrder(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	_, client := roomLobbyRecipient(t, server, 10, 1, true)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "old", roomstate.GameTypeAdventure)
	if _, err := server.worldState().LeaveRoom(1001, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	server.broadcastRoomLobbyMutation(1, 1, true, "removed")
	coalescer := &server.roomLobbyPushes
	coalescer.mu.Lock()
	old := coalescer.next
	old.timer.Stop()
	coalescer.mu.Unlock()
	queued, release, flushed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	go func() {
		coalescer.flush(old, func(batch []roomLobbyMutation) {
			// The old tombstone is now in the TCP queue. The peer deliberately
			// does not read until both generations have been queued.
			server.flushRoomLobbyMutations(batch)
			close(queued)
			<-release
		})
		close(flushed)
	}()
	select {
	case <-queued:
	case <-time.After(time.Second):
		t.Fatal("old tombstone was not enqueued")
	}
	createRoomLobbyFixture(t, server, 1002, 1, 1, "new generation", roomstate.GameTypeCompetitiveNoItem)
	server.broadcastRoomLobbyMutation(1, 1, false, "reused")
	coalescer.mu.Lock()
	waitsForOld := coalescer.flushing && coalescer.next == nil && len(coalescer.pending) == 1
	coalescer.mu.Unlock()
	if !waitsForOld {
		t.Fatal("replacement delivery overtook the active old-generation flush")
	}
	unblock()
	select {
	case <-flushed:
	case <-time.After(time.Second):
		t.Fatal("old flush failed to finish")
	}
	flushLobbyForTest(t, coalescer, server.flushRoomLobbyMutations)
	coalescer.flush(old, func([]roomLobbyMutation) { t.Error("old removal callback ran twice") })
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{{RoomID: 1, RoomFlag: game.RoomListFlagPreparing}})
	newest, err := server.roomLobbyPushEntry(1, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{newest})
}

func TestRoomLobbyCoalescerNativeMaximumBatchRoundTrip(t *testing.T) {
	entries := make([]game.RoomListEntry, game.RoomListMaximumCount)
	for index := range entries {
		entries[index] = game.RoomListEntry{RoomID: uint16(index + 1), Name: strings.Repeat("x", game.RoomNameMaximumBytes-1),
			RoomFlag: game.RoomListFlagPreparing, NumOfPlayer: 0x14, GameType: byte(roomstate.GameTypeAdventure)}
	}
	template := testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, 1, 10)
	packet, err := game.BuildLocalRoomPush(template, 1, entries)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := game.InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.BigEndian.Uint16(parsed.Payload[:2]); got != game.RoomListMaximumCount {
		t.Fatalf("native batch count = %d", got)
	}
	if len(parsed.Payload) != 2+32*game.RoomListMaximumCount || len(packet) >= tcpSendMaxBytes {
		t.Fatalf("unexpected maximum payload/packet size: %d/%d", len(parsed.Payload), len(packet))
	}
	for index := range entries {
		encoded, err := entries[index].MarshalNetworkBinary()
		if err != nil || !bytes.Equal(parsed.Payload[2+32*index:2+32*(index+1)], encoded) {
			t.Fatalf("maximum batch lost ROOM_INFO %d: %v", index+1, err)
		}
	}
}
