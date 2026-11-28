package probe

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
)

// staffMuteCommandPrefix / staffUnmuteCommandPrefix are the in-game front-end
// commands an official staff member types into section chat to mute a
// "辱骂、刷屏" player or to release a running mute. The client build ships the
// native request (QQTSection.dll 0x100285F0 builds command 0x5A6 with the
// action field 1) but no reachable menu for it, so the operator path here is
// the front-end command, exactly like /解散房间. Both are staff-only: a
// non-staff sender is silently rejected and the text never reaches the
// broadcast fan-out.
const (
	staffMuteCommandPrefix   = "/禁言"
	staffUnmuteCommandPrefix = "/解禁"
)

// staffMutePermanentKeywords spell the native permanent variant, whose client
// wording is "用户[%u]因不良言行被%s永久禁言!".
var staffMutePermanentKeywords = map[string]bool{
	"永久": true, "永久禁言": true, "permanent": true, "forever": true,
}

// staffMuteRequest is one parsed "/禁言" command.
type staffMuteRequest struct {
	TargetUIN uint32
	// Hours is the requested duration; 0 releases an existing mute. It stays
	// at -1 when the operator's duration token was unusable, which the caller
	// answers with a usage reply instead of letting the line leak into public
	// chat. MutePermanentHours means "永久".
	Hours  int
	Reason string
}

// StaffMuteLift reports whether the request releases a running mute.
func (request staffMuteRequest) Lift() bool { return request.Hours == 0 }

// parseStaffMuteCommand recognizes "/禁言 <UIN> [时长] [原因]". The prefix and
// the UIN decide whether the line is this command at all — an unparsable
// duration still reports ok so the operator gets a usage reply; tolerating the
// missing separator ("/禁言1000001 2 刷屏") mirrors parseStaffDissolveRoomCommand.
func parseStaffMuteCommand(content string) (staffMuteRequest, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(content), staffMuteCommandPrefix)
	if !ok {
		return staffMuteRequest{}, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return staffMuteRequest{}, false
	}
	value, err := strconv.ParseUint(fields[0], 10, 32)
	if err != nil || value == 0 {
		return staffMuteRequest{}, false
	}
	request := staffMuteRequest{TargetUIN: uint32(value), Hours: game.MuteDefaultHours}
	if len(fields) < 2 {
		return request, true
	}
	request.Hours = parseStaffMuteDuration(fields[1])
	request.Reason = strings.Join(fields[2:], " ")
	return request, true
}

// parseStaffMuteDuration converts one duration token, returning -1 when it is
// outside the rules ("老规则是最多 12 小时不能发言"). Zero is accepted because it
// is the native "对用户[%u]的禁言已解除" semantics.
func parseStaffMuteDuration(token string) int {
	if staffMutePermanentKeywords[strings.ToLower(token)] {
		return game.MutePermanentHours
	}
	hours, err := strconv.Atoi(token)
	if err != nil || hours < 0 || hours > game.MuteMaximumHours {
		return -1
	}
	return hours
}

// parseStaffUnmuteCommand recognizes "/解禁 <UIN>".
func parseStaffUnmuteCommand(content string) (uint32, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(content), staffUnmuteCommandPrefix)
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

// staffMuteRoleName mirrors QQTSection's own role ladder for the announcement
// body: the net-admin bit reads 网管 and every other staff role falls back to
// 巡查员.
func staffMuteRoleName(identity uint32) string {
	if identity&uint32(game.IdentityNetAdmin) != 0 {
		return "网管"
	}
	return "巡查员"
}

// staffMuteNicknamePrefix is the plain-text title both staff announcement
// channels carry. The in-room system line has always needed it; the lobby /
// marquee line needs it too now that it rides the 0x4000 bugle bit, because
// that renderer draws the text verbatim instead of painting the coloured
// "[网管]"/"[巡查]" prefix from the notification identity bits.
func staffMuteNicknamePrefix(identity uint32) string {
	if identity&uint32(game.IdentityNetAdmin) != 0 {
		return "[网管]"
	}
	return "[巡查]"
}

// staffMuteOutcome is what ApplyStaffMute committed to the target account.
type staffMuteOutcome struct {
	UIN       uint32
	Nickname  string
	Hours     int
	Permanent bool
	Lifted    bool
}

