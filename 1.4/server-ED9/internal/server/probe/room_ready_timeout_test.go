package probe

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Only catalog admission is under test. These named source-only fixture bytes
// are not a retail map or evidence of a playable Windows scene.
func readyTimeoutCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"map/mapDesc.py":            "(1601, 'pve', 'ready fixture', 15, 13, 4, 'pve01.map', 'x', 'x', 0, '', 1, 3),\n",
		"map/pve01.map":             "ready-timeout-test-map",
		"config/Continue.ini":       "[public]\ncontinuenum=1\n[continue1]\nmaps=1601\n",
		"object/mapElem/mapElem.py": "class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n",
	}
	for name, data := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func readyTimeoutParty(t *testing.T) (*Server, *connectionSession, *connectionSession, *roomstate.State) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServer(t)
	server.mapCatalog = readyTimeoutCatalog(t)
	t.Cleanup(server.roomActors.close)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	owner.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, owner.Profile.SectionID, owner.UIN))
	peer.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xffff, peer.Profile.SectionID, peer.UIN))
	state, _ := server.worldState().Room(owner.RoomID)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	return server, owner, peer, state
}

func readyDeadlineForTest(t *testing.T, server *Server, roomID uint16) *roomReadyDeadline {
	t.Helper()
	server.refreshRoomReadyTimeout(roomID)
	server.roomReadyTimeouts.mu.Lock()
	defer server.roomReadyTimeouts.mu.Unlock()
	pending := server.roomReadyTimeouts.pending[roomID]
	if pending == nil {
		t.Fatal("startable all-ready room has no deadline")
	}
	pending.timer.Stop()
	return pending
}

