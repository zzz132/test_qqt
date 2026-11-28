package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestParseStaffMuteCommand(t *testing.T) {
	cases := []struct {
		name       string
		content    string
		wantOK     bool
		wantUIN    uint32
		wantHours  int
		wantReason string
	}{
		{"default duration", "/禁言 1000001", true, 1_000_001, game.MuteDefaultHours, ""},
		{"explicit hours and reason", "/禁言 1000001 6 刷屏", true, 1_000_001, 6, "刷屏"},
		{"permanent keyword", "/禁言 1000001 永久 辱骂", true, 1_000_001, game.MutePermanentHours, "辱骂"},
		{"lift through zero", "/禁言 1000001 0", true, 1_000_001, 0, ""},
		{"missing separator", "/禁言1000001 3", true, 1_000_001, 3, ""},
		{"surrounding spaces", "  /禁言 1000001 2  ", true, 1_000_001, 2, ""},
		{"over the rules ceiling", "/禁言 1000001 24", true, 1_000_001, -1, ""},
		{"non numeric duration", "/禁言 1000001 soon", true, 1_000_001, -1, ""},
		{"missing target", "/禁言", false, 0, 0, ""},
		{"non numeric target", "/禁言 abc 2", false, 0, 0, ""},
		{"wrong prefix", "/mute 1000001", false, 0, 0, ""},
		{"empty", "", false, 0, 0, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request, ok := parseStaffMuteCommand(c.content)
			if ok != c.wantOK {
				t.Fatalf("parseStaffMuteCommand(%q) ok = %t, want %t", c.content, ok, c.wantOK)
			}
			if !ok {
				return
			}
			if request.TargetUIN != c.wantUIN || request.Hours != c.wantHours || request.Reason != c.wantReason {
				t.Fatalf("parseStaffMuteCommand(%q) = %+v, want uin %d hours %d reason %q",
					c.content, request, c.wantUIN, c.wantHours, c.wantReason)
			}
		})
	}
}

func TestParseStaffUnmuteCommand(t *testing.T) {
	if uin, ok := parseStaffUnmuteCommand("/解禁 1000001"); !ok || uin != 1_000_001 {
		t.Fatalf("parseStaffUnmuteCommand = (%d, %t), want (1000001, true)", uin, ok)
	}
	if _, ok := parseStaffUnmuteCommand("/解禁"); ok {
		t.Fatal("bare /解禁 must not parse")
	}
	if _, ok := parseStaffUnmuteCommand("/禁言 1000001"); ok {
		t.Fatal("/禁言 must not parse as the unmute command")
	}
}

// TestStaffMuteAnnouncementTextMatchesClientFormats locks the three wordings
// QQTSection ships (0x6233C / 0x62364 / 0x6238C) plus the 网管 vs 巡查员 role
// ladder the same function picks from the operator identity.
func TestStaffMuteAnnouncementTextMatchesClientFormats(t *testing.T) {
	const target uint32 = 102_469_439
	cases := []struct {
		name     string
		outcome  staffMuteOutcome
		roleName string
		want     string
	}{
		{
			name:     "timed mute as net admin",
			outcome:  staffMuteOutcome{UIN: target, Hours: 2},
			roleName: "网管",
			want:     "用户[102469439]因不良言行被网管禁言2小时!",
		},
		{
			name:     "permanent mute as patrol",
			outcome:  staffMuteOutcome{UIN: target, Permanent: true},
			roleName: "巡查员",
			want:     "用户[102469439]因不良言行被巡查员永久禁言!",
		},
		{
			name:     "lift",
			outcome:  staffMuteOutcome{UIN: target, Lifted: true},
			roleName: "网管",
			want:     "对用户[102469439]的禁言已解除",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := staffMuteAnnouncementText(c.outcome, c.roleName); got != c.want {
				t.Fatalf("staffMuteAnnouncementText = %q, want %q", got, c.want)
			}
		})
	}
	if got := staffMuteRoleName(uint32(game.IdentityNetAdmin)); got != "网管" {
		t.Fatalf("net admin role = %q, want 网管", got)
	}
	if got := staffMuteRoleName(uint32(game.IdentityPatrol)); got != "巡查员" {
		t.Fatalf("patrol role = %q, want 巡查员", got)
	}
}