// staffMuteAnnouncementText renders the native wording for one outcome, e.g.
// "用户[102469439]因不良言行被网管禁言2小时!".
func staffMuteAnnouncementText(outcome staffMuteOutcome, roleName string) string {
	switch {
	case outcome.Lifted:
		return fmt.Sprintf("对用户[%d]的禁言已解除", outcome.UIN)
	case outcome.Permanent:
		return fmt.Sprintf("用户[%d]因不良言行被%s永久禁言!", outcome.UIN, roleName)
	default:
		return fmt.Sprintf("用户[%d]因不良言行被%s禁言%d小时!", outcome.UIN, roleName, outcome.Hours)
	}
}

// staffMutePrivateNoticeText builds the private 小喇叭 / 跑马灯 line a muted
// player receives: "您因不良言行被禁言，<X> 小时内无法发言。" for a timed mute, or
// the permanent variant. X is the full mute duration, so the prompt reads "<X>
// 小时" exactly as long as the mute lasts (see notifyMutedTarget, which delivers
// it the instant the mute is applied).
func staffMutePrivateNoticeText(outcome staffMuteOutcome) string {
	if outcome.Permanent {
		return "您因不良言行已被永久禁言，无法发言。"
	}
	return fmt.Sprintf("您因不良言行被禁言，%s内无法发言。", staffMuteDurationLabel(outcome.Hours))
}

// staffMuteDurationLabel renders a mute duration in hours as the "X 小时" wording
// the private notice uses.
func staffMuteDurationLabel(hours int) string {
	if hours >= game.MutePermanentHours {
		return "永久"
	}
	return fmt.Sprintf("%d 小时", hours)
}

// ApplyStaffMute writes the chat mute into the target account and reports the
// committed outcome. hours <= 0 releases a running mute; a duration at or above
// MutePermanentHours stores the permanent sentinel. The account lock inside
// UpdateProfile keeps the write serialized with settlement, purchases and the
// GM web panel, so a mute can never be lost to a concurrent save.
func (server *Server) ApplyStaffMute(targetUIN uint32, hours int, reason string) (staffMuteOutcome, error) {
	if targetUIN == 0 {
		return staffMuteOutcome{}, fmt.Errorf("禁言需要一个目标 UIN")
	}
	players, err := server.players()
	if err != nil {
		return staffMuteOutcome{}, err
	}
	now := time.Now()
	profile, err := players.UpdateProfile(context.Background(), targetUIN, func(profile *game.PlayerProfile) error {
		if hours <= 0 {
			profile.MutedUntil = 0
			profile.MutedReason = ""
			return nil
		}
		if hours >= game.MutePermanentHours {
			profile.MutedUntil = game.MutedUntilForever
		} else {
			profile.MutedUntil = now.Add(time.Duration(hours) * time.Hour).Unix()
		}
		profile.MutedReason = reason
		return nil
	})
	if err != nil {
		return staffMuteOutcome{}, err
	}
	return staffMuteOutcome{
		UIN: targetUIN, Nickname: profile.Nickname, Hours: hours,
		Permanent: hours >= game.MutePermanentHours, Lifted: hours <= 0,
	}, nil
}

// staffAnnouncementSpeaker builds the lobby section line exactly the way the
// operator's own chat is built (compare the section-chat path in
// chat_dispatch.go): the BARE nickname plus the speaker's own Identity and
// profile decoration. QQTSection then paints its native coloured
// "[网管]名字说:" / "[巡查]名字说:" title — the "[巡查 %u]%s" ladder, minus the
// 工号 that the shipped client patch strips — together with the speaker's
// identity marker, on the operator's own echo and on every other client alike.
//
// Two traps strip that marker and both must be avoided:
//   - baking "[巡查]" into the nickname makes the client paint its own title in
//     ADDITION to the baked copy (two titles);
//   - leaving Identity 0 (or non-staff) suppresses the native title ladder
//     outright, which is what left the announcement looking like plain text.
func staffAnnouncementSpeaker(operator *connectionSession, content string) game.SectionChatNotification {
	return game.SectionChatNotification{
		Nickname:  operator.Profile.Nickname,
		Content:   content,
		UIN:       operator.UIN,
		Identity:  operator.Profile.Identity,
		Point:     operator.Profile.GameInfo.Point,
		KinFlagID: game.KinFlagIDForWire(operator.Profile.KinIndex, operator.Profile.KinFlagID),
	}
}

