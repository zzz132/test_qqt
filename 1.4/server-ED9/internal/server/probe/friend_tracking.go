package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"qqtang/internal/protocol/game"
)

const friendTrackPrefix = "QQT_FRIEND_TRACK|"

func isFriendTrackCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return ok && len(args) > 0 && args[0] == "friend-track"
}

// Location lookup is separate from FIND_FRIEND: public profile queries must
// continue to work for non-friends. Friendships are directed, like the roster.
func (server *Server) executeFriendTrackCommand(session *connectionSession, args []string) string {
	var requestID, target uint32
	if len(args) == 3 {
		requestID, _ = featureUint(args[1], 32)
		target, _ = featureUint(args[2], 32)
	}
	reply := func(result string, section, room uint16, status game.FindFriendStatus, locked bool) string {
		lock := 0
		if locked {
			lock = 1
		}
		return fmt.Sprintf("%s%d|%d|%s|%d|%d|%d|%d", friendTrackPrefix, requestID, target, result, section, room, status, lock)
	}
	if requestID == 0 || target == 0 || session == nil || session.UIN == 0 || target == session.UIN {
		return reply("invalid", 0, 0, 0, false)
	}
	if session.CurrentGameID != 0 {
		return reply("in_game", 0, 0, 0, false)
	}
	if server.playerStore == nil {
		return reply("unavailable", 0, 0, 0, false)
	}
	friends, err := server.playerStore.ListFriends(context.Background(), session.UIN)
	if err != nil {
		return reply("unavailable", 0, 0, 0, false)
	}
	isFriend := false
	for _, uin := range friends {
		if uin == target {
			isFriend = true
			break
		}
	}
	if !isFriend {
		return reply("not_friend", 0, 0, 0, false)
	}
	location, err := server.findFriendResponse(session, target)
	if err != nil {
		return reply("unavailable", 0, 0, 0, false)
	}
	if location.Status == game.FindFriendStatusOffline {
		return reply("offline", 0, 0, 0, false)
	}
	locked := false
	if location.RoomID != 0 {
		if room, ok := server.worldState().Room(location.RoomID); ok {
			locked = room.Snapshot().Properties.HasPassword
		}
	}
	return reply("ok", location.SectionID, location.RoomID, location.Status, locked)
}

func (server *Server) handleFriendTrackCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	message := server.executeFriendTrackCommand(session, args)
	uin := session.UIN
	return protocolMessageResult{handled: true, response: response, result: "qqt_friend_track", postResponse: func() {
		server.sendChatNotifications([]*connectionSession{session}, "qqt_friend_track_location", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, message)
		})
		server.log(logEvent{Level: "info", Event: "friend_track_lookup", AccountID: strconv.FormatUint(uint64(uin), 10), Result: message})
	}}
}
