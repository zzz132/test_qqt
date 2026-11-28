package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

func TestParseStaffBanCommand(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		wantOK     bool
		wantUIN    uint32
		wantDays   int
		wantReason string
	}{
		{"default seven days", "/拉黑 1000001", true, 1_000_001, game.BanDefaultDays, ""},
		{"explicit days and reason", "/拉黑 1000001 3 挂机", true, 1_000_001, 3, "挂机"},
		{"release through zero", "/拉黑 1000001 0", true, 1_000_001, 0, ""},
		{"missing separator", "/拉黑1000001 7", true, 1_000_001, 7, ""},
		{"surrounding spaces", "  /拉黑 1000001 1  ", true, 1_000_001, 1, ""},
		{"over the ceiling", "/拉黑 1000001 60", true, 1_000_001, -1, ""},
		{"non numeric days", "/拉黑 1000001 soon", true, 1_000_001, -1, ""},
		{"missing target", "/拉黑", false, 0, 0, ""},
		{"non numeric target", "/拉黑 abc 7", false, 0, 0, ""},
		{"wrong prefix", "/ban 1000001", false, 0, 0, ""},
		{"empty", "", false, 0, 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request, ok := parseStaffBanCommand(c.content)
			if ok != c.wantOK {
				t.Fatalf("parseStaffBanCommand(%q) ok = %t, want %t", c.content, ok, c.wantOK)
			}
			if !ok {
				return
			}
			if request.TargetUIN != c.wantUIN || request.Days != c.wantDays || request.Reason != c.wantReason {
				t.Fatalf("parseStaffBanCommand(%q) = %+v, want uin %d days %d reason %q",
					c.content, request, c.wantUIN, c.wantDays, c.wantReason)
			}
		})
	}
}

func TestParseStaffUnbanCommand(t *testing.T) {
	for _, content := range []string{"/解除拉黑 1000001", "/解封 1000001", "/解封1000001"} {
		uin, ok := parseStaffUnbanCommand(content)
		if !ok || uin != 1_000_001 {
			t.Fatalf("parseStaffUnbanCommand(%q) = (%d, %t), want (1000001, true)", content, uin, ok)
		}
	}
	if _, ok := parseStaffUnbanCommand("/解除拉黑"); ok {
		t.Fatal("bare /解除拉黑 must not parse")
	}
	if _, ok := parseStaffUnbanCommand("/拉黑 1000001"); ok {
		t.Fatal("/拉黑 must not parse as the unban command")
	}
}

// TestStaffBanAnnouncementTextMatchesClientFormats locks the native wordings:
// "用户[%u]因不良言行被%s禁止登陆小区%d小时!" for the block (the native line
// counts hours, so seven operator-facing days read as 168) and
// "对用户[%u]的禁止登陆已解除" for the release.
func TestStaffBanAnnouncementTextMatchesClientFormats(t *testing.T) {
	if got := staffBanAnnouncementText(staffBanOutcome{UIN: 1_000_001, Days: 7, Hours: 168}, "网管"); got != "用户[1000001]因不良言行被网管禁止登陆小区168小时!" {
		t.Fatalf("ban announcement = %q", got)
	}
	if got := staffBanAnnouncementText(staffBanOutcome{UIN: 1_000_001, Days: 1, Hours: 24}, "巡查员"); got != "用户[1000001]因不良言行被巡查员禁止登陆小区24小时!" {
		t.Fatalf("patrol ban announcement = %q", got)
	}
	if got := staffBanAnnouncementText(staffBanOutcome{UIN: 1_000_001, Lifted: true}, "网管"); got != "对用户[1000001]的禁止登陆已解除" {
		t.Fatalf("unban announcement = %q", got)
	}
}

