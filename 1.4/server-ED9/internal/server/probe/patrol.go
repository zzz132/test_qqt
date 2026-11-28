package probe

import (
	"context"
	"fmt"
	"strings"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func (server *Server) patrolAuthority(uin uint32) (persistence.Authority, error) {
	if server.playerStore == nil {
		return persistence.AuthorityPlayer, fmt.Errorf("巡查服务暂不可用")
	}
	authority, err := server.playerStore.Authority(context.Background(), uin)
	if err != nil {
		return persistence.AuthorityPlayer, err
	}
	if !authority.CanPatrol() {
		return authority, fmt.Errorf("该账号没有巡查权限")
	}
	return authority, nil
}

// Watching is read-only. Stored official staff identities may subscribe even
// without a separate moderation grant; do not promote them to senior GM or
// reuse this authorization for warn/ban/dissolve commands.
func (server *Server) patrolWatchAuthority(uin uint32) (string, error) {
	if server.playerStore == nil {
		return "", fmt.Errorf("旁观服务暂不可用")
	}
	authority, err := server.playerStore.Authority(context.Background(), uin)
	if err != nil {
		return "", err
	}
	if authority.CanPatrol() {
		return string(authority), nil
	}
	identity, err := server.staffTargetIdentity(uin)
	if err != nil {
		return "", err
	}
	// 萌新守护神 receives the same read-only patrol subscription, but not the
	// warn/mute/ban ladder above. Its weekly role is authoritative in SQLite.
	if profile, loadErr := server.playerStore.Load(context.Background(), uin); loadErr == nil {
		if game.NewbieRole(profile.NewbieRole) == game.NewbieRoleGuardian {
			return "newbie_guardian", nil
		}
	}
	switch {
	case identity&uint32(game.IdentityNetAdmin) != 0:
		return "net_admin", nil
	case identity&uint32(game.IdentityPatrol) != 0:
		return "patrol", nil
	default:
		return "", fmt.Errorf("该账号没有旁观权限")
	}
}

func (server *Server) manualMuteMessage(uin uint32) (string, bool) {
	if server.playerStore == nil || uin == 0 {
		return "", false
	}
	state, err := server.playerStore.ManualModeration(context.Background(), uin)
	if err != nil || state.MutedUntil <= time.Now().Unix() {
		return "", false
	}
	return fmt.Sprintf("你已被巡查禁言，剩余约 %d 分钟。", (state.MutedUntil-time.Now().Unix()+59)/60), true
}

func (server *Server) mutedChatResult(session *connectionSession, packet []byte, inRoom bool, message string) protocolMessageResult {
	var response []byte
	var err error
	if inRoom {
		response, err = game.BuildLocalRoomChatResponse(packet, 1)
	} else {
		response, err = game.BuildLocalSectionChatResponse(packet, 1)
	}
	if err != nil {
		return protocolMessageResult{handled: true, result: "qqt_muted_chat_response_failed"}
	}
	uin := session.UIN
	return protocolMessageResult{handled: true, response: response, result: "qqt_chat_muted", postResponse: func() {
		server.sendUINNotification(uin, "qqt_chat_muted_notice", func(template []byte) ([]byte, error) {
			return game.BuildLocalSystemMessageNotification(template, message)
		})
	}}
}

func (server *Server) patrolWarn(actor *connectionSession, targetUIN uint32, reason string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	warnings, err := server.playerStore.RecordPatrolWarning(context.Background(), actor.UIN, targetUIN, authority, reason)
	if err != nil {
		return "警告执行失败：" + err.Error(), nil
	}
	message := fmt.Sprintf("[巡查]%s警告账号 %d：%s（累计 %d 次）", actor.Profile.Nickname, targetUIN, reason, warnings)
	return "警告已记录并送达。", func() { server.sendPatrolSystemMessage(targetUIN, message) }
}

func (server *Server) patrolMute(actor *connectionSession, targetUIN uint32, hours float64, reason string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	duration := time.Duration(hours * float64(time.Hour))
	until, err := server.playerStore.ApplyPatrolMute(context.Background(), actor.UIN, targetUIN, authority, duration, reason)
	if err != nil {
		return "禁言执行失败：" + err.Error(), nil
	}
	message := fmt.Sprintf("[巡查]%s已将你禁言至 %s：%s", actor.Profile.Nickname, time.Unix(until, 0).Format("2006-01-02 15:04"), reason)
	return "禁言已生效。", func() { server.sendPatrolSystemMessage(targetUIN, message) }
}

func (server *Server) patrolBan(actor *connectionSession, targetUIN uint32, days int, permanent bool, reason string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	duration := time.Duration(days) * 24 * time.Hour
	until, err := server.playerStore.ApplyPatrolBan(context.Background(), actor.UIN, targetUIN, authority, duration, permanent, reason)
	if err != nil {
		return "封禁执行失败：" + err.Error(), nil
	}
	untilText := "永久"
	if !permanent {
		untilText = time.Unix(until, 0).Format("2006-01-02 15:04")
	}
	message := fmt.Sprintf("[巡查]%s已封禁该账号（%s）：%s", actor.Profile.Nickname, untilText, reason)
	return "封禁已生效。", func() {
		server.sendPatrolSystemMessage(targetUIN, message)
		server.disconnectPatrolTarget(targetUIN)
	}
}

func (server *Server) sendPatrolSystemMessage(targetUIN uint32, message string) {
	server.sendUINNotification(targetUIN, "qqt_patrol_notice", func(template []byte) ([]byte, error) {
		return game.BuildLocalSystemMessageNotification(template, message)
	})
}

func (server *Server) disconnectPatrolTarget(targetUIN uint32) {
	server.liveMu.RLock()
	var targets []*connectionSession
	for _, live := range server.liveSessions {
		if live != nil && live.liveUIN.Load() == targetUIN {
			targets = append(targets, live)
		}
	}
	server.liveMu.RUnlock()
	for _, target := range targets {
		if target.connection != nil {
			_ = target.connection.Close()
		}
	}
}

func (server *Server) patrolKick(actor *connectionSession, roomID uint16, targetUIN uint32, reason string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	targetAuthority, err := server.playerStore.Authority(context.Background(), targetUIN)
	if err != nil || !authority.CanModerate(targetAuthority) {
		return "不能对同级或更高权限账号执行桌面踢人。", nil
	}
	state, ok := server.worldState().Room(roomID)
	if !ok || state.Snapshot().Phase != roomstate.PhasePreparing {
		return "只能在尚未开局的房间执行桌面踢人。", nil
	}
	target := server.liveSessionForUINInRoom(targetUIN, roomID)
	if target == nil {
		return "目标不在该房间。", nil
	}
	if err := server.playerStore.RecordPatrolAction(context.Background(), persistence.ModerationAction{
		ActorUIN: actor.UIN, ActorAuthority: string(authority), Action: "room_kick", TargetUIN: targetUIN, RoomID: roomID, Reason: reason,
	}); err != nil {
		return "踢人记录失败：" + err.Error(), nil
	}
	return "已执行桌面踢人。", func() { server.forcePatrolRoomDeparture(target, roomID, reason, false) }
}

func (server *Server) patrolDissolve(actor *connectionSession, roomID uint16, reason string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	state, ok := server.worldState().Room(roomID)
	if !ok || state.Snapshot().Phase == roomstate.PhasePreparing {
		return "只能强制解散正在进行或结算中的对局。", nil
	}
	if err := server.playerStore.RecordPatrolAction(context.Background(), persistence.ModerationAction{
		ActorUIN: actor.UIN, ActorAuthority: string(authority), Action: "room_dissolve", RoomID: roomID, Reason: reason,
	}); err != nil {
		return "解散记录失败：" + err.Error(), nil
	}
	name := actor.Profile.Nickname
	return "强制解散指令已执行。", func() { server.forcePatrolDissolve(roomID, name, reason) }
}

func (server *Server) patrolAnnouncement(actor *connectionSession, content string) (string, func()) {
	authority, err := server.patrolAuthority(actor.UIN)
	if err != nil {
		return err.Error(), nil
	}
	content = strings.TrimSpace(content)
	if content == "" || len([]rune(content)) > 160 {
		return "官方警示公告必须为1至160个字符。", nil
	}
	category, detail, found := strings.Cut(content, " ")
	allowed := map[string]string{
		"外挂": "外挂警示", "炸房": "炸房警示", "刷屏": "刷屏警示", "辱骂": "文明聊天", "广告": "广告警示", "防骗": "防骗提醒", "维护": "维护通知",
	}
	label, permitted := allowed[category]
	if !found || !permitted || strings.TrimSpace(detail) == "" {
		return "公告仅限官方警示；用法：announce <外挂|炸房|刷屏|辱骂|广告|防骗|维护> <内容>", nil
	}
	content = label + "：" + strings.TrimSpace(detail)
	if err := server.playerStore.RecordPatrolAction(context.Background(), persistence.ModerationAction{
		ActorUIN: actor.UIN, ActorAuthority: string(authority), Action: "official_announcement", Reason: content,
	}); err != nil {
		return "公告记录失败：" + err.Error(), nil
	}
	message := fmt.Sprintf("【巡查警示】%s（巡查员：%s）", content, actor.Profile.Nickname)
	return "官方警示公告已发送。", func() { server.broadcastGlobalNotification(message) }
}

func (server *Server) liveSessionForUINInRoom(uin uint32, roomID uint16) *connectionSession {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	for _, live := range server.liveSessions {
		if live != nil && live.liveUIN.Load() == uin && live.liveRoomID.Load() == uint32(roomID) {
			return live
		}
	}
	return nil
}

func (server *Server) forcePatrolRoomDeparture(target *connectionSession, roomID uint16, reason string, closeScene bool) {
	if target == nil || target.liveRoomID.Load() != uint32(roomID) {
		return
	}
	uin := target.liveUIN.Load()
	var ownerID, mapID uint16
	if state, ok := server.worldState().Room(roomID); ok {
		snapshot := state.Snapshot()
		ownerID = snapshot.OwnerID
		mapID = selectedRoomMapID(snapshot)
	}
	departure, err := server.worldState().LeaveRoom(uin, roomstate.LeaveKicked)
	if err != nil {
		return
	}
	if departure.NewOwnerID != 0 {
		ownerID = departure.NewOwnerID
	}
	target.publishLiveRoomID(0)
	target.applyOrEnqueueProjection(sessionProjection{kind: sessionProjectionLeaveRoom, roomID: roomID})
	message := "[巡查]你已被移出房间：" + reason
	server.sendPatrolSystemMessage(uin, message)
	template := target.packetTemplate()
	if len(template) != 0 {
		reasonID := uint16(0)
		if closeScene {
			reasonID = game.KickOffRoomReasonCloseGameScene
		}
		packet, err := game.BuildLocalKickOffRoomNotification(template, roomID, game.KickOffRoomNotification{ReasonID: reasonID, RoomID: roomID, PlayerUIN: uin})
		if err == nil {
			server.enqueueTCP(target.connection, target.connectionID, target.localAddress, target.remoteAddress, packet, "qqt_patrol_room_departure")
		}
	}
	server.broadcastRoomNotification(roomID, uin, "qqt_patrol_room_peer_leave", func(recipient []byte) ([]byte, error) {
		return game.BuildLocalLeaveRoomNotification(recipient, roomID, game.LeaveRoomNotification{
			PlayerID: departure.Member.PlayerID, NewRoomOwnerID: ownerID, MapID: mapID,
		})
	})
}

func (server *Server) forcePatrolDissolve(roomID uint16, inspectorName, reason string) {
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return
	}
	snapshot := state.Snapshot()
	message := fmt.Sprintf("[巡查]游戏巡查%s说：[%d]号房间被巡查员强制解散！原因：%s", inspectorName, roomID, reason)
	server.broadcastGlobalNotification(message)
	if snapshot.ActiveGameID != 0 {
		server.removeAdventureBattle(snapshot.ActiveGameID)
		server.removeCompetitiveBattle(snapshot.ActiveGameID)
	}
	server.liveMu.RLock()
	var members []*connectionSession
	var watchers []*connectionSession
	for _, live := range server.liveSessions {
		if live == nil {
			continue
		}
		if live.liveRoomID.Load() == uint32(roomID) {
			members = append(members, live)
		}
		if live.spectatingRoomID.Load() == uint32(roomID) {
			watchers = append(watchers, live)
		}
	}
	server.liveMu.RUnlock()
	server.worldState().DissolveRoom(roomID)
	for _, watcher := range watchers {
		watcher.spectatingRoomID.CompareAndSwap(uint32(roomID), 0)
		server.sendPatrolSystemMessage(watcher.liveUIN.Load(), fmt.Sprintf("[%d]号房间已解散，巡查旁观自动结束。", roomID))
	}
	for _, member := range members {
		uin := member.liveUIN.Load()
		member.publishLiveRoomID(0)
		member.applyOrEnqueueProjection(sessionProjection{kind: sessionProjectionLeaveRoom, roomID: roomID})
		server.sendPatrolSystemMessage(uin, "[巡查]对局已被强制解散："+reason)
		template := member.packetTemplate()
		if len(template) == 0 {
			continue
		}
		packet, err := game.BuildLocalKickOffRoomNotification(template, roomID, game.KickOffRoomNotification{
			ReasonID: game.KickOffRoomReasonCloseGameScene, RoomID: roomID, PlayerUIN: uin,
		})
		if err == nil {
			server.enqueueTCP(member.connection, member.connectionID, member.localAddress, member.remoteAddress, packet, "qqt_patrol_room_dissolved")
		}
	}
}
