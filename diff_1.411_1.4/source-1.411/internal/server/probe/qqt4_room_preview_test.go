package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func qqt4PreviewCommand(t *testing.T, server *Server, viewer *connectionSession, serial uint32, ids string) protocolMessageResult {
	t.Helper()
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 2, 0xffff, viewer.Profile.SectionID, viewer.UIN, nil)
	result, handled := server.handlePlayerFeatureCommand(viewer, packet, fmt.Sprintf("/qqt room-previews sync %d %s", serial, ids), false)
	if !handled || result.result != "qqt_room_preview" || result.postResponse == nil {
		t.Fatalf("preview not handled: %s", result.result)
	}
	return result
}

func qqt4ReadPreview(t *testing.T, client net.Conn) []string {
	t.Helper()
	read := <-readChatPackets(client, 1)
	if read.err != nil {
		t.Fatal(read.err)
	}
	inspection, err := game.InspectLocalPacket(read.packet)
	start := bytes.Index(inspection.Payload, []byte("QQT_ROOM_PREVIEW|"))
	if err != nil || inspection.Command != game.SectionChatNotifyCommand || start < 0 {
		t.Fatalf("not a private preview: %+v %v", inspection, err)
	}
	size := int(binary.BigEndian.Uint16(inspection.Payload[4:6]))
	if start != 6 || len(inspection.Payload) < 6+size+8 || binary.BigEndian.Uint32(inspection.Payload[6+size:]) != 0 || binary.BigEndian.Uint32(inspection.Payload[10+size:]) != game.SectionChatSmallBugleIdentity {
		t.Fatal("notice lacks the authenticated server identity")
	}
	text := string(inspection.Payload[start : start+size])
	fields := strings.Split(text, "|")
	if len(fields) != 9 {
		t.Fatalf("malformed preview %q", text)
	}
	return fields
}

func TestQQT4RoomPreviewAllLevelsAndMapProjection(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "unchanged", roomstate.GameTypeAdventure)
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	state, _ := server.worldState().Room(1)
	for level := byte(0); level <= 9; level++ {
		t.Run(fmt.Sprint(level), func(t *testing.T) {
			before := state.Snapshot()
			_, err := server.worldState().SetAdventureDifficulty(1001, before.Signup.Instance, before.Revision, level)
			if (level == 0) != (err == nil) {
				t.Fatalf("retired difficulty level %d: err=%v", level, err)
			}
			if state.Snapshot().Revision != before.Revision {
				t.Fatal("retired selection mutated the room")
			}
			result := qqt4PreviewCommand(t, server, viewer, uint32(level+1), "1")
			result.postResponse()
			fields := qqt4ReadPreview(t, client)
			if fields[6] != "0" || fields[8] != "2" || fields[5] != fmt.Sprint(before.Settings.Map.MapID) {
				t.Fatal(fields)
			}
			entry, err := server.roomLobbyPushEntry(1, 1, false)
			if err != nil || entry.Name != "unchanged" || entry.ContinueID != before.Settings.ContinueID {
				t.Fatalf("legacy projection modified: %+v %v", entry, err)
			}
		})
	}
}

func TestQQT4RoomPreviewMapChangeAndRunningRoom(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "map-room", roomstate.GameTypeAdventure)
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	state, _ := server.worldState().Room(1)
	settings := state.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(1623)
	if _, err := server.worldState().UpdateMatchSettings(1001, settings); err != nil {
		t.Fatal(err)
	}
	snapshot := state.Snapshot()
	if _, err := server.worldState().SetAdventureDifficulty(1001, snapshot.Signup.Instance, snapshot.Revision, 9); err == nil {
		t.Fatal("retired difficulty selected")
	}
	qqt4PreviewCommand(t, server, viewer, 1, "1").postResponse()
	if fields := qqt4ReadPreview(t, client); fields[5] != "1623" || fields[6] != "0" {
		t.Fatal(fields)
	}
	if _, err := server.worldState().StartMatchWithID(1001, 77); err != nil {
		t.Fatal(err)
	}
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	entry, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{entry})
	if fields := qqt4ReadPreview(t, client); fields[5] != "1623" || fields[6] != "0" {
		t.Fatal("running room lost map/difficulty", fields)
	}
}

