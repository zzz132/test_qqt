package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

// The retail UserClickSeatInRoom rejects the real room owner as a target. The
// staff UI therefore sends this private command over the same authenticated,
// room-serialized TCP connection, without changing any host ID or host flag.
func (server *Server) handleStaffRoomKickCommand(actor *connectionSession, packet, response []byte, args []string, inRoom bool) protocolMessageResult {
	reject := func(reason string) protocolMessageResult {
		result := protocolMessageResult{handled: true, response: response, result: "qqt_staff_room_kick_rejected_" + reason}
		server.addStaffRoomKickFailureNotice(actor, &result, inRoom)
		return result
	}
	if actor == nil {
		return reject("unauthenticated")
	}
	if !inRoom || actor.RoomID == 0 || len(args) != 2 {
		return reject("invalid_command")
	}
	targetUIN, err := featureUint(args[1], 32)
	if err != nil {
		return reject("invalid_target")
	}
	var targetPlayerID uint16
	for _, candidate := range server.liveRoomRoutingSessions(actor.RoomID) {
		if candidate.liveUIN.Load() == targetUIN {
			targetPlayerID = candidate.routingPlayerID()
			break
		}
	}
	if targetPlayerID == 0 {
		return reject("target_not_in_room")
	}
	result := server.kickRoomPlayer(actor, actor.connectionID, packet, game.KickOffPlayerRequest{
		UIN: actor.UIN, PlayerID: targetPlayerID, PlayerUIN: targetUIN,
	}, func(_ game.KickOffPlayerResult) ([]byte, error) {
		// Chat commands always ACK the consumed request. Rejection details are
		// private system text, rather than a native host-kick response.
		return response, nil
	})
	if result.result != "qqt_room_kick_success" {
		server.addStaffRoomKickFailureNotice(actor, &result, true)
	}
	return result
}

func (server *Server) addStaffRoomKickFailureNotice(actor *connectionSession, result *protocolMessageResult, inRoom bool) {
	if actor == nil {
		return
	}
	uin, roomID, playerID := actor.UIN, actor.RoomID, actor.Profile.PlayerID
	result.postResponse = func() {
		server.sendUINNotification(uin, "qqt_staff_room_kick_rejected_notice", func(template []byte) ([]byte, error) {
			message := "踢人失败：请确认目标仍在本房间、房间尚未开局，并符合踢人权限和保护规则。"
			if inRoom && roomID != 0 {
				return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
					SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: playerID, Content: message,
				})
			}
			return game.BuildLocalAcrossSectionChatNotification(template, game.AcrossSectionChatNotification{SourceUIN: uin, Nickname: "系统", Content: message})
		})
		server.log(logEvent{Level: "info", Event: "staff_room_kick_command_rejected", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(roomID), Result: result.result})
	}
}
