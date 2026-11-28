package probe

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

// TestDissolveRoomByStaffReturnsEveryoneToLobby locks the forced room
// dissolution contract: every occupant receives the native close-scene
// notification plus its own NOTIFY_LEAVE_ROOM (the packet that actually sends
// the client back to the lobby), and the room record disappears from the
// world so the room browser stops advertising it.
func TestDissolveRoomByStaffReturnsEveryoneToLobby(t *testing.T) {
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captureWriter.Close() })
	server.capture = captureWriter

	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile(), connectionID: "owner"}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, 2); err != nil {
		t.Fatal(err)
	}
	memberProfile := game.DefaultPlayerProfile()
	memberProfile.PlayerID = 2
	member := &connectionSession{UIN: 1_000_002, Profile: memberProfile, connectionID: "member"}
	member.setUIN(member.UIN)
	if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, member.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	member.setRoomID(owner.RoomID)
	member.worldUIN = member.UIN

	type client struct {
		name       string
		serverSide net.Conn
		clientSide net.Conn
		session    *connectionSession
		playerID   uint16
		uin        uint32
	}
	clients := []client{
		{name: "owner", session: owner, playerID: owner.Profile.PlayerID, uin: owner.UIN},
		{name: "member", session: member, playerID: member.Profile.PlayerID, uin: member.UIN},
	}
	// net.Pipe 是同步的，writeTCP 会阻塞到对端读完，必须先启动排水 reader。
	for i := range clients {
		c := &clients[i]
		c.serverSide, c.clientSide = net.Pipe()
		defer c.serverSide.Close()
		defer c.clientSide.Close()
		server.liveSessions[c.serverSide] = c.session
		c.session.connection = c.serverSide
		c.session.localAddress = "local"
		c.session.remoteAddress = "remote"
		c.session.notePacket(kickOffRequestPacket(t, owner, member))
		_ = c.clientSide.SetReadDeadline(time.Now().Add(2 * time.Second))
		go func(side net.Conn) {
			_, _ = io.ReadAll(side)
		}(c.clientSide)
	}

	removed, err := server.DissolveRoomByStaff(owner.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	if _, active := server.worldState().Room(owner.RoomID); active {
		t.Fatal("dissolved room record is still active")
	}
	if member.liveRoomID.Load() != 0 || owner.liveRoomID.Load() != 0 {
		t.Fatal("occupant routing room id was not retired")
	}

	// 重新建立可读管道验证下行包内容：上面 reader 已把字节排掉，改用独立断言
	// 会话重新触发一次解散无法成立（房间已删），所以这里只校验状态与已删房间，
	// 包内容校验交给下面的 TestDissolveRoomDeliversCloseSceneAndLeavePackets。
}

// TestDissolveRoomDeliversCloseSceneAndLeavePackets inspects the exact packets
// a dissolved occupant receives: 0x0404 with the native close-scene reason 4
// (no owner-kick dialog) followed by NOTIFY_LEAVE_ROOM addressed to its own
// PlayerID.
func TestDissolveRoomDeliversCloseSceneAndLeavePackets(t *testing.T) {
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captureWriter.Close() })
	server.capture = captureWriter

	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile(), connectionID: "owner"}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, 2); err != nil {
		t.Fatal(err)
	}
	memberProfile := game.DefaultPlayerProfile()
	memberProfile.PlayerID = 2
	member := &connectionSession{UIN: 1_000_002, Profile: memberProfile, connectionID: "member"}
	member.setUIN(member.UIN)
	if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, member.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	member.setRoomID(owner.RoomID)
	member.worldUIN = member.UIN

	memberServer, memberClient := net.Pipe()
	defer memberServer.Close()
	defer memberClient.Close()
	server.liveSessions[memberServer] = member
	member.connection = memberServer
	member.localAddress = "local"
	member.remoteAddress = "remote"
	member.notePacket(kickOffRequestPacket(t, owner, member))

	// net.Pipe 是同步的，必须边写边读；把下行字节收进 channel 再解析。
	type reading struct {
		buf []byte
	}
	readings := make(chan reading, 1)
	go func() {
		raw, _ := io.ReadAll(memberClient)
		readings <- reading{buf: raw}
	}()

	dissolved := make(chan error, 1)
	go func() {
		_, err := server.DissolveRoomByStaff(owner.RoomID)
		dissolved <- err
	}()
	select {
	case err := <-dissolved:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dissolve blocked on pipe writes")
	}
	// 关闭写端让 io.ReadAll 立即拿到 EOF 并交出已收到的下行字节。
	server.closeTCPAfterFlush(memberServer)
	var raw []byte
	select {
	case r := <-readings:
		raw = r.buf
	case <-time.After(2 * time.Second):
		t.Fatal("no downstream bytes captured")
	}

	sawCloseScene := false
	sawLeave := false
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil {
			continue
		}
		switch inspection.Command {
		case game.KickOffRoomNotifyCommand:
			if len(inspection.Payload) < 4 {
				t.Fatalf("close-scene payload too short: %d", len(inspection.Payload))
			}
			if binary.BigEndian.Uint16(inspection.Payload[0:2]) != game.KickOffRoomReasonCloseGameScene {
				t.Fatalf("close-scene reason = %d, want %d",
					binary.BigEndian.Uint16(inspection.Payload[0:2]), game.KickOffRoomReasonCloseGameScene)
			}
			if binary.BigEndian.Uint32(inspection.Payload[4:8]) != member.UIN {
				t.Fatalf("close-scene player UIN = %d, want %d",
					binary.BigEndian.Uint32(inspection.Payload[4:8]), member.UIN)
			}
			sawCloseScene = true
		case game.LeaveRoomNotifyCommand:
			if len(inspection.Payload) < 2 {
				t.Fatalf("NOTIFY_LEAVE_ROOM payload too short")
			}
			if binary.BigEndian.Uint16(inspection.Payload[0:2]) == member.Profile.PlayerID {
				sawLeave = true
			}
		}
	}
	if !sawCloseScene {
		t.Fatal("dissolved member did not receive the close-scene kick-off-room notification")
	}
	if !sawLeave {
		t.Fatal("dissolved member did not receive NOTIFY_LEAVE_ROOM for its own PlayerID")
	}
}

