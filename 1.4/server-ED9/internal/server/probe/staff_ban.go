package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

// staffBanCommandPrefix / staffUnbanCommandPrefixes are the in-game front-end
// commands an official staff member types into section chat for the heavy
// penalty the official rules call 拉黑 / 服务器踢出: the player is thrown off the
// section and the account is blocked from logging back in for a limited time
// (the official example is 7 天). 永久封号 is deliberately unreachable here — the
// rules route it through a customer-service review. 网管 and 巡查 hold the
// power; ordinary players are silently rejected and the text never reaches the
// broadcast fan-out.
const (
	staffBanCommandPrefix   = "/拉黑"
	staffUnbanCommandPrefix = "/解除拉黑"
	staffUnbanCommandAlias  = "/解封"
)

// staffBanRequest is one parsed "/拉黑" command.
type staffBanRequest struct {
	TargetUIN uint32
	// Days is the requested block length; 0 releases a running block and -1
	// means the operator's duration token was unusable, which the caller
	// answers with a usage reply instead of letting the line leak into public
	// chat.
	Days   int
	Reason string
}

// Lift reports whether the request releases a running login block.
func (request staffBanRequest) Lift() bool { return request.Days == 0 }

// parseStaffBanCommand recognizes "/拉黑 <UIN> [天] [原因]". As with the other
// front-end commands the prefix plus the UIN decide whether the line is this
// command at all; an unparsable duration still reports ok so the operator gets
// a usage reply.
func parseStaffBanCommand(content string) (staffBanRequest, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(content), staffBanCommandPrefix)
	if !ok {
		return staffBanRequest{}, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return staffBanRequest{}, false
	}
	value, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil || value == 0 {
		return staffBanRequest{}, false
	}
	request := staffBanRequest{TargetUIN: uint32(value), Days: game.BanDefaultDays}
	if len(fields) < 2 {
		return request, true
	}
	request.Days = parseStaffBanDuration(fields[1])
	request.Reason = strings.Join(fields[2:], " ")
	return request, true
}

// parseStaffBanDuration converts one duration token, returning -1 when it is
// outside the accepted range. Zero is accepted because it is the native
// "对用户[%u]的禁止登陆已解除" semantics.
func parseStaffBanDuration(token string) int {
	days, err := strconv.Atoi(token)
	if err != nil || days < 0 || days > game.BanMaximumDays {
		return -1
	}
	return days
}

// parseStaffUnbanCommand recognizes "/解除拉黑 <UIN>" and its short alias
// "/解封 <UIN>".
func parseStaffUnbanCommand(content string) (uint32, bool) {
	trimmed := strings.TrimSpace(content)
	rest, ok := strings.CutPrefix(trimmed, staffUnbanCommandPrefix)
	if !ok {
		rest, ok = strings.CutPrefix(trimmed, staffUnbanCommandAlias)
	}
	if !ok {
		return 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return 0, false
	}
	value, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil || value == 0 {
		return 0, false
	}
	return uint32(value), true
}

// staffBanOutcome is what ApplyStaffBan committed to the target account.
type staffBanOutcome struct {
	UIN      uint32
	Nickname string
	Days     int
	Hours    int
	Lifted   bool
	// Kicked counts the live connections that were dropped by the block.
	Kicked int
}

// staffBanAnnouncementText renders the native wording for one outcome, e.g.
// "用户[1000001]因不良言行被网管禁止登陆小区168小时!". The native line counts
// hours, so the operator-facing days are converted back.
func staffBanAnnouncementText(outcome staffBanOutcome, roleName string) string {
	if outcome.Lifted {
		return fmt.Sprintf("对用户[%d]的禁止登陆已解除", outcome.UIN)
	}
	return fmt.Sprintf("用户[%d]因不良言行被%s禁止登陆小区%d小时!", outcome.UIN, roleName, outcome.Hours)
}

// ApplyStaffBan writes the login block into the target account and reports the
// committed outcome. days <= 0 releases a running block. The account lock
// inside UpdateProfile keeps the write serialized with settlement, purchases
// and the GM web panel.
func (server *Server) ApplyStaffBan(targetUIN uint32, days int, reason string) (staffBanOutcome, error) {
	if targetUIN == 0 {
		return staffBanOutcome{}, fmt.Errorf("拉黑需要一个目标 UIN")
	}
	players, err := server.players()
	if err != nil {
		return staffBanOutcome{}, err
	}
	now := time.Now()
	profile, err := players.UpdateProfile(context.Background(), targetUIN, func(profile *game.PlayerProfile) error {
		if days <= 0 {
			profile.BannedUntil = 0
			profile.BanReason = ""
			return nil
		}
		profile.BannedUntil = now.AddDate(0, 0, days).Unix()
		profile.BanReason = reason
		return nil
	})
	if err != nil {
		return staffBanOutcome{}, err
	}
	return staffBanOutcome{
		UIN: targetUIN, Nickname: profile.Nickname, Days: days, Hours: days * 24,
		Lifted: days <= 0,
	}, nil
}

