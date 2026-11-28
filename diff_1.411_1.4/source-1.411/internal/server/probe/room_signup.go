package probe

import (
	"fmt"
	"strconv"
	"strings"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func isRoomSignupCommand(content string) bool {
	command, recognized := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return recognized && len(args) > 0 && args[0] == "room-signup"
}

func (server *Server) roomSignupSnapshot(roomID uint16) roomstate.Snapshot {
	if roomID != 0 {
		if state, ok := server.worldState().Room(roomID); ok {
			return state.Snapshot()
		}
	}
	return roomstate.Snapshot{}
}

// Commands are already on the room actor and hold only the actor's session
// lock. Authentication/membership are resolved again by World, never from args.
func (server *Server) handleRoomSignupCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_room_signup"}
	if session == nil || session.UIN == 0 || session.auxiliary || !inRoom || session.RoomID == 0 {
		return result
	}
	before := server.roomSignupSnapshot(session.RoomID)
	if before.RoomID == 0 {
		return result
	}
	message := ""
	if len(args) == 2 && args[1] == "sync" {
		// The matching UI checks room_signup_ready() before opting in.
		session.roomSignupReady.Store(true)
	} else if !session.roomSignupReady.Load() {
		return result
	} else if len(args) != 5 {
		message = "报名请求无效，请重新打开报名面板。"
	} else {
		roomID, roomErr := strconv.ParseUint(args[2], 10, 16)
		instance, instanceErr := strconv.ParseUint(args[3], 10, 64)
		epoch, epochErr := strconv.ParseUint(args[4], 10, 64)
		if roomErr != nil || instanceErr != nil || epochErr != nil || uint16(roomID) != session.RoomID {
			message = "房间已经变化，请查看当前房间后再操作。"
		} else if server.contestPlanForRoom(session.RoomID) != nil {
			message = "单人挑战赛事使用原有流程，不开放本局多人报名。"
		} else {
			_, err := server.worldState().ChangeRoomSignup(sessionWorldUIN(session), instance, epoch, args[1])
			if err != nil {
				message = err.Error()
			}
		}
	}
	current := server.roomSignupSnapshot(session.RoomID)
	uin := session.UIN
	result.postResponse = func() {
		server.sendRoomSignupState(session, uin, current)
		if message != "" {
			server.sendChatNotifications([]*connectionSession{session}, "qqt_room_signup_rejected", func(template []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_ROOM_SIGNUP|%d|ERROR|%d|%d|%d|%s",
					uin, current.RoomID, current.Signup.Instance, current.Signup.Epoch, eventText(message)))
			})
		}
	}
	return result
}

func signupBit(value bool) byte {
	if value {
		return 1
	}
	return 0
}

// A single bounded ASCII record avoids partially installed multi-packet lists.
// Names come from the native seat roster; player IDs in this record determine
// which actual seat is eligible, so a stale name/seat cannot grant enrollment.
func roomSignupRecord(uin uint32, playerID uint16, snapshot roomstate.Snapshot) string {
	rows := make([]string, 0, len(snapshot.Members))
	for _, member := range snapshot.Members {
		rows = append(rows, fmt.Sprintf("%d,%d,%d,%d,%d,%d", member.PlayerID, member.SeatID, member.TeamID,
			member.RoleID, signupBit(member.Ready), signupBit(snapshot.Signup.Contains(member.PlayerID))))
	}
	return fmt.Sprintf("QQT_ROOM_SIGNUP|%d|STATE|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%s|%s",
		uin, snapshot.RoomID, snapshot.Signup.Instance, snapshot.Signup.Epoch, snapshot.Revision,
		snapshot.Signup.Phase, snapshot.OwnerID, playerID, snapshot.Settings.Map.MapID, snapshot.Settings.GameType,
		signupBit(snapshot.Properties.UsesFreeRule()), signupBit(snapshot.Settings.RandomTeams), snapshot.Capacity(),
		snapshot.Signup.Reason, strings.Join(rows, ";"))
}

func (server *Server) sendRoomSignupState(session *connectionSession, uin uint32, snapshot roomstate.Snapshot) {
	if session == nil || uin == 0 || snapshot.RoomID == 0 || !session.roomSignupReady.Load() {
		return
	}
	message := roomSignupRecord(uin, session.routingPlayerID(), snapshot)
	server.sendChatNotifications([]*connectionSession{session}, "qqt_room_signup_state", func(template []byte) ([]byte, error) {
		return game.BuildLocalRawSectionChatNotification(template, message)
	})
}

// Runs after each room actor command releases the session lock. This includes
// native map/type/free-rule changes, join/leave, reconnect departure, timeout,
// match start and settlement. No parallel timer or second state writer is used.
func (server *Server) publishRoomSignupChange(roomID uint16, before roomstate.Snapshot) {
	after := server.roomSignupSnapshot(roomID)
	if after.RoomID == 0 || (before.Signup.Instance == after.Signup.Instance && before.Revision == after.Revision) {
		return
	}
	server.publishAdventureDifficultyState(after)
	if before.Phase != roomstate.PhasePreparing && after.Phase == roomstate.PhasePreparing {
		server.publishRoomTeamColors(after, nil, "qqt_room_team_restore")
	}
	if before.Signup.Phase == roomstate.SignupDisabled && after.Signup.Phase == roomstate.SignupDisabled && before.Settings.AdventureDifficulty == after.Settings.AdventureDifficulty {
		return
	}
	// Resetting ready in authoritative state must also reset the retail UI.
	for _, member := range after.Members {
		changed := false
		for _, previous := range before.Members {
			if previous.PlayerID == member.PlayerID && previous.Ready != member.Ready {
				changed = true
				break
			}
		}
		if !changed {
			continue
		}
		live := server.liveRoomSessionForPlayer(roomID, member.PlayerID)
		if live == nil {
			continue
		}
		notification := game.ReadyStateNotification{PlayerUIN: live.liveUIN.Load(), PlayerID: member.PlayerID, Ready: member.Ready}
		server.broadcastRoomNotification(roomID, 0, "qqt_room_signup_ready", func(template []byte) ([]byte, error) {
			return game.BuildLocalReadyStateNotification(template, roomID, notification)
		})
	}
	server.liveMu.RLock()
	recipients := make([]*connectionSession, 0, len(after.Members))
	for _, session := range server.liveSessions {
		if session.liveRoomID.Load() == uint32(roomID) && session.liveUIN.Load() != 0 && session.roomSignupReady.Load() {
			recipients = append(recipients, session)
		}
	}
	server.liveMu.RUnlock()
	for _, recipient := range recipients {
		server.sendRoomSignupState(recipient, recipient.liveUIN.Load(), after)
	}
	if before.Signup.Epoch != after.Signup.Epoch || before.Signup.Phase != after.Signup.Phase {
		message := "本局报名已结束，名单和准备状态已清空；请房主确认配置后重新开放。"
		if after.Signup.Phase == roomstate.SignupOpen {
			message = "本局报名已开放：请从房间新功能进入报名面板，确认规则并报名。旧客户端需更新后参加。"
		} else if after.Signup.Phase == roomstate.SignupFrozen {
			return // Do not emit a room-only message after GAME_BEGIN.
		}
		server.broadcastRoomNotification(roomID, 0, "qqt_room_signup_lifecycle", func(template []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, Content: message})
		})
	}
}