func TestQQT4RoomPreviewBoundsAndRevokedConnections(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	viewer, _ := roomLobbyRecipient(t, server, 10, 1, true)
	valid := qqt4PreviewCommand(t, server, viewer, 1, "1,2,3,4,5,6,7,8")
	if valid.postResponse == nil {
		t.Fatal("eight slots rejected")
	}
	sub := viewer.roomPreview.Load()
	for _, args := range []string{"room-previews", "room-previews sync", "room-previews sync 1", "room-previews sync 0 1", "room-previews sync -1 1", "room-previews sync 4294967296 1", "room-previews sync x 1", "room-previews sync 2 0", "room-previews sync 2 65536", "room-previews sync 2 1,1", "room-previews sync 2 1,2,3,4,5,6,7,8,9", "room-previews sync 2 1,", "room-previews sync 2 1 extra", "room-previews set 2 1"} {
		t.Run(args, func(t *testing.T) {
			result := server.handleRoomPreviewCommand(viewer, nil, strings.Fields(args), false)
			if result.result != "qqt_room_preview_invalid_request" || result.postResponse != nil || viewer.roomPreview.Load() != sub {
				t.Fatal("malformed input altered subscription", args, result.result)
			}
		})
	}
	for _, kind := range []string{"in-room", "closed", "kicked", "auxiliary", "continuation", "unowned"} {
		t.Run(kind, func(t *testing.T) {
			session, _ := roomLobbyRecipient(t, server, 100+uint32(len(server.liveSessions)), 1, true)
			switch kind {
			case "in-room":
				session.setRoomID(9)
			case "closed":
				session.transportClosed.Store(true)
			case "kicked":
				session.moderationKicked.Store(true)
			case "auxiliary":
				session.auxiliary = true
			case "continuation":
				session.continuation = true
			case "unowned":
				session.liveUIN.Store(0)
			}
			result := server.handleRoomPreviewCommand(session, nil, []string{"room-previews", "sync", "1", "1"}, false)
			if result.postResponse != nil || session.roomPreview.Load() != nil {
				t.Fatal("non-owning/lobby connection subscribed")
			}
		})
	}
}

func TestQQT4RoomPreviewSectionAndVisiblePageIsolation(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "local", roomstate.GameTypeAdventure)
	createRoomLobbyFixture(t, server, 2002, 2, 2, "other-section", roomstate.GameTypeAdventure)
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	old := qqt4PreviewCommand(t, server, viewer, 1, "2")
	current := qqt4PreviewCommand(t, server, viewer, 2, "1,2")
	old.postResponse()
	assertLobbySenderAbsent(t, server, viewer)
	current.postResponse()
	first, second := qqt4ReadPreview(t, client), qqt4ReadPreview(t, client)
	if first[1] != "2" || first[4] != "1" || first[8] != "2" || second[4] != "2" || second[8] != "255" || second[5] != "0" {
		t.Fatal(first, second)
	}
	// No additional metadata is pushed for a room outside the visible page.
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 7, 0)})
	entry, _ := server.roomLobbyPushEntry(1, 7, true)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{entry})
	expectNoAdventurePacket(t, client)
}

