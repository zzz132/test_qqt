package probe

import (
	"fmt"
	"strconv"
	"strings"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// staffDissolveRoomCommandPrefix is the in-game front-end command a patrol or
// game master types into section chat to trigger the same forced room
// dissolution the GM web panel exposes. It is a staff-only path: ordinary
// players who type it are silently rejected and the text never reaches the
// broadcast fan-out.
const staffDissolveRoomCommandPrefix = "/解散房间"

// parseStaffDissolveRoomCommand recognizes "/解散房间 <room id>", tolerating an
// optional separating space ("/解散房间1" or "/解散房间 1"). It returns the
// room id only when the prefix matches; the caller still has to verify the
// sender holds a staff identity.
func parseStaffDissolveRoomCommand(content string) (uint16, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(content), staffDissolveRoomCommandPrefix)
	if !ok {
		return 0, false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return 0, false
	}
	value, err := strconv.ParseUint(rest, 10, 16)
	if err != nil {
		return 0, false
	}
	return uint16(value), true
}

// staffDissolveReply privately tells the operator the outcome of the dissolve
// command. It uses the raw section line so the text renders verbatim (no
// sender "说:" prefix) rather than as a normal chat bubble.
func (server *Server) staffDissolveReply(session *connectionSession, reply string) {
	if session == nil {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		return
	}
	if packet, err := game.BuildLocalRawSectionChatNotification(template, reply); err == nil {
		server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_staff_dissolve_reply")
	}
}

