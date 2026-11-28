package probe

import (
	"context"
	"sort"
	"sync"
	"time"

	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
)

// Keep IDs, never old ROOM_INFO records: deleted/reused room numbers must be
// resolved against the current section when the client next needs its cache.
// Account keys survive the existing atomic primary-socket continuation.
type roomLobbyDeferredEntry struct {
	sectionID uint16
	roomIDs   map[uint16]struct{}
}

type roomLobbyDeferredCache struct {
	mu      sync.Mutex
	closed  bool
	pending map[uint32]roomLobbyDeferredEntry
}

func (cache *roomLobbyDeferredCache) close() {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.closed = true
	cache.pending = nil
}

// Caller holds roomLobbyCache.mu. Bound every account by the native room-list
// maximum. Unexpected ID churn falls back to immediate delivery, never loss.
func (server *Server) deferRoomLobbyEntriesLocked(session *connectionSession, sectionID uint16, entries []game.RoomListEntry) bool {
	if server.config.DisableRoomLobbyLazyUpdates || session.liveRoomID.Load() == 0 {
		return false
	}
	uin := session.liveUIN.Load()
	if uin == 0 || session.transportClosed.Load() || session.liveSectionID.Load() != uint32(sectionID) {
		return false
	}
	cache := &server.roomLobbyCache
	previous := cache.pending[uin]
	if previous.sectionID != sectionID {
		previous = roomLobbyDeferredEntry{sectionID: sectionID, roomIDs: make(map[uint16]struct{})}
	}
	count := len(previous.roomIDs)
	for _, entry := range entries {
		if _, found := previous.roomIDs[entry.RoomID]; !found {
			count++
		}
	}
	if count > game.RoomListMaximumCount {
		return false
	}
	for _, entry := range entries {
		previous.roomIDs[entry.RoomID] = struct{}{}
	}
	if cache.pending == nil {
		cache.pending = make(map[uint32]roomLobbyDeferredEntry)
	}
	cache.pending[uin] = previous
	return true
}

// Caller holds roomLobbyCache.mu from before obtaining the section snapshot
// until after enqueue. No session mutex or socket I/O is taken under this lock.
func (server *Server) sendRoomLobbyEntriesLocked(session *connectionSession, sectionID uint16, rooms map[uint16]lobbystate.RoomSummary, entries []game.RoomListEntry, result string) {
	uin := session.liveUIN.Load()
	if uin == 0 || session.transportClosed.Load() || session.liveSectionID.Load() != uint32(sectionID) {
		return
	}
	pending, havePending := server.roomLobbyCache.pending[uin]
	if havePending && pending.sectionID != sectionID {
		delete(server.roomLobbyCache.pending, uin)
		havePending = false
	}
	if havePending {
		ids := make(map[uint16]struct{}, len(pending.roomIDs)+len(entries))
		for roomID := range pending.roomIDs {
			ids[roomID] = struct{}{}
		}
		for _, entry := range entries {
			ids[entry.RoomID] = struct{}{}
		}
		entries = make([]game.RoomListEntry, 0, len(ids))
		for roomID := range ids {
			entry := game.RoomListEntry{RoomID: roomID, RoomFlag: game.RoomListFlagPreparing}
			if room, found := rooms[roomID]; found {
				var err error
				entry, err = roomListEntry(room)
				if err != nil {
					server.log(logEvent{Level: "error", Event: "room_lobby_push_projection_failed", ConnectionID: session.connectionID, ErrorContext: err.Error()})
					return // Retain all IDs for a later refresh.
				}
			}
			entries = append(entries, entry)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].RoomID < entries[j].RoomID })
	}
	template := session.packetTemplate()
	if len(template) == 0 || len(entries) == 0 {
		return
	}
	// Normally one batch. The exceptional ID-churn fallback may need more than
	// 400 entries; split it instead of dropping a cached tombstone.
	for first := 0; first < len(entries); first += game.RoomListMaximumCount {
		last := min(first+game.RoomListMaximumCount, len(entries))
		packet, err := game.BuildLocalRoomPush(template, sectionID, entries[first:last])
		if err != nil {
			server.log(logEvent{Level: "error", Event: "room_lobby_push_build_failed", ConnectionID: session.connectionID, Result: result, ErrorContext: err.Error()})
			return
		}
		if !server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, result) {
			return // A failed/closed connection must not consume its pending cache.
		}
	}
	if havePending {
		delete(server.roomLobbyCache.pending, uin)
	}
	server.sendRoomPreviewEntriesLocked(session, sectionID, rooms, entries)
}

func (server *Server) runRoomLobbyCache(ctx context.Context) {
	defer server.wg.Done()
	ticker := time.NewTicker(roomLobbyPushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			server.flushDeferredRoomLobbyUpdates()
		case <-ctx.Done():
			return
		case <-server.done:
			return
		}
	}
}

// Poll only cheap live-session atomics once per second, even if no other room
// changes after departure. Covers ordinary leave, kick, dissolve, elimination
// and socket continuation without relying on a new client or on the Enter key.
func (server *Server) flushDeferredRoomLobbyUpdates() {
	cache := &server.roomLobbyCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.closed || len(cache.pending) == 0 {
		return
	}
	server.liveMu.RLock()
	active := make(map[uint32]*connectionSession, len(cache.pending))
	for _, session := range server.liveSessions {
		if session != nil && !session.auxiliary && !session.transportClosed.Load() {
			if uin := session.liveUIN.Load(); uin != 0 {
				active[uin] = session
			}
		}
	}
	server.liveMu.RUnlock()
	sections := make(map[uint16]map[uint16]lobbystate.RoomSummary)
	for uin, pending := range cache.pending {
		session := active[uin]
		if session == nil || session.liveSectionID.Load() != uint32(pending.sectionID) {
			delete(cache.pending, uin)
			continue
		}
		if session.liveRoomID.Load() != 0 {
			continue
		}
		rooms, found := sections[pending.sectionID]
		if !found {
			snapshot, err := server.worldState().LobbySnapshot(pending.sectionID, 0)
			if err != nil {
				continue
			}
			rooms = make(map[uint16]lobbystate.RoomSummary, len(snapshot.Rooms))
			for _, room := range snapshot.Rooms {
				rooms[room.RoomID] = room
			}
			sections[pending.sectionID] = rooms
		}
		server.sendRoomLobbyEntriesLocked(session, pending.sectionID, rooms, nil, "qqt_room_lobby_cache_resume")
	}
}