func TestQQT4RoomPreviewDifficultyMutationPushAndReuse(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	server.adventureDifficultyClock = func() time.Time { return time.Date(2026, 10, 25, 12, 0, 0, 0, adventureExperienceLocation) }
	createRoomLobbyFixture(t, server, 1001, 1, 1, "old", roomstate.GameTypeAdventure)
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	_, legacyClient := roomLobbyRecipient(t, server, 20, 1, true)
	state, _ := server.worldState().Room(1)
	qqt4PreviewCommand(t, server, viewer, 1, "1").postResponse()
	initial := qqt4ReadPreview(t, client)
	owner, _ := roomLobbyRecipient(t, server, 1001, 1, true)
	owner.setRoomID(1)
	owner.Profile.PlayerID = 1001
	owner.adventureDifficultyReady.Store(true)
	snapshot := state.Snapshot()
	result := server.handleAdventureDifficultyCommand(owner, nil, []string{"pve-difficulty", "set", "1", fmt.Sprint(snapshot.Signup.Instance), fmt.Sprint(snapshot.Revision), "9"}, true)
	owner.adventureDifficultyReady.Store(false) // suppress unrelated in-room response
	if result.postResponse == nil {
		t.Fatal(result.result)
	}
	result.postResponse()
	if after := state.Snapshot(); after.Revision != snapshot.Revision || after.Settings.AdventureDifficulty != 0 {
		t.Fatal("retired request changed current room", after)
	}
	// Exercise the still-supported ordinary map mutation, not a removed
	// difficulty setter, to verify authenticated preview push/reuse isolation.
	settings := state.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(1623)
	if _, err := server.worldState().UpdateMatchSettings(1001, settings); err != nil {
		t.Fatal(err)
	}
	server.broadcastRoomLobbyMutation(owner.Profile.SectionID, 1, false, "ordinary_map_preview")
	flushLobbyForTest(t, &server.roomLobbyPushes, server.flushRoomLobbyMutations)
	entry, _ := server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{entry})
	updated := qqt4ReadPreview(t, client)
	oldRevision, _ := strconv.ParseUint(initial[7], 10, 64)
	revision, _ := strconv.ParseUint(updated[7], 10, 64)
	if updated[6] != "0" || updated[5] != "1623" || revision <= oldRevision {
		t.Fatal(initial, updated)
	}
	assertRoomLobbyPayload(t, legacyClient, 20, 1, []game.RoomListEntry{entry})
	expectNoAdventurePacket(t, legacyClient)
	if _, err := server.worldState().LeaveRoom(1001, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	tombstone, _ := server.roomLobbyPushEntry(1, 1, true)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{tombstone})
	if got := qqt4ReadPreview(t, client); got[8] != "255" {
		t.Fatal(got)
	}
	assertRoomLobbyPayload(t, legacyClient, 20, 1, []game.RoomListEntry{tombstone})
	createRoomLobbyFixture(t, server, 1002, 1, 1, "reused", roomstate.GameTypeAdventure)
	server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
	entry, _ = server.roomLobbyPushEntry(1, 1, false)
	assertRoomLobbyPayload(t, client, 10, 1, []game.RoomListEntry{entry})
	got := qqt4ReadPreview(t, client)
	newRevision, _ := strconv.ParseUint(got[7], 10, 64)
	if got[6] != "0" || newRevision <= revision {
		t.Fatal("reused room kept previous difficulty", got)
	}
	assertRoomLobbyPayload(t, legacyClient, 20, 1, []game.RoomListEntry{entry})
}

func TestQQT4RoomPreviewMuteDoesNotDisableReadOnlyControl(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "room", roomstate.GameTypeAdventure)
	viewer, _ := roomLobbyRecipient(t, server, 10, 1, true)
	viewer.Profile.Nickname = "synthetic"
	viewer.Profile.MutedUntil = time.Now().Add(time.Hour).Unix()
	if err := server.worldState().EnterLobby(viewer.UIN, viewer.Profile); err != nil {
		t.Fatal(err)
	}
	server.playerStore = openStaffMuteStore(t)
	if err := server.playerStore.Save(t.Context(), viewer.UIN, viewer.Profile); err != nil {
		t.Fatal(err)
	}
	content := []byte("/qqt room-previews sync 1 1")
	payload := make([]byte, game.SectionChatHeaderSize+len(content))
	binary.BigEndian.PutUint32(payload, viewer.UIN)
	binary.BigEndian.PutUint16(payload[8:], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:], uint16(len(content)))
	copy(payload[16:], content)
	packet := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, viewer.UIN, payload)
	result := server.handleChatMessage(viewer, "preview-muted", packet)
	if result.result != "qqt_room_preview" || result.postResponse == nil {
		t.Fatal("speech mute disabled private readout", result.result)
	}
}

func TestQQT4RoomPreviewConcurrentSubscriptionAndSnapshot(t *testing.T) {
	server := newRoomLobbyCoalescerServer(t)
	createRoomLobbyFixture(t, server, 1001, 1, 1, "stable", roomstate.GameTypeAdventure)
	viewer, client := roomLobbyRecipient(t, server, 10, 1, true)
	qqt4PreviewCommand(t, server, viewer, 1, "1").postResponse()
	qqt4ReadPreview(t, client)
	// Drain a genuine ordered sender while the actor replaces immutable
	// subscriptions and the coalescer snapshots the current visible settings.
	var workers sync.WaitGroup
	for worker := 0; worker < 2; worker++ {
		workers.Go(func() {
			for index := 0; index < 40; index++ {
				if worker == 0 {
					viewer.mu.Lock()
					result := server.handleRoomPreviewCommand(viewer, nil, []string{"room-previews", "sync", fmt.Sprint(index + 2), "1"}, false)
					viewer.mu.Unlock()
					result.postResponse()
				} else {
					server.sendRoomLobbySectionMutations([]roomLobbyMutation{lobbyMutationForTest(1, 1, 0)})
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
	go func() {
		for {
			frame := <-readChatPackets(client, 1)
			if frame.err != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("subscription/coalescer lock inversion")
	}
}