// kickBannedPlayer throws every live connection of the account off the section
// and tells each one why first: the native line the official client shows when
// a moderator kicks a player is "您被游戏管理员踢出游戏，并限制%d小时内不能
// 登录游戏!" (QQTSection.dll 0x622FC), delivered as a bugle-bit raw section line
// so it is visible both in the lobby chat area and on the in-match marquee.
// Closing the socket afterwards lets the connection read loop run the normal
// departure cleanup, exactly like KickPlayerOffline.
func (server *Server) kickBannedPlayer(uin uint32, hours int) int {
	if uin == 0 {
		return 0
	}
	server.liveMu.RLock()
	targets := make([]*connectionSession, 0, 1)
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == uin {
			targets = append(targets, session)
		}
	}
	server.liveMu.RUnlock()
	if len(targets) == 0 {
		return 0
	}
	notice := fmt.Sprintf("您被游戏管理员踢出游戏，并限制%d小时内不能登录游戏!", hours)
	for _, target := range targets {
		server.staffPrivateNotice(target, notice)
	}
	for _, target := range targets {
		server.closeTCPAfterFlush(target.connection)
	}
	server.log(logEvent{
		Level: "info", Event: "staff_ban_kick", AccountID: fmt.Sprint(uin),
		Result: fmt.Sprintf("kicked_%d", len(targets)),
	})
	return len(targets)
}

// runStaffBanCommand executes a parsed "/拉黑" line: it commits the block,
// throws the target off the section, then publishes the native announcement in
// the operator's own name. It returns the private reply for the operator and
// the error the caller logs.
func (server *Server) runStaffBanCommand(request staffBanRequest, session *connectionSession) (string, error) {
	if request.Days < 0 {
		err := fmt.Errorf("拉黑时长无效（0-%d 天）", game.BanMaximumDays)
		return fmt.Sprintf("拉黑失败：%v。用法：%s <UIN> [天] [原因]", err, staffBanCommandPrefix), err
	}
	// A lower-rank staff member may not moderate a higher-rank one: a 巡查
	// cannot 拉黑 a 网管. A missing target reads as ordinary and never blocks.
	if targetIdentity, terr := server.staffTargetIdentity(request.TargetUIN); terr == nil && !staffMayActOn(session.Profile.Identity, targetIdentity) {
		notice := fmt.Sprintf("无权对同级或更高级别的管理员[%d]执行拉黑。", request.TargetUIN)
		return notice, fmt.Errorf("ban target outranks operator")
	}
	outcome, err := server.ApplyStaffBan(request.TargetUIN, request.Days, request.Reason)
	if err != nil {
		return fmt.Sprintf("拉黑失败：%v", err), err
	}
	if !outcome.Lifted {
		outcome.Kicked = server.kickBannedPlayer(outcome.UIN, outcome.Hours)
	}
	server.broadcastStaffNotice(
		staffBanAnnouncementText(outcome, staffMuteRoleName(session.Profile.Identity)),
		session, false,
	)
	if outcome.Lifted {
		return fmt.Sprintf("已解除对用户[%d]的禁止登陆。", outcome.UIN), nil
	}
	return fmt.Sprintf("已拉黑用户[%d] %d 天，已踢下线 %d 个连接，公告已发布。",
		outcome.UIN, outcome.Days, outcome.Kicked), nil
}

// rejectBannedLogin refuses the login of an account inside a running 拉黑
// window. The login response carries no field for a moderation refusal (the
// native client only ever learns about it through the kicked-player line), so
// the connection is simply closed — the same shape every other authentication
// failure takes — and the reason lands in the server log.
func (server *Server) rejectBannedLogin(connectionID string, uin uint32, profile game.PlayerProfile) bool {
	now := time.Now()
	if !profile.BanActive(now) {
		return false
	}
	remaining := profile.BanRemainingLabel(now)
	server.log(logEvent{
		Level: "warn", Event: "login_ban_rejected", ConnectionID: connectionID,
		AccountID: fmt.Sprint(uin), Result: "banned",
		ErrorContext: fmt.Sprintf("remaining %s; reason %s", remaining, profile.BanReason),
	})
	return true
}
