package probe

import (
	"fmt"

	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
)

// appendPostResponse preserves the ordering of protocol-specific peer pushes
// while allowing the lobby projection to be refreshed by the same committed
// mutation. Both callbacks run only after the request acknowledgement has
// been written to the actor.
func appendPostResponse(first, second func()) func() {
	if first == nil {
		return second
	}
	if second == nil {
		return first
	}
	return func() {
		first()
		second()
	}
}

// roomLobbyPushEntry resolves the one ROOM_INFO record currently owned by the
// application world. QQTSection derives an empty card only when the preparing
// bit is set and the packed current-player nibble is zero; a zero flag means an
// in-match card. Removed rooms therefore need that exact native tombstone.
func (server *Server) roomLobbyPushEntry(sectionID, roomID uint16, removed bool) (game.RoomListEntry, error) {
	if sectionID == 0 || roomID == 0 {
		return game.RoomListEntry{}, fmt.Errorf("room lobby push requires a section and room")
	}
	if removed {
		return game.RoomListEntry{RoomID: roomID, RoomFlag: game.RoomListFlagPreparing}, nil
	}
	snapshot, err := server.worldState().LobbySnapshot(sectionID, 0)
	if err != nil {
		return game.RoomListEntry{}, err
	}
	for _, room := range snapshot.Rooms {
		if room.RoomID == roomID {
			return roomListEntry(room)
		}
	}
	return game.RoomListEntry{}, fmt.Errorf("room %d is absent from section %d", roomID, sectionID)
}

// broadcastRoomLobbyMutation updates the native room-browser cache for every
// authenticated game connection browsing the section. QQT 5.2 does not periodically
// rebuild the list while the screen is open; it consumes PUSHROOMINFO (0x008C)
// deltas. Event-driven changes are coalesced for one second; explicit ROOM_LIST
// requests and the HELLO full refresh still return immediately. Auxiliary shop
// sockets deliberately keep liveUIN zero and are excluded from this broadcast.
// In-room players retain their native client cache; changed card IDs are
// coalesced until they return, including removals and room-ID reuse.
func (server *Server) broadcastRoomLobbyMutation(sectionID, roomID uint16, removed bool, result string) {
	server.broadcastRoomLobbyMutationExcept(sectionID, roomID, removed, 0, result)
}

func (server *Server) broadcastRoomLobbyMutationExcept(sectionID, roomID uint16, removed bool, excludedUIN uint32, result string) {
	if sectionID == 0 || roomID == 0 {
		server.log(logEvent{
			Level: "error", Event: "room_lobby_push_projection_failed", RoomID: fmt.Sprint(roomID),
			Result: result, ErrorContext: "room lobby push requires a section and room",
		})
		return
	}
	// 'removed' describes the committed event, not necessarily the state at
	// the end of the window. Never queue its tombstone: the ID may be reused.
	server.roomLobbyPushes.enqueue(roomLobbyMutation{
		roomLobbyKey: roomLobbyKey{sectionID: sectionID, roomID: roomID}, excludedUIN: excludedUIN, result: result,
	}, server.flushRoomLobbyMutations)
}

func (server *Server) flushRoomLobbyMutations(batch []roomLobbyMutation) {
	for first := 0; first < len(batch); {
		last := first + 1
		for last < len(batch) && batch[last].sectionID == batch[first].sectionID {
			last++
		}
		server.sendRoomLobbySectionMutations(batch[first:last])
		first = last
	}
}

func (server *Server) sendRoomLobbySectionMutations(batch []roomLobbyMutation) {
	if len(batch) == 0 {
		return
	}
	// Serialize snapshot -> queue with deferred refreshes. A delayed old batch
	// must never overwrite the newer card sent by a return-to-lobby refresh.
	server.roomLobbyCache.mu.Lock()
	defer server.roomLobbyCache.mu.Unlock()
	if server.roomLobbyCache.closed {
		return
	}
	sectionID := batch[0].sectionID
	snapshot, err := server.worldState().LobbySnapshot(sectionID, 0)
	if err != nil {
		server.log(logEvent{Level: "error", Event: "room_lobby_push_projection_failed", ErrorContext: err.Error()})
		return
	}
	rooms := make(map[uint16]lobbystate.RoomSummary, len(snapshot.Rooms))
	for _, room := range snapshot.Rooms {
		rooms[room.RoomID] = room
	}
	type routedEntry struct {
		entry       game.RoomListEntry
		excludedUIN uint32
	}
	entries := make([]routedEntry, 0, len(batch))
	for _, mutation := range batch {
		// Absence in this section is authoritative even if the same room ID
		// has since been allocated to another section or category.
		entry := game.RoomListEntry{RoomID: mutation.roomID, RoomFlag: game.RoomListFlagPreparing}
		if room, exists := rooms[mutation.roomID]; exists {
			entry, err = roomListEntry(room)
			if err != nil {
				server.log(logEvent{Level: "error", Event: "room_lobby_push_projection_failed", RoomID: fmt.Sprint(mutation.roomID),
					Result: mutation.result, ErrorContext: err.Error()})
				continue
			}
		}
		entries = append(entries, routedEntry{entry: entry, excludedUIN: mutation.excludedUIN})
	}

	server.liveMu.RLock()
	recipients := make([]*connectionSession, 0, len(server.liveSessions))
	for _, session := range server.liveSessions {
		if session == nil {
			continue
		}
		uin := session.liveUIN.Load()
		if uin != 0 && session.liveSectionID.Load() == uint32(sectionID) {
			recipients = append(recipients, session)
		}
	}
	server.liveMu.RUnlock()

	for _, recipient := range recipients {
		uin := recipient.liveUIN.Load()
		if uin == 0 || recipient.liveSectionID.Load() != uint32(sectionID) {
			continue
		}
		filtered := make([]game.RoomListEntry, 0, len(entries))
		for _, entry := range entries {
			if uin != entry.excludedUIN {
				filtered = append(filtered, entry.entry)
			}
		}
		if len(filtered) == 0 {
			continue
		}
		if server.deferRoomLobbyEntriesLocked(recipient, sectionID, filtered) {
			continue
		}
		server.sendRoomLobbyEntriesLocked(recipient, sectionID, rooms, filtered, "qqt_room_lobby_push_coalesced")
	}
}
