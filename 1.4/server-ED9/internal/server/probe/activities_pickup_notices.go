package probe

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func activityPickupFailureMessage(err error) string {
	switch {
	case errors.Is(err, persistence.ErrAdventureCoinCap):
		return persistence.ErrAdventureCoinCap.Error()
	case errors.Is(err, errActivityPickupNotLanded):
		return errActivityPickupNotLanded.Error()
	case errors.Is(err, errActivityPickupPending):
		return errActivityPickupPending.Error()
	case errors.Is(err, errPetEggAlreadyCollected):
		return "本局已领取过一枚宠物蛋。"
	case errors.Is(err, errActivityPickupDestroyed):
		return "活动道具已被炸毁，无法拾取。"
	case errors.Is(err, activities.ErrPickupClaimed):
		return "活动道具已被领取或已不存在，无法拾取。"
	case errors.Is(err, activities.ErrInvalid):
		return "当前状态无法拾取活动道具，请确认仍在本局且角色可以行动。"
	case errors.Is(err, activities.ErrClosed), errors.Is(err, activities.ErrNotFound):
		return "活动已结束或拾取功能已关闭，无法拾取。"
	case errors.Is(err, activities.ErrRevisionConflict), errors.Is(err, activities.ErrRequestConflict):
		return "活动道具信息已更新，请稍后重试。"
	default:
		// Storage/transport diagnostics belong in logs, not player chat.
		return "活动道具暂时无法入账，请稍后重试。"
	}
}

func (server *Server) notifyActivityPickupFailure(session *connectionSession, err error, at time.Time, diagnostic string) {
	// Daily caps already use the established all-room warning. Other failures
	// are private to the collector and must not flood the room every collision.
	if session == nil || err == nil || errors.Is(err, activities.ErrDailyLimit) {
		return
	}
	r := server.activityRound(session.CurrentGameID)
	server.notifyActivityPickupFailureInRound(session, r, err, at, diagnostic)
}

// A confirmation may arrive on the arbitrator's connection. Read only atomic
// collector bindings; never borrow another connection's dispatcher-owned fields.
func (server *Server) notifyActivityPickupFailureInRound(session *connectionSession, r *activityRound, err error, at time.Time, diagnostic string) {
	if session == nil || r == nil || err == nil || errors.Is(err, activities.ErrDailyLimit) {
		return
	}
	uin := session.liveUIN.Load()
	if session.liveRoomID.Load() != uint32(r.roomID) || r.humans[session.routingPlayerID()] != uin || uin == 0 {
		return
	}
	if !r.pickupFailures.allow(strconv.FormatUint(uint64(uin), 10), at) {
		return
	}
	server.log(logEvent{Level: "warn", Event: "activity_pickup_rejected", AccountID: fmt.Sprint(uin), RoomID: fmt.Sprint(r.roomID), GameID: r.matchID, ErrorContext: fmt.Sprintf("%s %s", err.Error(), diagnostic)})
	message := activityPickupFailureMessage(err)
	server.sendChatNotifications([]*connectionSession{session}, "qqt_activity_pickup_rejected", func(template []byte) ([]byte, error) {
		return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{
			SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
			DestinationPlayerID: session.routingPlayerID(), Content: message,
		})
	})
}

func (server *Server) notifyActivityNativeCap(r *activityRound, uin uint32, nickname, kind string, at time.Time) {
	if !r.capNotices.allow(fmt.Sprintf("%d:%s", uin, kind), at) {
		return
	}
	message := fmt.Sprintf("玩家%s：%s已达到今日获取上限，无法拾取。", nickname, kind)
	for _, peer := range server.activityMembers(r) {
		server.sendChatNotifications([]*connectionSession{peer}, "qqt_pickup_daily_cap", func(template []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(template, game.RoomChatNotification{SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: peer.routingPlayerID(), Content: message})
		})
	}
}