// TestApplyStaffMutePersistsAndLifts walks the account state: a timed mute
// stores an expiry, the 永久 keyword stores the sentinel, and 0 releases it.
func TestApplyStaffMutePersistsAndLifts(t *testing.T) {
	const target uint32 = 1_000_002
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	store := openStaffMuteStore(t)
	server.playerStore = store
	if _, err := store.LoadOrCreate(t.Context(), target, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}

	before := time.Now().Add(2 * time.Hour).Unix()
	outcome, err := server.ApplyStaffMute(target, 2, "刷屏")
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Lifted || outcome.Permanent || outcome.Hours != 2 {
		t.Fatalf("timed outcome = %+v", outcome)
	}
	stored, err := store.Load(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if stored.MutedUntil < before-60 || stored.MutedUntil > before+60 {
		t.Fatalf("muted until = %d, want about %d", stored.MutedUntil, before)
	}
	if stored.MutedReason != "刷屏" {
		t.Fatalf("muted reason = %q, want 刷屏", stored.MutedReason)
	}
	if !stored.MuteActive(time.Now()) || stored.MutePermanent() {
		t.Fatal("timed mute must be active but not permanent")
	}
	if label := stored.MuteRemainingLabel(time.Now()); label != "2 小时" {
		t.Fatalf("remaining label = %q, want 2 小时", label)
	}

	if _, err = server.ApplyStaffMute(target, game.MutePermanentHours, "辱骂"); err != nil {
		t.Fatal(err)
	}
	stored, err = store.Load(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.MutePermanent() || stored.MuteRemainingLabel(time.Now()) != "永久" {
		t.Fatalf("permanent mute = %+v, want the forever sentinel", stored)
	}

	lifted, err := server.ApplyStaffMute(target, 0, "")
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
	if stored.MutedUntil != 0 || stored.MutedReason != "" || stored.MuteActive(time.Now()) {
		t.Fatalf("lifted profile still muted: %+v", stored)
	}
}

// TestStaffMuteAnnouncementSpeaksAsNetAdmin locks the two-channel broadcast: the
// lobby line mirrors the operator's own chat — a BARE nickname carrying the
// operator's net-admin Identity so the client paints its native "[网管]糖一说:"
// title and identity marker — while the room line is the unstyled
// "[网管]糖一说: " equivalent.
func TestStaffMuteAnnouncementSpeaksAsNetAdmin(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captureWriter.Close() })
	server.capture = captureWriter

	profile := game.DefaultPlayerProfile()
	profile.Nickname = "糖一"
	bystander := &connectionSession{UIN: 1_000_003, Profile: profile}
	bystander.setUIN(bystander.UIN)

	operatorProfile := game.DefaultPlayerProfile()
	operatorProfile.Nickname = "糖一"
	operatorProfile.Identity = uint32(game.IdentityNetAdmin)
	operator := &connectionSession{UIN: operatorUIN, Profile: operatorProfile}

	content := "用户[1000002]因不良言行被网管禁言2小时!"
	// The mute announcement is a plain 综合 chat entry (asBugle=false): the
	// nickname stays bare and the Identity carries the operator's own net-admin
	// bit, so the client paints its native "[网管]糖一说:" title; the 0x4000
	// bugle bit stays clear so it lands next to ordinary 综合 lines, not as a
	// marquee. The room line repeats the wording with the "说: " spelling.
	wantBody := append(gbkChatBytes(t, "糖一说:"), gbkChatBytes(t, content)...)
	wantRoomLine := append(gbkChatBytes(t, "[网管]糖一说: "), gbkChatBytes(t, content)...)

	sawSection := false
	sawRoom := false
	for _, pkt := range captureStaffMuteFrames(t, server, bystander, content, operator, false) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil {
			continue
		}
		switch inspection.Command {
		case game.SectionChatNotifyCommand:
			payload := inspection.Payload
			if len(payload) < 6 || !bytes.Equal(payload[6:6+len(wantBody)], wantBody) {
				t.Fatalf("section mute body = %x, want %x", payload[6:], wantBody)
			}
			tail := 6 + len(wantBody)
			if binary.BigEndian.Uint32(payload[tail:tail+4]) != operatorUIN {
				t.Fatalf("section mute UIN = %d, want %d", binary.BigEndian.Uint32(payload[tail:tail+4]), operatorUIN)
			}
			identity := binary.BigEndian.Uint32(payload[tail+4 : tail+8])
			if identity&uint32(game.IdentityNetAdmin) == 0 {
				t.Fatalf("mute lobby line must carry the operator's net-admin bit so the client paints the [网管] title: identity = %#x", identity)
			}
			if identity&game.SectionChatSmallBugleIdentity != 0 {
				t.Fatalf("mute lobby line must not ride the 0x4000 bugle bit: identity = %#x", identity)
			}
			sawSection = true
		case game.RoomChatNotifyCommand:
			payload := inspection.Payload
			if len(payload) < 6 || !bytes.Equal(payload[6:6+len(wantRoomLine)], wantRoomLine) {
				t.Fatalf("room mute body = %x, want %x", payload[6:], wantRoomLine)
			}
			sawRoom = true
		}
	}
	if !sawSection {
		t.Fatal("mute announcement did not reach the lobby section chat")
	}
	if !sawRoom {
		t.Fatal("mute announcement did not reach the room system line")
	}
}

