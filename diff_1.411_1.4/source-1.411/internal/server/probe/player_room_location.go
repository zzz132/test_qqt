package probe

import (
	"fmt"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/application"
)

func (server *Server) confirmedPlayerRoom(live *connectionSession) (application.MembershipSnapshot, roomstate.Snapshot, bool) {
	if live == nil || live.transportClosed.Load() || live.moderationKicked.Load() {
		return application.MembershipSnapshot{}, roomstate.Snapshot{}, false
	}
	uin := live.liveUIN.Load()
	membership, room, valid := server.worldState().PlayerRoom(uin)
	if !valid || membership.PlayerID != live.routingPlayerID() || live.liveUIN.Load() != uin {
		return application.MembershipSnapshot{}, roomstate.Snapshot{}, false
	}
	return membership, room, true
}

// Patrol can locate an account after its displayed room number changed.
// This reads authoritative state and never resets a room or promotes a role.
func (server *Server) patrolLocatePlayer(actor *connectionSession, args []string) string {
	if actor == nil || actor.UIN == 0 {
		return "请先登录。"
	}
	if _, err := server.patrolWatchAuthority(actor.UIN); err != nil {
		return err.Error()
	}
	if len(args) != 3 {
		return "用法：/qqt patrol locate <账号>"
	}
	target, err := featureUint(args[2], 32)
	if err != nil || target == 0 {
		return "目标账号无效。"
	}
	live := server.primarySessionForUIN(target)
	event := logEvent{Level: "info", Event: "patrol_player_location", AccountID: fmt.Sprint(actor.UIN), TargetAccountID: fmt.Sprint(target), Result: "offline"}
	message := fmt.Sprintf("账号%d当前未在线。", target)
	if live != nil {
		event.SessionRoomID = roomIDPointer(uint16(live.liveRoomID.Load()))
		if membership, room, valid := server.confirmedPlayerRoom(live); valid {
			event.RoomID, event.GameID, event.Result = fmt.Sprint(membership.RoomID), room.ActiveGameID, "confirmed_room"
			phase := "准备中"
			if room.Phase == roomstate.PhaseInMatch {
				phase = "对局中"
			} else if room.Phase == roomstate.PhaseSettling {
				phase = "结算中"
			}
			message = fmt.Sprintf("账号%d当前在%d区[%03d]号房，%s，%d人，对局ID%d。", target, membership.SectionID, membership.RoomID, phase, len(room.Members), room.ActiveGameID)
		} else if live.liveRoomID.Load() != 0 {
			event.Result = "room_state_mismatch"
			message = fmt.Sprintf("账号%d房间状态不一致：连接记录[%03d]，服务端未确认房间成员；请核对重连记录。", target, live.liveRoomID.Load())
		} else {
			event.Result = "lobby"
			message = fmt.Sprintf("账号%d当前在大厅。", target)
		}
	}
	server.log(event)
	return message
}

func roomIDPointer(value uint16) *uint16 { return &value }
