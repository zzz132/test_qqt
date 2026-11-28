package probe

import (
	"fmt"
	"qqtang/internal/protocol/game"
)

func competitivePointsMessage(awarded, balance uint32, dailyCapped bool) string {
	if awarded == 0 && dailyCapped {
		return "积分已达到今日获取上限，本局未获得积分。"
	}
	text := fmt.Sprintf("本局获得积分 +%d（当前总积分 %d）", awarded, balance)
	if dailyCapped {
		return text + "，超出今日剩余额度的部分未发放。"
	}
	return text + "。"
}

// Called only for committed receipts, after GAME_OVER on the room path.
// Private TCP delivery avoids broadcasting another player's balances.
func (server *Server) writeCompetitivePointsAnnouncement(session *connectionSession, awarded, balance uint32, dailyCapped bool, roomID uint16, gameID uint32) {
	if session == nil || session.connection == nil || gameID == 0 {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		return
	}
	session.competitivePointsNoticeMu.Lock()
	defer session.competitivePointsNoticeMu.Unlock()
	if session.competitivePointsNoticeGameID == gameID {
		return
	}
	packet, err := game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
		SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
		DestinationPlayerID: session.Profile.PlayerID,
		Content:             competitivePointsMessage(awarded, balance, dailyCapped),
	})
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "competitive_points_announcement_failed", ConnectionID: session.connectionID, AccountID: fmt.Sprint(session.UIN), RoomID: fmt.Sprint(roomID), GameID: gameID, ErrorContext: err.Error()})
		return
	}
	server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_competitive_game_points_reward_announcement")
	session.competitivePointsNoticeGameID = gameID
}