// broadcastStaffNotice publishes one moderator announcement on both chat
// channels of every online player. The room line is the unstyled 0x0093 system
// row; the lobby line mirrors the operator's own section chat.
//
// asBugle selects how the lobby line renders:
//   - true  → the 0x4000 bugle bit rides along, so QQTSection paints the line as
//     the scrolling 小喇叭 / 对局跑马灯. That renderer draws the text verbatim and
//     never builds the native title ladder, so the title is baked into the
//     nickname here — this is what the "/喇叭" announcement command wants.
//   - false → the ordinary 综合 chat entry: a bare nickname plus the operator's
//     own staff Identity, so the client paints its native coloured title and
//     identity marker (see staffAnnouncementSpeaker). 禁言 / 拉黑 use this so
//     they land next to ordinary 综合 lines rather than as a marquee.
//
// A nil operator (GM web panel) degrades to the anonymous raw system line.
func (server *Server) broadcastStaffNotice(content string, operator *connectionSession, asBugle bool) {
	hasOperator := operator != nil && operator.Profile.Nickname != ""
	roomText := content
	if hasOperator {
		roomText = staffMuteNicknamePrefix(operator.Profile.Identity) + operator.Profile.Nickname + "说: " + content
	}
	for _, session := range server.uniqueLiveSessions() {
		roomLine := game.RoomChatNotification{
			SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
			DestinationPlayerID: recipientPlayerID(session),
			Content:             roomText,
		}
		server.sendChatNotifications([]*connectionSession{session}, "qqt_staff_mute_room_line", func(recipient []byte) ([]byte, error) {
			return game.BuildLocalRoomChatNotification(recipient, roomLine)
		})
		server.sendChatNotifications([]*connectionSession{session}, "qqt_staff_mute_lobby_line", func(recipient []byte) ([]byte, error) {
			if !hasOperator {
				return game.BuildLocalRawSectionChatNotification(recipient, content)
			}
			if !asBugle {
				return game.BuildLocalSectionChatNotification(recipient, staffAnnouncementSpeaker(operator, content))
			}
			// 0x4000 flips the consumer onto the bugle/marquee renderer, which
			// draws the text verbatim and never builds the native ladder, so the
			// title has to live in the nickname here.
			return game.BuildLocalSectionChatNotification(recipient, game.SectionChatNotification{
				Nickname: staffMuteNicknamePrefix(operator.Profile.Identity) + operator.Profile.Nickname,
				Content:  content,
				UIN:      operator.UIN,
				Identity: operator.Profile.Identity | game.SectionChatSmallBugleIdentity,
			})
		})
	}
}

// runStaffMuteCommand executes a parsed "/禁言" line: it commits the mute, then
// publishes the native announcement in the operator's own name. It returns the
// private reply for the operator and the error the caller logs.
func (server *Server) runStaffMuteCommand(request staffMuteRequest, session *connectionSession) (string, error) {
	if request.Hours < 0 {
		err := fmt.Errorf("禁言时长无效（0-%d 小时，或 永久）", game.MuteMaximumHours)
		return fmt.Sprintf("禁言失败：%v。用法：%s <UIN> [小时|永久] [原因]",
			err, staffMuteCommandPrefix), err
	}
	// A lower-rank staff member may not moderate a higher-rank one: a 巡查
	// cannot 禁言 a 网管. The store read failing means the target is ordinary,
	// which never outranks the operator, so the action proceeds.
	if targetIdentity, terr := server.staffTargetIdentity(request.TargetUIN); terr == nil && !staffMayActOn(session.Profile.Identity, targetIdentity) {
		notice := fmt.Sprintf("无权对同级或更高级别的管理员[%d]执行禁言。", request.TargetUIN)
		return notice, fmt.Errorf("mute target outranks operator")
	}
	outcome, err := server.ApplyStaffMute(request.TargetUIN, request.Hours, request.Reason)
	if err != nil {
		return fmt.Sprintf("禁言失败：%v", err), err
	}
	server.broadcastStaffNotice(
		staffMuteAnnouncementText(outcome, staffMuteRoleName(session.Profile.Identity)),
		session, false,
	)
	// Push the private 小喇叭 / 跑马灯 notice to the muted player immediately,
	// so an idle target (one who has not yet tried to speak) still learns they
	// were muted and for how long. The live chat gate (rejectMutedChat) covers
	// the later "tried to speak" case. The notice rides a single connection, so
	// only the muted account ever sees it.
	if !outcome.Lifted {
		server.notifyMutedTarget(outcome)
	}
	switch {
	case outcome.Lifted:
		return fmt.Sprintf("已解除用户[%d]的禁言。", outcome.UIN), nil
	case outcome.Permanent:
		return fmt.Sprintf("已永久禁言用户[%d]，公告已发布。", outcome.UIN), nil
	default:
		return fmt.Sprintf("已禁言用户[%d] %d 小时，公告已发布。", outcome.UIN, outcome.Hours), nil
	}
}

