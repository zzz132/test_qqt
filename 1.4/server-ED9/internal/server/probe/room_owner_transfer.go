package probe

import (
	"fmt"
	"strconv"
	"strings"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func isRoomOwnerTransferCommand(content string) bool {
	command, recognized := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return recognized && len(args) >= 2 && args[0] == "room-options" && (args[1] == "transfer" || args[1] == "owner-sync")
}

// Runs on the ordinary room actor. The destination is chosen by authoritative
// seat order; neither an account nor a target player ID is accepted from UI.
func (server *Server) handleRoomOwnerTransfer(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_room_owner_transfer_rejected"}
	if !inRoom || session == nil || session.auxiliary || server.validateMatchInputConnection(session) != nil {
		return result
	}
	member, before, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID {
		return result
	}
	if len(args) == 3 && args[1] == "owner-sync" && args[2] == "1" {
		session.roomOwnerTransferReady.Store(true)
		session.adventureDifficultyReady.Store(true)
		result.result = "qqt_room_owner_transfer_ready"
		result.postResponse = func() { server.sendAdventureDifficultyState(session, session.UIN, before) }
		return result
	}
	reject := func(message string) protocolMessageResult {
		result.postResponse = func() {
			server.sendChatNotifications([]*connectionSession{session}, "qqt_room_owner_transfer_rejected", func(template []byte) ([]byte, error) {
				return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: member.PlayerID, Content: message})
			})
			server.sendAdventureDifficultyState(session, session.UIN, server.roomSignupSnapshot(member.RoomID))
		}
		return result
	}
	if len(args) != 5 || args[0] != "room-options" || args[1] != "transfer" {
		return reject("转让请求无效，请重新操作。")
	}
	roomID, e1 := strconv.ParseUint(args[2], 10, 16)
	instance, e2 := strconv.ParseUint(args[3], 10, 64)
	revision, e3 := strconv.ParseUint(args[4], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || uint16(roomID) != before.RoomID || instance != before.Signup.Instance || revision != before.Revision {
		return reject("房间已变化，请查看当前房间后重新转让。")
	}
	if before.OwnerID != member.PlayerID || before.Phase != roomstate.PhasePreparing || before.ActiveGameID != 0 {
		return reject("只有房主可以在等待阶段转让房主。")
	}
	if server.contestPlanForRoom(member.RoomID) != nil || before.WeddingActive || before.WeddingPending {
		return reject("赛事或婚礼进行期间暂不能转让房主。")
	}
	if _, err := roomstate.NextOwner(before); err != nil {
		return reject(err.Error())
	}
	// Each matching UI requests the existing same-room EnterRoom refresh when
	// the authoritative owner changes. Old clients cannot silently retain a
	// different native owner; require the explicit capability from every peer.
	for _, player := range before.Members {
		live := server.liveRoomSessionForPlayer(before.RoomID, player.PlayerID)
		if live == nil || live.auxiliary || live.transportClosed.Load() || live.moderationKicked.Load() || live.liveRoomID.Load() != uint32(before.RoomID) || live.liveUIN.Load() == 0 || !live.roomOwnerTransferReady.Load() {
			return reject("请全员使用支持房主转让的配套客户端，连接稳定后重试。")
		}
	}
	current, err := server.worldState().TransferNextRoomOwner(sessionWorldUIN(session), instance, revision)
	if err != nil {
		return reject(err.Error())
	}
	result.result = fmt.Sprintf("qqt_room_owner_transferred_%d", current.OwnerID)
	result.postResponse = func() {
		server.broadcastRoomLobbyMutation(member.SectionID, current.RoomID, false, "qqt_room_owner_changed")
		server.publishAdventureDifficultyState(current)
		server.refreshRoomReadyTimeout(current.RoomID)
	}
	return result
}