// TestStaffMuteCommandMutesTargetAndAnnounces exercises the whole front-end
// path: a 网管 types "/禁言 <UIN> 2 刷屏" into section chat, the target account
// is muted in the store, and the native announcement plus the private reply go
// out on the operator's own connection.
func TestStaffMuteCommandMutesTargetAndAnnounces(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	const targetUIN uint32 = 1_000_002
	content := "/禁言 1000002 2 刷屏"
	encoded := gbkChatBytes(t, content)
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

	result := server.handleChatMessage(operator, "staff-mute", request)
	if !result.handled || result.result != "qqt_staff_mute" || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("staff mute result = handled:%t result:%q response:%d post:%t",
			result.handled, result.result, len(result.response), result.postResponse != nil)
	}
	result.postResponse()
	server.closeTCPAfterFlush(serverSide)

	var raw []byte
	select {
	case raw = <-readings:
	case <-time.After(2 * time.Second):
		t.Fatal("staff mute command blocked on pipe writes")
	}

	stored, err := store.Load(t.Context(), targetUIN)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.MuteActive(time.Now()) || stored.MutedReason != "刷屏" {
		t.Fatalf("target profile after /禁言 = %+v", stored)
	}

	wantReply := gbkChatBytes(t, "已禁言用户[1000002] 2 小时，公告已发布。")
	sawAnnouncement := false
	sawReply := false
	// The lobby line mirrors the operator's own chat: a BARE nickname whose
	// Identity carries the net-admin bit, so the client paints "[网管]糖一说:".
	wantAnnouncement := append(gbkChatBytes(t, "糖一说:"), gbkChatBytes(t, "用户[1000002]因不良言行被网管禁言2小时!")...)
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
		t.Fatalf("operator did not receive the mute announcement; frames = %x", raw)
	}
	if !sawReply {
		t.Fatalf("operator did not receive the private mute reply; frames = %x", raw)
	}
}

// TestMutedAccountSectionChatIsDropped locks the enforcement side: the muted
// sender gets no request result and no broadcast reaches the peer; the only
// packet on the wire is the private explanation.
func TestMutedAccountSectionChatIsDropped(t *testing.T) {
	const actorUIN uint32 = 1_000_001
	const peerUIN uint32 = 1_000_002
	encoded := gbkChatBytes(t, "hello")
	payload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(payload[0:4], actorUIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:16], uint16(len(encoded)))
	copy(payload[16:], encoded)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, actorUIN, payload)
	peerPayload := append([]byte(nil), payload...)
	binary.BigEndian.PutUint32(peerPayload[0:4], peerUIN)
	peerTemplate := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 2, peerUIN, peerPayload)

	actorServer, actorClient := net.Pipe()
	peerServer, peerClient := net.Pipe()
	defer actorServer.Close()
	defer actorClient.Close()
	defer peerServer.Close()
	defer peerClient.Close()
	actor := newChatSession(actorUIN, 1, 1, 0, actorServer, request)
	peer := newChatSession(peerUIN, 2, 1, 0, peerServer, peerTemplate)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{actorServer: actor, peerServer: peer})
	store := openStaffMuteStore(t)
	server.playerStore = store
	// The mute is committed while the sender is online and only the store copy
	// is fresh, so this also covers the "session profile is stale" case.
	muted := actor.Profile
	muted.MutedUntil = time.Now().Add(time.Hour).Unix()
	if err := store.Save(t.Context(), actorUIN, muted); err != nil {
		t.Fatal(err)
	}

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(actorClient)
		readings <- raw
	}()

	result := server.handleChatMessage(actor, "muted-section-chat", request)
	if !result.handled || len(result.response) != 0 || result.postResponse == nil {
		t.Fatalf("muted chat result = handled:%t response:%d post:%t",
			result.handled, len(result.response), result.postResponse != nil)
	}
	result.postResponse()
	server.closeTCPAfterFlush(actorServer)

	var raw []byte
	select {
	case raw = <-readings:
	case <-time.After(2 * time.Second):
		t.Fatal("muted chat rejection blocked on pipe writes")
	}
	wantNotice := gbkChatBytes(t, "您因不良言行被禁言，1 小时内无法发言。")
	sawNotice := false
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		if bytes.HasPrefix(inspection.Payload[6:], wantNotice) {
			sawNotice = true
		}
	}
	if !sawNotice {
		t.Fatalf("muted sender did not get the private notice; frames = %x", raw)
	}

	// The section broadcast must stay empty for everyone else.
	_ = peerClient.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, err := io.ReadFull(peerClient, make([]byte, 4)); err == nil {
		t.Fatal("muted account's chat reached the section broadcast")
	}
}

