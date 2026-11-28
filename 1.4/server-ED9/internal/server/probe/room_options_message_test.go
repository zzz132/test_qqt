package probe

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomOptionsMessageReportsRandomMapState(t *testing.T) {
	settings := roomstate.MatchSettings{GameType: roomstate.GameTypeCompetitiveNoItem, Map: roomstate.FixedMapSelection(1)}
	if got := roomOptionsMessage(settings); !strings.Contains(got, "随机队友=关闭；随机地图=关闭") {
		t.Fatal(got)
	}
	settings.RandomTeams = true
	settings.Map = roomstate.RandomMapSelection()
	settings.RandomCompetitivePool = true
	if got := roomOptionsMessage(settings); !strings.Contains(got, "随机队友=开启；随机地图=混合") {
		t.Fatal(got)
	}
	settings.RandomCompetitivePool = false
	settings.CompetitiveMode = 6
	if got := roomOptionsMessage(settings); !strings.Contains(got, "随机地图=英雄传说") {
		t.Fatal(got)
	}
	for mode, name := range map[byte]string{3: "抢包山", 7: "机械世界", 13: "糖客战"} {
		settings.CompetitiveMode = mode
		if got := roomOptionsMessage(settings); !strings.Contains(got, "随机地图="+name) {
			t.Fatal(got)
		}
	}
}

func TestRoomFeatureButtonsUsePlainChatCommands(t *testing.T) {
	commands := map[string]string{
		"查询房间设置":   "room-options",
		"开启随机队友":   "random-teams on",
		"关闭随机队友":   "random-teams off",
		"开启随机地图":   "random-map on",
		"关闭随机地图":   "random-map off",
		"抢包山随机地图":  "random-map 3",
		"英雄传说随机地图": "random-map 6",
		"机械世界随机地图": "random-map 7",
		"糖客战随机地图":  "random-map 13",
	}
	for input, want := range commands {
		got, ok := normalizePlayerFeatureCommand(input)
		if !ok || got != want {
			t.Errorf("%q: got %q, recognized %t; want %q", input, got, ok, want)
		}
	}
}

// The room state must reach clients as the human readable system line only: the
// machine readable "QQT_ROOM_STATE:" twin was a bogus chat line the retail client
// could neither consume nor hide (it renders room chat natively).
func TestRoomOptionsQuerySendsReadableStateOnly(t *testing.T) {
	const uin uint32 = 1_000_001
	content, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("查询房间设置"))
	if err != nil {
		t.Fatal(err)
	}
	payload := make([]byte, game.RoomChatHeaderSize+len(content))
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint16(payload[10:12], uint16(len(content)))
	copy(payload[game.RoomChatHeaderSize:], content)
	request := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, 1, uin, payload)
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()
	actor := newChatSession(uin, 1, 1, 0, serverConn, request)
	server := newChatTestServer(t, map[net.Conn]*connectionSession{serverConn: actor})
	if err := server.createSessionRoom(actor, 1, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	result := server.handleChatMessage(actor, "room-options", request)
	if !result.handled || result.postResponse == nil {
		t.Fatal("room options request was not handled")
	}
	packets := readChatPackets(clientConn, 1)
	result.postResponse()
	got := <-packets
	if got.err != nil {
		t.Fatal(got.err)
	}
	inspection, err := game.InspectLocalPacket(got.packet)
	if err != nil || inspection.Command != game.RoomChatNotifyCommand {
		t.Fatalf("state packet = %+v, %v", inspection, err)
	}
	if bytes.Contains(inspection.Payload, []byte("QQT_ROOM_STATE:")) {
		t.Fatalf("raw machine readable state line must not be sent: %q", inspection.Payload)
	}
	readable, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("房间设置：随机队友="))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(inspection.Payload, readable) {
		t.Fatalf("readable room state missing: %q", inspection.Payload)
	}
}