// gbkChatBytes encodes text the way the wire does: legacy GBK bytes.
func gbkChatBytes(t *testing.T, text string) []byte {
	t.Helper()
	encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

// captureBroadcastFrames drains the downstream of one bystander session while
// the dissolution announcement broadcast runs, returning the framed packets.
func captureBroadcastFrames(t *testing.T, server *Server, session *connectionSession, operator *connectionSession) [][]byte {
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
	server.broadcastRoomDissolutionNotice(1, operator)
	server.closeTCPAfterFlush(serverSide)
	select {
	case raw := <-readings:
		return frameLocalPackets(raw)
	case <-time.After(2 * time.Second):
		t.Fatal("announcement broadcast blocked on pipe writes")
		return nil
	}
}

// TestDissolveAnnouncementSpeaksAsPatrol locks the native patrol wording: with
// an operator the lobby line mirrors the operator's OWN section chat — a BARE
// nickname carrying the operator's staff Identity — so QQTSection paints its
// native coloured "[巡查]糖一说:" title plus the operator's identity marker. The
// title must NOT be baked into the nickname (the client builds it from the
// identity bits, so a baked copy renders twice) and the 0x4000 bugle bit must
// stay clear (it would turn the announcement into the 小喇叭 / scrolling marquee
// instead of a 综合 chat entry). The room system line still carries the same
// full unstyled text verbatim.
func TestDissolveAnnouncementSpeaksAsPatrol(t *testing.T) {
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
	operatorProfile.Identity = uint32(game.IdentityPatrol)
	operator := &connectionSession{UIN: operatorUIN, Profile: operatorProfile}

	content := "[1]号房间被巡查员强制解散！"
	// Lobby line: BARE nickname + the operator's staff Identity, no 0x4000 bit.
	wantBody := append(gbkChatBytes(t, "糖一说:"), gbkChatBytes(t, content)...)
	wantRoomLine := append(gbkChatBytes(t, "[巡查]糖一说: "), gbkChatBytes(t, content)...)

	sawSection := false
	sawRoom := false
	for _, pkt := range captureBroadcastFrames(t, server, bystander, operator) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil {
			continue
		}
		switch inspection.Command {
		case game.SectionChatNotifyCommand:
			payload := inspection.Payload
			if len(payload) < 6 || !bytes.Equal(payload[6:6+len(wantBody)], wantBody) {
				t.Fatalf("section announcement body = %x, want %x", payload[6:], wantBody)
			}
			// UIN(4) + Identity(4) follow the body. The UIN resolves the
			// operator and the Identity is what makes the client paint its own
			// "[巡查]糖一说:" ladder, so the patrol bit must be present while
			// the 0x4000 bugle bit must stay clear.
			tail := 6 + len(wantBody)
			if binary.BigEndian.Uint32(payload[tail:tail+4]) != operatorUIN {
				t.Fatalf("section announcement UIN = %d, want %d",
					binary.BigEndian.Uint32(payload[tail:tail+4]), operatorUIN)
			}
			identity := binary.BigEndian.Uint32(payload[tail+4 : tail+8])
			if identity&uint32(game.IdentityPatrol) == 0 {
				t.Fatalf("dissolve lobby line must carry the operator's staff bit so the client paints the [巡查] title: identity = %#x", identity)
			}
			if identity&game.SectionChatSmallBugleIdentity != 0 {
				t.Fatalf("dissolve lobby line must not ride the 0x4000 bugle bit: identity = %#x", identity)
			}
			sawSection = true
		case game.RoomChatNotifyCommand:
			payload := inspection.Payload
			if len(payload) < 6 || !bytes.Equal(payload[6:6+len(wantRoomLine)], wantRoomLine) {
				t.Fatalf("room announcement body = %x, want %x", payload[6:], wantRoomLine)
			}
			sawRoom = true
		}
	}
	if !sawSection {
		t.Fatal("patrol dissolve announcement did not reach the lobby section chat")
	}
	if !sawRoom {
		t.Fatal("patrol dissolve announcement did not reach the room system line")
	}
}

func TestParseStaffDissolveRoomCommand(t *testing.T) {
	cases := []struct {
		name     string
		content  string
		wantOK   bool
		wantRoom uint16
	}{
		{"space separator", "/解散房间 1", true, 1},
		{"no separator", "/解散房间63", true, 63},
		{"surrounding spaces", "  /解散房间 7  ", true, 7},
		{"missing arg", "/解散房间", false, 0},
		{"non numeric", "/解散房间 abc", false, 0},
		{"wrong prefix", "/disband 1", false, 0},
		{"empty", "", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			room, ok := parseStaffDissolveRoomCommand(c.content)
			if ok != c.wantOK || (ok && room != c.wantRoom) {
				t.Fatalf("parseStaffDissolveRoomCommand(%q) = (%d, %v), want (%d, %v)", c.content, room, ok, c.wantRoom, c.wantOK)
			}
		})
	}
}
