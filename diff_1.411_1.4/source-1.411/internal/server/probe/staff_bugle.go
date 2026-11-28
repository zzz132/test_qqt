package probe

import (
	"strings"
)

// staffBugleCommandPrefix is the in-game front-end command for the 巡查专用喇叭:
// the official desk's administrator loudspeaker used to announce events and
// notices, never idle chatter. It deliberately bypasses the shop 小喇叭 path —
// players buy and consume that item per use, while the staff channel is free
// and never touches an inventory.
const (
	staffBugleCommandPrefix = "/喇叭"
	staffBugleCommandAlias  = "/公告"
)

// staffBugleMaxRunes caps the operator text so the prefixed line stays inside
// the native chat widget's message window. Notices are meant to be short.
const staffBugleMaxRunes = 200

// staffBugleRequest is one parsed "/喇叭" line.
type staffBugleRequest struct {
	Content string
}

// parseStaffBugleCommand recognizes "/喇叭 <内容>" and its "/公告" alias. Only
// the surrounding whitespace is trimmed — inner spacing is the operator's.
func parseStaffBugleCommand(content string) (staffBugleRequest, bool) {
	trimmed := strings.TrimSpace(content)
	rest, ok := strings.CutPrefix(trimmed, staffBugleCommandPrefix)
	if !ok {
		rest, ok = strings.CutPrefix(trimmed, staffBugleCommandAlias)
	}
	if !ok {
		return staffBugleRequest{}, false
	}
	text := strings.TrimSpace(rest)
	if text == "" {
		return staffBugleRequest{}, false
	}
	runes := []rune(text)
	if len(runes) > staffBugleMaxRunes {
		runes = runes[:staffBugleMaxRunes]
	}
	return staffBugleRequest{Content: string(runes)}, true
}

// runStaffBugleCommand publishes one staff loudspeaker line under the
// operator's own name. It rides the same two channels as the other staff
// announcements: the lobby section line carries the operator's identity so the
// client paints the genuine "[网管]名字说:" ladder, the room line is the
// unstyled equivalent, and the bugle renderer also reaches the in-match
// marquee. No item is consumed and the text never enters ordinary chat.
func (server *Server) runStaffBugleCommand(request staffBugleRequest, session *connectionSession) (string, error) {
	server.broadcastStaffNotice(request.Content, session, true)
	return "巡查喇叭已发送给全体在线玩家（大厅、房间与对局跑马灯）。", nil
}