// staffMuteStatus is the live mute view the chat gate needs.
type staffMuteStatus struct {
	Active    bool
	Permanent bool
	Remaining string
}

// muteStatusForSession answers from the player store rather than the in-memory
// session profile. A staff mute is committed while the target is online and the
// session copy is only refreshed by a login, inventory or progression round
// trip, so the store keeps the gate in lockstep with the announcement the
// opponent just read. The GM "卡级" gate reads the store for the same reason.
func (server *Server) muteStatusForSession(session *connectionSession) staffMuteStatus {
	if session == nil {
		return staffMuteStatus{}
	}
	profile := session.Profile
	if server.playerStore != nil {
		if uin := sessionWorldUIN(session); uin != 0 {
			if until, err := server.playerStore.LoadMuteUntil(context.Background(), uin); err == nil {
				profile.MutedUntil = until
			}
		}
	}
	now := time.Now()
	if !profile.MuteActive(now) {
		return staffMuteStatus{}
	}
	return staffMuteStatus{
		Active: true, Permanent: profile.MutePermanent(),
		Remaining: profile.MuteRemainingLabel(now),
	}
}

// rejectMutedChat drops a chat line from a muted account and privately explains
// why. The client is left without a request result, exactly like the other chat
// rejections, so nothing is echoed to the section or the room.
func (server *Server) rejectMutedChat(session *connectionSession, connectionID string, command uint16, status staffMuteStatus) protocolMessageResult {
	notice := "您因不良言行已被永久禁言，无法发言。"
	if !status.Permanent {
		notice = fmt.Sprintf("您因不良言行被禁言，%s内无法发言。", status.Remaining)
	}
	uin := sessionWorldUIN(session)
	return protocolMessageResult{
		handled: true,
		postResponse: func() {
			server.log(logEvent{
				Level: "warn", Event: "chat_muted_rejected", ConnectionID: connectionID,
				AccountID: fmt.Sprint(uin), MessageID: fmt.Sprintf("0x%04X", command),
				Result: "muted", ErrorContext: status.Remaining,
			})
			server.staffPrivateNotice(session, notice)
			if session.RoomID != 0 {
				// In a room the lobby chat panel is hidden, so the operator
				// sees the reason on the room system line instead.
				line := game.RoomChatNotification{
					SourcePlayerID:      game.RoomChatSystemSourcePlayerID,
					DestinationPlayerID: recipientPlayerID(session),
					Content:             notice,
				}
				server.sendChatNotifications([]*connectionSession{session}, "qqt_staff_mute_notice_room", func(recipient []byte) ([]byte, error) {
					return game.BuildLocalRoomChatNotification(recipient, line)
				})
			}
		},
	}
}

// staffPrivateNotice writes one raw section-chat line to a single connection —
// the staff reply channel that renders verbatim, without a sender "说:" prefix.
func (server *Server) staffPrivateNotice(session *connectionSession, text string) {
	if session == nil {
		return
	}
	template := session.packetTemplate()
	if len(template) == 0 {
		return
	}
	if packet, err := game.BuildLocalRawSectionChatNotification(template, text); err == nil {
		server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_staff_mute_notice")
	}
}

// notifyMutedTarget delivers the private 小喇叭 / 跑马灯 notice to the muted
// player the moment the mute is committed, while the operator's connection is
// still handling the command. An idle target — one who has not sent a chat line
// since the mute — would otherwise never learn they were muted; the live chat
// gate (rejectMutedChat) only explains the mute when the player actually tries to
// speak. The notice is written to the target's single live connection, so no one
// else (the operator, bystanders, or other rooms) ever receives it.
func (server *Server) notifyMutedTarget(outcome staffMuteOutcome) {
	if outcome.Lifted {
		return
	}
	for _, session := range server.uniqueLiveSessions() {
		if sessionWorldUIN(session) == outcome.UIN {
			server.staffPrivateNotice(session, staffMutePrivateNoticeText(outcome))
			return
		}
	}
}
