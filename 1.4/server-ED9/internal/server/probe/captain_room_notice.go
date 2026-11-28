package probe

import (
	"strings"

	"qqtang/internal/protocol/game"
)

func captainArrivalContent(nickname string) (string, bool) {
	if nickname == "" {
		return "", false
	}
	for _, r := range nickname {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return "", false
		}
	}
	// Escape the native rich-text introducer if it occurs in a nickname.
	nickname = strings.ReplaceAll(nickname, "/<", "/＜")
	return "防挂大队长「" + nickname + "」驾到！外挂请退场，高手请带飞！", true
}

// Called after the successful create/join reply. Resolve the actor and each
// recipient against current membership so a stale connection cannot announce
// a departed player or deliver a notice to another room.
func (server *Server) sendCaptainArrivalNotice(roomID uint16, actor *connectionSession, nickname string) {
	member, room, joined := server.confirmedPlayerRoom(actor)
	if !joined || member.RoomID != roomID {
		return
	}
	isCaptain := false
	for _, player := range room.Members {
		if player.PlayerID == member.PlayerID {
			isCaptain = player.Identity&uint32(game.IdentityAntiCheatCaptain) != 0
			break
		}
	}
	if !isCaptain {
		return
	}
	content, ok := captainArrivalContent(nickname)
	if !ok {
		return
	}
	for _, peer := range server.uniqueLiveSessions() {
		if peer.liveRoomID.Load() != uint32(roomID) {
			continue
		}
		destination, _, present := server.confirmedPlayerRoom(peer)
		if !present || destination.RoomID != roomID {
			continue
		}
		line := game.RoomChatNotification{
			SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
			DestinationPlayerID: destination.PlayerID,
			Content:             content,
		}
		server.sendChatNotifications([]*connectionSession{peer}, "qqt_room_captain_arrival_notice", func(template []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(template, line)
		})
	}
}
