package probe

import (
	"strings"

	"qqtang/internal/protocol/game"
)

// systemAnnouncementMaxRunes caps the operator text so the prefixed system
// line stays inside the native chat widget's ~1024-byte message window.
const systemAnnouncementMaxRunes = 460

// systemAnnouncementPrefix mirrors the official broadcast presentation.
const systemAnnouncementPrefix = "【系统公告】"

// BroadcastSystemAnnouncement delivers a server-authored system line to every
// online player on both of the client's chat channels. The client only renders
// the widget that belongs to its current screen, so sending both is how one
// announcement covers every context:
//
//   - room chat (SourcePlayerID 0xffff): drawn as raw text without the
//     "<nickname>说:" split, the same widget that shows "房主已开始游戏".
//   - section chat with the bugle identity bit: the bugle renderer draws the
//     message verbatim, so it reaches the lobby chat area and the in-game
//     broadcast marquee.
//
// The matching client patch (cmd/qqt-static-system-broadcast) is what keeps the
// section widget from inserting its sentinel "说:" sender for these bare lines.
func (server *Server) BroadcastSystemAnnouncement(content string) {
	content = sanitizeAnnouncementContent(content)
	if content == "" {
		return
	}
	text := systemAnnouncementPrefix + content
	// Both channels go to every player, and the room line is addressed to each
	// recipient's own player ID: the client only renders the widget that
	// belongs to its current screen, and the broadcast selector as destination
	// makes the room widget draw the line twice.
	for _, session := range server.uniqueLiveSessions() {
		roomLine := game.RoomChatNotification{
			SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
			DestinationPlayerID: recipientPlayerID(session),
			Content:             text,
		}
		server.sendChatNotifications([]*connectionSession{session}, "qqt_system_announcement", func(recipient []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(recipient, roomLine)
		})
		// The section widget's ordinary renderer splits at "说:"; the bugle-bit
		// renderer draws the message as-is, so this line rides the bugle
		// identity bit with a bare prefixed text.
		server.sendChatNotifications([]*connectionSession{session}, "qqt_system_announcement_lobby", func(recipient []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(recipient, text)
		})
	}
	server.log(logEvent{
		Level:  "info",
		Event:  "system_announcement",
		Result: "broadcast",
	})
}

func sanitizeAnnouncementContent(content string) string {
	content = strings.TrimSpace(content)
	runes := []rune(content)
	if len(runes) > systemAnnouncementMaxRunes {
		runes = runes[:systemAnnouncementMaxRunes]
	}
	return string(runes)
}
