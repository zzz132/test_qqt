package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

type roomCoinNoticeRow = game.RoomCoinNoticeRow

func (server *Server) queueRoomCoinNotice(recipient completedRoomRecipient, gameID uint32, rows []roomCoinNoticeRow) bool {
	if recipient.session == nil || recipient.watchRoom != 0 || !recipient.current() {
		return false
	}
	session := recipient.session
	packet, err := game.BuildLocalRoomCoinNotice(session.packetTemplate(), recipient.uin, uint16(recipient.roomID), gameID, rows)
	if err != nil {
		server.log(logEvent{Level: "warn", Event: "room_coin_notice_encode_failed", GameID: gameID, RoomID: fmt.Sprint(recipient.roomID), ErrorContext: err.Error()})
		return false
	}
	return server.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress,
		packet, "qqt_room_coin_notice", recipient.current)
}
