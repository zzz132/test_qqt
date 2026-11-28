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

func TestParseStaffBugleCommand(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantOK  bool
		want    string
	}{
		{"plain bugle", "/喇叭 今晚八点活动", true, "今晚八点活动"},
		{"alias", "/公告 服务器十点重启", true, "服务器十点重启"},
		{"keeps inner spacing", "/喇叭 今晚 八点 活动", true, "今晚 八点 活动"},
		{"trimmed", "  /喇叭 维护通知  ", true, "维护通知"},
		{"empty text", "/喇叭", false, ""},
		{"blank text", "/喇叭    ", false, ""},
		{"ordinary chat", "今晚八点活动", false, ""},
		{"empty", "", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request, ok := parseStaffBugleCommand(c.content)
			if ok != c.wantOK {
				t.Fatalf("parseStaffBugleCommand(%q) ok = %t, want %t", c.content, ok, c.wantOK)
			}
			if ok && request.Content != c.want {
				t.Fatalf("parseStaffBugleCommand(%q).Content = %q, want %q", c.content, request.Content, c.want)
			}
		})
	}
}

func TestParseStaffBugleCommandTruncatesLongNotice(t *testing.T) {
	text := "/喇叭 " + string(bytes.Repeat([]byte("长"), 260))
	request, ok := parseStaffBugleCommand(text)
	if !ok {
		t.Fatal("long notice must still parse")
	}
	if got := len([]rune(request.Content)); got != staffBugleMaxRunes {
		t.Fatalf("bugle notice runes = %d, want %d", got, staffBugleMaxRunes)
	}
}

// TestStaffBugleBroadcastsUnderOperatorName locks the whole front-end path: a
// 网管 types "/喇叭 <text>", the line reaches every online player on both chat
// channels under the operator's own name, and no shop 小喇叭 is consumed.
func TestStaffBugleBroadcastsUnderOperatorName(t *testing.T) {
	const operatorUIN uint32 = 1_000_001
	encoded := gbkChatBytes(t, "/喇叭 今晚八点活动")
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
	if _, err := store.LoadOrCreate(t.Context(), operatorUIN, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}

	readings := make(chan []byte, 1)
	go func() {
		raw, _ := io.ReadAll(clientSide)
		readings <- raw
	}()

	result := server.handleChatMessage(operator, "staff-bugle", request)
	if !result.handled || result.result != "qqt_staff_bugle" || len(result.response) == 0 || result.postResponse == nil {
		t.Fatalf("staff bugle result = handled:%t result:%q response:%d post:%t",
			result.handled, result.result, len(result.response), result.postResponse != nil)
	}
	result.postResponse()
	server.closeTCPAfterFlush(serverSide)

	var raw []byte
	select {
	case raw = <-readings:
	case <-time.After(2 * time.Second):
		t.Fatal("staff bugle blocked on pipe writes")
	}

	// The lobby line carries the operator's title, name, the "说:" marker and
	// the verbatim notice; the room line repeats it with the "说: " spelling.
	// The lobby line must also carry the 0x4000 bugle bit so the client paints
	// it as the in-match marquee (对局跑马灯), not just a plain lobby entry —
	// and because that renderer draws the text as-is, the "[网管]" title has to
	// be part of the body.
	wantLobby := append(gbkChatBytes(t, "[网管]糖一说:"), gbkChatBytes(t, "今晚八点活动")...)
	wantRoom := append(gbkChatBytes(t, "[网管]糖一说: "), gbkChatBytes(t, "今晚八点活动")...)
	sawLobby := false
	sawRoom := false
	sawMarqueeBit := false
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil {
			continue
		}
		switch inspection.Command {
		case game.SectionChatNotifyCommand:
			if len(inspection.Payload) < 6 {
				continue
			}
			if bytes.HasPrefix(inspection.Payload[6:], wantLobby) {
				sawLobby = true
			}
			// Four DWORDs plus the eight-byte KinFlagID: 24 bytes. This
			// layout is independently checked against original TDR output.
			if len(inspection.Payload) >= 24 {
				if binary.BigEndian.Uint32(inspection.Payload[len(inspection.Payload)-20:len(inspection.Payload)-16])&game.SectionChatSmallBugleIdentity != 0 {
					sawMarqueeBit = true
				}
			}
		case game.RoomChatNotifyCommand:
			if len(inspection.Payload) < 6 {
				continue
			}
			if bytes.HasPrefix(inspection.Payload[6:], wantRoom) {
				sawRoom = true
			}
		}
	}
	if !sawLobby {
		t.Fatalf("staff bugle did not reach the lobby section chat; frames = %x", raw)
	}
	if !sawRoom {
		t.Fatalf("staff bugle did not reach the room system line; frames = %x", raw)
	}
	if !sawMarqueeBit {
		t.Fatalf("staff bugle lobby line is missing the 0x4000 marquee bit, so it would not show in matches; frames = %x", raw)
	}

	// The staff channel is free: nothing was taken from the inventory.
	stored, err := store.Load(t.Context(), operatorUIN)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range stored.Inventory {
		if item.ItemID == game.SmallBugleItemID {
			t.Fatalf("staff bugle charged a shop bugle: %+v", item)
		}
	}
}

// TestStaffBugleRejectsOrdinaryPlayer keeps the notice channel staff-only: a
// plain account typing the command is silently refused, so the text never
// reaches the broadcast fan-out.
func TestStaffBugleRejectsOrdinaryPlayer(t *testing.T) {
	const playerUIN uint32 = 1_000_002
	encoded := gbkChatBytes(t, "/喇叭 我也来发一条")
	payload := make([]byte, game.SectionChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(payload[0:4], playerUIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint32(payload[10:14], game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(payload[14:16], uint16(len(encoded)))
	copy(payload[16:], encoded)
	request := testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, 1, playerUIN, payload)

	serverSide, clientSide := net.Pipe()
	defer clientSide.Close()
	player := newChatSession(playerUIN, 2, 1, 0, serverSide, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverSide: player})
	captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { captureWriter.Close() })
	server.capture = captureWriter

	result := server.handleChatMessage(player, "ordinary-bugle", request)
	if result.result != "" {
		t.Fatalf("ordinary player bugle result = %q, want the plain section-chat path", result.result)
	}
	server.closeTCPAfterFlush(serverSide)
	raw, _ := io.ReadAll(clientSide)
	for _, pkt := range frameLocalPackets(raw) {
		inspection, err := game.InspectLocalPacket(pkt)
		if err != nil || inspection.Command != game.SectionChatNotifyCommand {
			continue
		}
		// No staff-only line may carry the operator ladder; the account has no
		// staff bit at all, so the plain echo is all that may appear.
		if bytes.Contains(inspection.Payload, gbkChatBytes(t, "[网管]")) {
			t.Fatalf("ordinary player emitted a staff bugle line: %x", inspection.Payload)
		}
	}
}