func TestRoomReadyTimeoutBoundaryRemovesOwnerWithoutDisconnecting(t *testing.T) {
	server, owner, peer, state := readyTimeoutParty(t)
	roomID := owner.RoomID
	readyAt := time.Now()
	pending := readyDeadlineForTest(t, server, roomID)
	armedAt := time.Now()
	if roomReadyOwnerTimeout != 60*time.Second || pending.deadline.Before(readyAt.Add(60*time.Second)) || pending.deadline.After(armedAt.Add(60*time.Second)) {
		t.Fatal("ready timeout is not sixty seconds from all-ready admission")
	}
	for _, early := range []time.Time{readyAt.Add(10 * time.Second), readyAt.Add(30 * time.Second), readyAt.Add(59 * time.Second), pending.deadline.Add(-time.Nanosecond)} {
		if err := server.expireRoomReadyTimeout(roomID, pending, early); err != nil {
			t.Fatal(err)
		}
		if state.Snapshot().OwnerID != owner.Profile.PlayerID || len(state.Snapshot().Members) != 2 {
			t.Fatal("owner removed before the sixty-second deadline")
		}
	}
	if err := server.expireRoomReadyTimeout(roomID, pending, pending.deadline); err != nil {
		t.Fatal(err)
	}
	if got := state.Snapshot(); got.OwnerID != peer.Profile.PlayerID || len(got.Members) != 1 {
		t.Fatalf("succession = %+v", got)
	}
	if owner.RoomID != 0 || owner.liveRoomID.Load() != 0 || owner.liveUIN.Load() == 0 || owner.transportClosed.Load() {
		t.Fatal("owner was not returned to lobby on its existing connection")
	}
	if err := server.expireRoomReadyTimeout(roomID, pending, pending.deadline.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if state.Snapshot().OwnerID != peer.Profile.PlayerID {
		t.Fatal("duplicate callback removed successor")
	}
}

func TestRoomReadyTimeoutDuplicateReadyDoesNotResetDeadline(t *testing.T) {
	server, owner, peer, _ := readyTimeoutParty(t)
	pending := readyDeadlineForTest(t, server, owner.RoomID)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	server.refreshRoomReadyTimeout(owner.RoomID)
	if got := server.roomReadyTimeouts.pending[owner.RoomID]; got != pending {
		t.Fatal("duplicate READY reset deadline")
	}
}

func TestRoomReadyTimeoutCancelsAndRejectsStaleCallbacks(t *testing.T) {
	for _, scenario := range []string{"cancel_ready", "start", "roster_change", "owner_change", "settings_change", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			server, owner, peer, state := readyTimeoutParty(t)
			roomID := owner.RoomID
			pending := readyDeadlineForTest(t, server, roomID)
			switch scenario {
			case "cancel_ready":
				if _, err := server.worldState().SetReady(peer.UIN, false); err != nil {
					t.Fatal(err)
				}
			case "start":
				if _, err := server.worldState().StartMatchWithID(owner.UIN, 777); err != nil {
					t.Fatal(err)
				}
			case "roster_change":
				if _, err := server.worldState().AttachMember(roomID, roomstate.Member{PlayerID: 3, TeamID: 1}); err != nil {
					t.Fatal(err)
				}
			case "owner_change":
				if _, err := server.worldState().LeaveRoom(owner.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "settings_change":
				settings := state.Snapshot().Settings
				settings.Map = roomstate.FixedMapSelection(1601)
				if _, err := server.worldState().UpdateMatchSettings(owner.UIN, settings); err != nil {
					t.Fatal(err)
				}
			case "shutdown":
				server.roomReadyTimeouts.close()
			}
			before := state.Snapshot()
			server.refreshRoomReadyTimeout(roomID)
			if err := server.expireRoomReadyTimeout(roomID, pending, pending.deadline); err != nil {
				t.Fatal(err)
			}
			after := state.Snapshot()
			if after.OwnerID != before.OwnerID || after.Revision != before.Revision || len(after.Members) != len(before.Members) {
				t.Fatalf("stale callback changed room: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestRoomReadyTimeoutReadyAgainUsesFreshFullDeadline(t *testing.T) {
	server, owner, peer, _ := readyTimeoutParty(t)
	old := readyDeadlineForTest(t, server, owner.RoomID)
	if _, err := server.worldState().SetReady(peer.UIN, false); err != nil {
		t.Fatal(err)
	}
	server.refreshRoomReadyTimeout(owner.RoomID)
	if server.roomReadyTimeouts.pending[owner.RoomID] != nil {
		t.Fatal("cancel-ready retained timer")
	}
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	fresh := readyDeadlineForTest(t, server, owner.RoomID)
	if fresh == old || fresh.deadline.Before(before.Add(60*time.Second)) {
		t.Fatal("new readiness did not get a fresh sixty seconds")
	}
	if err := server.expireRoomReadyTimeout(owner.RoomID, old, fresh.deadline); err != nil {
		t.Fatal(err)
	}
	if server.roomReadyTimeouts.pending[owner.RoomID] != fresh {
		t.Fatal("old callback consumed new timer")
	}
}

func TestRoomReadyTimeoutReusedIDRequiresSameState(t *testing.T) {
	server, owner, _, state := readyTimeoutParty(t)
	pending := readyDeadlineForTest(t, server, owner.RoomID)
	other, err := roomstate.New(owner.RoomID, roomstate.Member{PlayerID: 1, TeamID: 1}, state.Snapshot().Settings)
	if err != nil {
		t.Fatal(err)
	}
	if pending.matches(other, state.Snapshot()) {
		t.Fatal("same numeric room/revision accepted different State")
	}
}

func TestRoomReadyTimeoutRoomActorHooksAndUnstartableRooms(t *testing.T) {
	server, owner, peer, _ := readyTimeoutParty(t)
	if err := runRoomActor(server, owner.RoomID, "ready-test", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if server.roomReadyTimeouts.pending[owner.RoomID] == nil {
		t.Fatal("actor completion did not schedule deadline")
	}
	server.mapCatalog = nil
	pending := server.roomReadyTimeouts.pending[owner.RoomID]
	if err := server.expireRoomReadyTimeout(owner.RoomID, pending, pending.deadline); err != nil {
		t.Fatal(err)
	}
	if owner.RoomID == 0 {
		t.Fatal("owner kicked after map catalog became unavailable")
	}
	if _, err := server.worldState().SetReady(peer.UIN, false); err != nil {
		t.Fatal(err)
	}
	if err := runRoomActor(server, owner.RoomID, "cancel-ready-test", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if server.roomReadyTimeouts.pending[owner.RoomID] != nil {
		t.Fatal("unstartable room retained deadline")
	}
}

func TestRoomReadyTimeoutNotForSoloChatOrMissingOwner(t *testing.T) {
	base := roomstate.Snapshot{OwnerID: 1, Phase: roomstate.PhasePreparing,
		Settings: roomstate.MatchSettings{GameType: roomstate.GameTypeAdventure},
		Members:  []roomstate.Member{{PlayerID: 1}, {PlayerID: 2, Ready: true}}}
	if !roomAllPeersReady(base) {
		t.Fatal("owner must not require a READY flag")
	}
	for _, scenario := range []string{"solo", "chat", "missing_owner", "active_game", "settling", "unready"} {
		snapshot := base
		switch scenario {
		case "solo":
			snapshot.Members = base.Members[:1]
		case "chat":
			snapshot.Settings.GameType = roomstate.GameTypeChat
		case "missing_owner":
			snapshot.OwnerID = 3
		case "active_game":
			snapshot.ActiveGameID = 9
		case "settling":
			snapshot.Phase = roomstate.PhaseSettling
		case "unready":
			snapshot.Members = []roomstate.Member{{PlayerID: 1}, {PlayerID: 2}}
		}
		if roomAllPeersReady(snapshot) {
			t.Fatalf("invalid candidate: %s", scenario)
		}
	}
}

func TestRoomReadyTimeoutNotifiesRealSuccessorAndTarget(t *testing.T) {
	server, sessions, clients := newStaffKickRoom(t, game.IdentityPatrol, byte(roomstate.GameTypeAdventure))
	server.mapCatalog = readyTimeoutCatalog(t)
	t.Cleanup(server.roomReadyTimeouts.close)
	t.Cleanup(server.roomLobbyPushes.close)
	for id, session := range sessions {
		if id != 4 {
			if _, err := server.worldState().SetReady(session.UIN, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	pending := readyDeadlineForTest(t, server, 1)
	reads := make(map[uint16]<-chan chatPacketRead)
	for id, client := range clients {
		count := 1 // Peer leave remains immediate; in-room lobby cards are deferred.
		if id == 4 {
			count = 3
		} // kick + own leave + lobby update
		reads[id] = readChatPackets(client, count)
	}
	if err := server.expireRoomReadyTimeout(1, pending, pending.deadline); err != nil {
		t.Fatal(err)
	}
	for id := range sessions {
		if id == 4 {
			packet := <-reads[id]
			parsed, err := game.InspectLocalPacket(packet.packet)
			if packet.err != nil || err != nil || parsed.Command != game.KickOffRoomNotifyCommand {
				t.Fatalf("host kick: %+v %v %v", parsed, packet.err, err)
			}
		}
		packet := <-reads[id]
		parsed, err := game.InspectLocalPacket(packet.packet)
		if packet.err != nil || err != nil || parsed.Command != game.LeaveRoomNotifyCommand || len(parsed.Payload) != 8 {
			t.Fatalf("player%d leave: %+v %v %v", id, parsed, packet.err, err)
		}
		if binary.BigEndian.Uint16(parsed.Payload[:2]) != 4 || binary.BigEndian.Uint16(parsed.Payload[2:4]) != 1 {
			t.Fatalf("player%d wrong successor: %x", id, parsed.Payload)
		}
		if id == 4 {
			packet = <-reads[id]
			parsed, err = game.InspectLocalPacket(packet.packet)
			if packet.err != nil || err != nil || parsed.Command != game.RoomPushCommand {
				t.Fatalf("player%d lobby update: %+v %v %v", id, parsed, packet.err, err)
			}
		}
	}
	// Remaining members still see the real successor notification immediately,
	// but receive their latest lobby cards only after returning to that screen.
	for id, session := range sessions {
		if id == 4 {
			continue
		}
		if _, pending := lobbyCacheCount(server, session.UIN); pending != 1 {
			t.Fatalf("player%d pending lobby cards = %d", id, pending)
		}
		session.liveRoomID.Store(0)
	}
	server.flushDeferredRoomLobbyUpdates()
	for id, client := range clients {
		if id != 4 {
			entry, err := server.roomLobbyPushEntry(1, 1, false)
			if err != nil {
				t.Fatal(err)
			}
			assertRoomLobbyPayload(t, client, sessions[id].UIN, 1, []game.RoomListEntry{entry})
		}
	}
	if sessions[4].transportClosed.Load() || sessions[4].liveUIN.Load() == 0 {
		t.Fatal("timeout disconnected account")
	}
}

func TestRoomReadyTimeoutTimerActuallyFires(t *testing.T) {
	server, owner, peer, state := readyTimeoutParty(t)
	roomID, successor := owner.RoomID, peer.Profile.PlayerID
	if err := runRoomActor(server, roomID, "ready-timer-integration", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	server.roomReadyTimeouts.mu.Lock()
	pending := server.roomReadyTimeouts.pending[roomID]
	server.roomReadyTimeouts.mu.Unlock()
	if pending == nil {
		t.Fatal("room actor did not arm the real timer")
	}
	deadline := time.NewTimer(time.Until(pending.deadline) + 3*time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-poll.C:
			if state.Snapshot().OwnerID == successor {
				if time.Now().Before(pending.deadline) {
					t.Fatal("real timer fired before sixty seconds")
				}
				// Drain the actor command before fixture cleanup closes clients.
				if err := runRoomActor(server, roomID, "ready-timer-drained", func() error { return nil }); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-deadline.C:
			t.Fatal("real timer did not submit owner removal to the room actor")
		}
	}
}