// errorContextText renders an error as a log context string, or "ok" when the
// operation succeeded, so callers can record both outcomes uniformly.
func errorContextText(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

// DissolveRoomByStaff is the operator-side analogue of the native patrol's
// forced room dissolution ("[63]号房间被巡查员强制解散!"). Every occupant is
// removed from the authoritative room state and the room itself is deleted
// (the last departure empties it out of the world), regardless of the room
// phase — that is what makes the dissolution forced. Each occupant receives:
//
//   - KickOffRoomNotification with the native close-scene reason (0x0404
//     reason 4), which tears down the room scene without the owner-kick
//     dialog, and
//   - its own NOTIFY_LEAVE_ROOM, the packet that actually sends the client
//     back to the lobby (see room_kick_dispatch.go for the routing trap that
//     makes the per-target line mandatory).
//
// Afterwards every online player sees the dissolution line on both chat
// channels, mirroring the official patrol announcement.
func (server *Server) DissolveRoomByStaff(roomID uint16) (int, error) {
	removed, err := server.dissolveRoom(roomID)
	if err == nil {
		server.broadcastRoomDissolutionNotice(roomID, nil)
	}
	return removed, err
}

// DissolveRoomByStaffAs is the patrol-command flavour of DissolveRoomByStaff:
// the dissolution announcement is spoken in the operator's own name and
// renders exactly like the operator's own speech — the native
// "[巡查]名字说: [63]号房间被巡查员强制解散！". The whole operator session is
// passed so the announcement carries the same fields the operator's own section
// chat does (bare nickname, staff Identity, level Point, kin flag): that is what
// makes QQTSection paint the genuine coloured patrol title and the operator's
// identity marker on every recipient, instead of a plain untitled line. A nil
// operator degrades to the anonymous system broadcast.
func (server *Server) DissolveRoomByStaffAs(roomID uint16, operator *connectionSession) (int, error) {
	// A lower-rank operator may not dissolve a higher-rank owner's room: a 巡查
	// cannot force-dissolve a 网管's room. The owner identity resolves from the
	// live session; an offline owner reads as ordinary and stays dissolvable.
	if state, active := server.worldState().Room(roomID); active && state != nil {
		ownerIdentity := server.staffRoomOwnerIdentity(roomID, state.Snapshot().OwnerID)
		if !staffMayActOn(operator.Profile.Identity, ownerIdentity) {
			return 0, fmt.Errorf("无权强制解散由更高级别管理员创建的房间")
		}
	}
	removed, err := server.dissolveRoom(roomID)
	if err == nil {
		server.broadcastRoomDissolutionNotice(roomID, operator)
	}
	return removed, err
}

// dissolveRoom performs the authoritative forced dissolution without the
// announcement. Every occupant is removed from the world state, retired from
// routing and walked back to the lobby with the close-scene + leave packet
// pair.
func (server *Server) dissolveRoom(roomID uint16) (int, error) {
	if roomID == 0 {
		return 0, fmt.Errorf("dissolve requires a room id")
	}
	state, active := server.worldState().Room(roomID)
	if !active || state == nil {
		return 0, fmt.Errorf("room %d is not open", roomID)
	}
	snapshot := state.Snapshot()

	// Routing snapshot first. One UIN may hold a main and an auxiliary
	// connection projected into the same room, so dedupe by UIN and drive the
	// state transition once per account while notifying every connection.
	type occupant struct {
		session  *connectionSession
		uin      uint32
		playerID uint16
		template []byte
	}
	occupants := make([]occupant, 0, len(snapshot.Members))
	seen := make(map[uint32]struct{}, len(snapshot.Members))
	for _, session := range server.liveRoomRoutingSessions(roomID) {
		uin := session.liveUIN.Load()
		if _, ok := seen[uin]; ok {
			continue
		}
		seen[uin] = struct{}{}
		occupants = append(occupants, occupant{
			session: session, uin: uin,
			playerID: session.routingPlayerID(), template: session.packetTemplate(),
		})
	}
	if len(occupants) == 0 {
		return 0, fmt.Errorf("room %d has no online members to dissolve", roomID)
	}

	for _, occupant := range occupants {
		departure, leaveErr := server.worldState().LeaveRoom(occupant.uin, roomstate.LeaveKicked)
		if leaveErr != nil {
			if _, reconcileErr := server.worldState().ReconcileRoomDeparture(occupant.uin, roomID, occupant.playerID, roomstate.LeaveKicked); reconcileErr != nil {
				return 0, fmt.Errorf("dissolve room %d: remove uin %d: %v; reconcile: %v", roomID, occupant.uin, leaveErr, reconcileErr)
			}
		} else {
			occupant.playerID = departure.Member.PlayerID
		}
		// World is authoritative. Retire the recipient from routing and let
		// its own connection actor consume the local projection, exactly like
		// the kick transaction does.
		occupant.session.publishLiveRoomID(0)
		occupant.session.applyOrEnqueueProjection(sessionProjection{kind: sessionProjectionLeaveRoom, roomID: roomID})
	}

	// The room is empty by construction now, but a drifted ghost membership
	// can keep the record alive; surface that instead of failing silently.
	if _, stillActive := server.worldState().Room(roomID); stillActive {
		server.log(logEvent{
			Level: "warn", Event: "room_dissolve_residue", RoomID: fmt.Sprint(roomID),
			Result: "room_record_still_present",
		})
	}

	for _, occupant := range occupants {
		if len(occupant.template) == 0 {
			continue
		}
		if closeScene, err := game.BuildLocalKickOffRoomNotification(occupant.template, roomID, game.KickOffRoomNotification{
			ReasonID: game.KickOffRoomReasonCloseGameScene, RoomID: roomID, PlayerUIN: occupant.uin,
		}); err == nil {
			server.enqueueTCP(occupant.session.connection, occupant.session.connectionID,
				occupant.session.localAddress, occupant.session.remoteAddress, closeScene, "qqt_room_dissolved_scene")
		}
		if leavePacket, err := game.BuildLocalLeaveRoomNotification(occupant.template, roomID, game.LeaveRoomNotification{
			PlayerID: occupant.playerID, NewRoomOwnerID: 0, NewArbitratorID: 0, MapID: selectedRoomMapID(snapshot),
		}); err == nil {
			server.enqueueTCP(occupant.session.connection, occupant.session.connectionID,
				occupant.session.localAddress, occupant.session.remoteAddress, leavePacket, "qqt_room_dissolved_leave")
		}
	}
	server.log(logEvent{
		Level: "info", Event: "room_dissolved", RoomID: fmt.Sprint(roomID),
		Result: fmt.Sprintf("removed_%d", len(occupants)),
	})
	return len(occupants), nil
}

// broadcastRoomDissolutionNotice publishes the dissolution line on both chat
// channels of every online player. With an operator the lobby line reads
// "[巡查]名字说: [N]号房间被巡查员强制解散！" exactly like the operator's own
// speech, in two flavours:
//
//   - the 综合 chat box line mirrors the operator's own section chat: a BARE
//     nickname plus the operator's staff Identity (see staffAnnouncementSpeaker),
//     so QQTSection paints its own coloured "[巡查]名字说:" title and the
//     operator's identity marker. The title must NOT be baked into the nickname
//     (the client builds it from the identity bits, so a baked copy renders
//     twice) and the 0x4000 bugle bit must not be set (that flips the consumer
//     onto the marquee/小喇叭 renderer, which turns the announcement into the
//     scrolling banner instead of a chat entry).
//   - the in-room channel is the unstyled 0x0093 system row carrying the same
//     wording verbatim (there the title has to live in the text).
//
// Without an operator (GM web panel) it falls back to the anonymous raw system
// line.
func (server *Server) broadcastRoomDissolutionNotice(roomID uint16, operator *connectionSession) {
	content := fmt.Sprintf("[%d]号房间被巡查员强制解散！", roomID)
	hasOperator := operator != nil && operator.Profile.Nickname != ""
	roomText := content
	if hasOperator {
		roomText = staffMuteNicknamePrefix(operator.Profile.Identity) + operator.Profile.Nickname + "说: " + content
	}
	for _, session := range server.uniqueLiveSessions() {
		roomLine := game.RoomChatNotification{
			SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
			DestinationPlayerID: recipientPlayerID(session),
			Content:             roomText,
		}
		server.sendChatNotifications([]*connectionSession{session}, "qqt_room_dissolution_room_line", func(recipient []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(recipient, roomLine)
		})
		server.sendChatNotifications([]*connectionSession{session}, "qqt_room_dissolution_lobby_line", func(recipient []byte) ([]byte, error) {
			if hasOperator {
				return game.BuildLocalSectionChatNotification(recipient, staffAnnouncementSpeaker(operator, content))
			}
			return game.BuildLocalRawSectionChatNotification(recipient, content)
		})
	}
}