// TestApplyStaffBanPersistsAndLifts walks the account state: the default block
// is dated, the account is refused a login while it runs, and 0 releases it.
func TestApplyStaffBanPersistsAndLifts(t *testing.T) {
	const target uint32 = 1_000_002
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	store := openStaffMuteStore(t)
	server.playerStore = store
	if _, err := store.LoadOrCreate(t.Context(), target, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}

	before := time.Now().AddDate(0, 0, 7).Unix()
	outcome, err := server.ApplyStaffBan(target, game.BanDefaultDays, "挂机")
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Lifted || outcome.Days != 7 || outcome.Hours != 168 {
		t.Fatalf("ban outcome = %+v", outcome)
	}
	stored, err := store.Load(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if stored.BannedUntil < before-60 || stored.BannedUntil > before+60 {
		t.Fatalf("banned until = %d, want about %d", stored.BannedUntil, before)
	}
	if stored.BanReason != "挂机" {
		t.Fatalf("ban reason = %q, want 挂机", stored.BanReason)
	}
	if !stored.BanActive(time.Now()) || stored.BanRemainingLabel(time.Now()) != "7 天" {
		t.Fatalf("banned profile = %+v, want an active seven-day block", stored)
	}
	if !server.rejectBannedLogin("login-banned", target, stored) {
		t.Fatal("a banned account must be refused a login")
	}

	lifted, err := server.ApplyStaffBan(target, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if !lifted.Lifted {
		t.Fatalf("lift outcome = %+v", lifted)
	}
	stored, err = store.Load(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if stored.BannedUntil != 0 || stored.BanReason != "" || stored.BanActive(time.Now()) {
		t.Fatalf("lifted profile still blocked: %+v", stored)
	}
	if server.rejectBannedLogin("login-allowed", target, stored) {
		t.Fatal("a released account must be allowed to log in")
	}
}

// TestKickBannedPlayerSendsNativeLineAndCloses locks the server-kick half of
// the punishment: the flagged account first receives the native
// "您被游戏管理员踢出游戏，并限制%d小时内不能登录游戏!" line, then its socket
// is closed so the connection read loop runs the normal departure cleanup.
func TestKickBannedPlayerSendsNativeLineAndCloses(t *testing.T) {
	const target uint32 = 1_000_002
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captureWriter.Close() })
	server.capture = captureWriter

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	template := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, target, nil)
	session := newChatSession(target, 4, 1, 0, serverSide, template)
	server.liveSessions[serverSide] = session

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(clientSide)
		readings <- raw
	}()

	if kicked := server.kickBannedPlayer(target, 168); kicked != 1 {
		t.Fatalf("kicked = %d, want 1", kicked)
	}
	select {
	case raw := <-readings:
		want := gbkChatBytes(t, "您被游戏管理员踢出游戏，并限制168小时内不能登录游戏!")
		sawLine := false
		for _, pkt := range frameLocalPackets(raw) {
			inspection, err := game.InspectLocalPacket(pkt)
			if err != nil || inspection.Command != game.SectionChatNotifyCommand {
				continue
			}
			if bytes.HasPrefix(inspection.Payload[6:], want) {
				sawLine = true
			}
		}
		if !sawLine {
			t.Fatalf("kicked player did not get the native notice; frames = %x", raw)
		}
		// The reader above drained every frame, so the connection itself must
		// now report closed instead of leaving the player connected.
		_ = clientSide.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := clientSide.Read(make([]byte, 1)); err == nil {
			t.Fatal("kicked player's connection stayed open")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("kick blocked on pipe writes")
	}
	if kicked := server.kickBannedPlayer(9_999_999, 24); kicked != 0 {
		t.Fatalf("offline target kicked = %d, want 0", kicked)
	}
}

// TestStaffBanCommandBlocksAndReleasesTarget exercises the whole front-end path
// for the heavy penalty: a 网管 types "/拉黑 <UIN> 1 挂机", the target account is
// dated in the store, and the operator receives the announcement plus its reply.
func TestStaffBanCommandBlocksAndReleasesTarget(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	const targetUIN uint32 = 1_000_002
	encoded := gbkChatBytes(t, "/拉黑 1000002 1 挂机")
	payload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(payload[0:4], operatorUIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:16], uint16(len(encoded)))
	copy(payload[16:], encoded)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, operatorUIN, payload)

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	operator := newChatSession(operatorUIN, 1, 1, 0, serverSide, request)
	operator.Profile.Nickname = "糖一"
	operator.Profile.Identity = uint32(game.IdentityNetAdmin)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverSide: operator})
	store := openStaffMuteStore(t)
	server.playerStore = store
	if _, err := store.LoadOrCreate(t.Context(), targetUIN, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(clientSide)
		readings <- raw
	}()

	result := server.handleChatMessage(operator, "staff-ban", request)
	if !result.handled || result.result != "qqt_staff_ban" || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("staff ban result = handled:%t result:%q response:%d post:%t",
			result.handled, result.result, len(result.response), result.postResponse != nil)
	}
	result.postResponse()
	server.closeTCPAfterFlush(serverSide)

	var raw []byte
	select {
	case raw = <-readings:
	case <-time.After(2 * time.Second):
		t.Fatal("staff ban command blocked on pipe writes")
	}

	stored, err := store.Load(t.Context(), targetUIN)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.BanActive(time.Now()) || stored.BanReason != "挂机" {
		t.Fatalf("target profile after /拉黑 = %+v", stored)
	}

	// The lobby line mirrors the operator's own chat: a BARE nickname whose
	// Identity carries the net-admin bit, so the client paints "[网管]糖一说:".
	wantAnnouncement := append(gbkChatBytes(t, "糖一说:"), gbkChatBytes(t, "用户[1000002]因不良言行被网管禁止登陆小区24小时!")...)
	wantReply := gbkChatBytes(t, "已拉黑用户[1000002] 1 天，已踢下线 0 个连接，公告已发布。")
	sawAnnouncement := false
	sawReply := false
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		body := inspection.Payload[6:]
		switch {
		case bytes.HasPrefix(body, wantAnnouncement):
			sawAnnouncement = true
		case bytes.HasPrefix(body, wantReply):
			sawReply = true
		}
	}
	if !sawAnnouncement {
		t.Fatalf("operator did not receive the ban announcement; frames = %x", raw)
	}
	if !sawReply {
		t.Fatalf("operator did not receive the private ban reply; frames = %x", raw)
	}
}