// TestStaffMuteNotifiesTargetImmediately checks that a muted player sees the
// private 小喇叭 / 跑马灯 notice the instant the mute is applied — even before
// they try to speak. Only the target's connection carries it; the operator does
// not.
func TestStaffMuteNotifiesTargetImmediately(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	const targetUIN uint32 = 1_000_002
	content := "/禁言 1000002 2 刷屏"
	encoded := gbkChatBytes(t, content)
	opPayload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(opPayload[0:4], operatorUIN)
	binary.BigEndian.PutUint32(opPayload[4:8], 123)
	binary.BigEndian.PutUint16(opPayload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(opPayload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(opPayload[14:16], uint16(len(encoded)))
	copy(opPayload[16:], encoded)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, operatorUIN, opPayload)

	opServer, opClient := net.Pipe()
	tgtServer, tgtClient := net.Pipe()
	defer opClient.Close()
	defer tgtClient.Close()

	operator := newChatSession(operatorUIN, 1, 1, 0, opServer, request)
	operator.Profile.Nickname = "糖一"
	operator.Profile.Identity = uint32(game.IdentityNetAdmin)

	// A second live connection for the target, isolated from the operator's, so
	// we can assert exactly who received the private notice.
	tgtPayload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(tgtPayload[0:4], targetUIN)
	binary.BigEndian.PutUint32(tgtPayload[4:8], 456)
	binary.BigEndian.PutUint16(tgtPayload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(tgtPayload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(tgtPayload[14:16], uint16(len(encoded)))
	copy(tgtPayload[16:], encoded)
	targetTemplate := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 2, targetUIN, tgtPayload)
	target := newChatSession(targetUIN, 2, 1, 0, tgtServer, targetTemplate)

	server := newChatTestServer(t, map[net.Conn]*connectionSession{opServer: operator, tgtServer: target})
	store := openStaffMuteStore(t)
	server.playerStore = store
	if _, err := store.LoadOrCreate(t.Context(), targetUIN, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}

	opReadings := make(chan []byte, 1)
	go func() { raw, _ := io.ReadAll(opClient); opReadings <- raw }()
	tgtReadings := make(chan []byte, 1)
	go func() { raw, _ := io.ReadAll(tgtClient); tgtReadings <- raw }()

	result := server.handleChatMessage(operator, "staff-mute", request)
	if !result.handled || result.result != "qqt_staff_mute" || result.postResponse == nil {
		t.Fatalf("staff mute result = handled:%t result:%q post:%t",
			result.handled, result.result, result.postResponse != nil)
	}
	result.postResponse()
	server.closeTCPAfterFlush(opServer)
	server.closeTCPAfterFlush(tgtServer)

	var opRaw, tgtRaw []byte
	select {
	case opRaw = <-opReadings:
	case <-time.After(2 * time.Second):
		t.Fatal("operator pipe read blocked")
	}
	select {
	case tgtRaw = <-tgtReadings:
	case <-time.After(2 * time.Second):
		t.Fatal("muted target did not receive the private notice")
	}

	want := gbkChatBytes(t, "您因不良言行被禁言，2 小时内无法发言。")
	tgtSaw := false
	for _, pkt := range frameLocalPackets(tgtRaw) {
		inspection, iErr := game.InspectLocalPacket(pkt)
		if iErr != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		if bytes.HasPrefix(inspection.Payload[6:], want) {
			tgtSaw = true
		}
	}
	if !tgtSaw {
		t.Fatalf("muted target did not get the private notice; frames = %x", tgtRaw)
	}
	opSaw := false
	for _, pkt := range frameLocalPackets(opRaw) {
		inspection, iErr := game.InspectLocalPacket(pkt)
		if iErr != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		if bytes.HasPrefix(inspection.Payload[6:], want) {
			opSaw = true
		}
	}
	if opSaw {
		t.Fatal("operator received the muted target's private notice")
	}
}

func openStaffMuteStore(t *testing.T) *persistence.PlayerStore {
	t.Helper()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// captureStaffMuteFrames drains the downstream of one bystander session while
// the mute announcement broadcast runs, returning the framed packets.
func captureStaffMuteFrames(t *testing.T, server *Server, session *connectionSession, content string, operator *connectionSession, asBugle bool) [][]byte {
	t.Helper()
	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	server.liveSessions[serverSide] = session
	session.connection = serverSide
	session.localAddress = "local"
	session.remoteAddress = "remote"
	session.notePacket(kickOffRequestPacket(t, session, session))

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(clientSide)
		readings <- raw
	}()
	server.broadcastStaffNotice(content, operator, asBugle)
	server.closeTCPAfterFlush(serverSide)
	select {
	case raw := <-readings:
		return frameLocalPackets(raw)
	case <-time.After(2 * time.Second):
		t.Fatal("mute announcement broadcast blocked on pipe writes")
		return nil
	}
}
