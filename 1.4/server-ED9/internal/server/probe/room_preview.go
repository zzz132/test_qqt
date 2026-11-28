package probe

import (
	"fmt"
	"strconv"
	"strings"

	lobbystate "qqtang/internal/game/lobby"
	"qqtang/internal/protocol/game"
)

// Immutable, bounded to the eight visible native lobby cards. The atomic
// pointer lets the existing lobby coalescer publish without taking session.mu.
type roomPreviewSubscription struct {
	request uint32
	uin     uint32
	section uint16
	ids     []uint16
}

func isRoomPreviewCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	fields := strings.Fields(command)
	return ok && len(fields) > 0 && fields[0] == "room-previews"
}

// Caller holds session.mu, as for other private feature commands. No player
// data or room properties are changed; only this connection opts in to extras.
func (server *Server) handleRoomPreviewCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_room_preview_invalid_request"}
	if inRoom || session == nil || session.UIN == 0 || session.RoomID != 0 || session.Profile.SectionID == 0 ||
		server.validateMatchInputConnection(session) != nil || len(args) != 4 || args[1] != "sync" {
		return result
	}
	request, err := strconv.ParseUint(args[2], 10, 32)
	ids := strings.Split(args[3], ",")
	if err != nil || request == 0 || len(ids) > 8 {
		return result
	}
	subscription := &roomPreviewSubscription{request: uint32(request), uin: session.UIN, section: session.Profile.SectionID}
	seen := make(map[uint16]bool, len(ids))
	for _, text := range ids {
		id, err := strconv.ParseUint(text, 10, 16)
		if err != nil || id == 0 || seen[uint16(id)] {
			return result
		}
		seen[uint16(id)] = true
		subscription.ids = append(subscription.ids, uint16(id))
	}
	session.roomPreview.Store(subscription)
	result.result = "qqt_room_preview"
	result.postResponse = func() {
		// Serialize the initial reply with ordinary PUSHROOMINFO and deferred
		// return-to-lobby updates. Always resolve the latest section snapshot.
		server.roomLobbyCache.mu.Lock()
		defer server.roomLobbyCache.mu.Unlock()
		if server.roomLobbyCache.closed || session.roomPreview.Load() != subscription {
			return
		}
		snapshot, err := server.worldState().LobbySnapshot(subscription.section, 0)
		if err != nil {
			return
		}
		rooms := make(map[uint16]lobbystate.RoomSummary, len(snapshot.Rooms))
		for _, room := range snapshot.Rooms {
			rooms[room.RoomID] = room
		}
		server.sendRoomPreviewEntriesLocked(session, subscription.section, rooms, nil)
	}
	return result
}

// Caller holds roomLobbyCache.mu. Native ROOM_INFO is never extended/reused:
// old clients keep the exact wire format; opt-in clients receive private text.
// This shares the one-second mutation coalescer and has no separate timer.
func (server *Server) sendRoomPreviewEntriesLocked(session *connectionSession, sectionID uint16, rooms map[uint16]lobbystate.RoomSummary, changed []game.RoomListEntry) {
	subscription := session.roomPreview.Load()
	if subscription == nil || subscription.section != sectionID || session.liveSectionID.Load() != uint32(sectionID) ||
		session.liveUIN.Load() != subscription.uin || session.liveRoomID.Load() != 0 || session.transportClosed.Load() || session.moderationKicked.Load() {
		return
	}
	for _, id := range subscription.ids {
		if changed != nil {
			found := false
			for _, entry := range changed {
				if entry.RoomID == id {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		room, exists := rooms[id]
		if !exists {
			// A tombstone has no difficulty. A new subscription on reuse has a
			// new request ID; an existing one accepts the newer section revision.
			room.GameType = 255
		}
		text := fmt.Sprintf("QQT_ROOM_PREVIEW|%d|%d|%d|%d|%d|%d|%d|%d", subscription.request, subscription.uin, sectionID, id,
			room.MapID, room.AdventureDifficulty, room.Revision, room.GameType)
		packet, err := game.BuildLocalRawSectionChatNotification(session.packetTemplate(), text)
		if err == nil {
			server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_room_preview_state")
		}
	}
}
