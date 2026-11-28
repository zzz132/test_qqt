package game

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

func TestRoomCoinNoticeRoundTripsNativeEnvelope(t *testing.T) {
	template := makeLocalPacketForTest(t, buildInnerHeaderForTest(RoomChatCommand))
	nick := "糖|果:一"
	encodedNick, err := encodeLegacyGBKText(nick, PlayerNicknameSlotSize)
	if err != nil {
		t.Fatal(err)
	}
	rows := []RoomCoinNoticeRow{{nick, 75}, {"B", 0}, {"C", 30}}
	packet, err := BuildLocalRoomCoinNotice(template, 12, 3, 99, rows)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := InspectLocalPacket(packet)
	if err != nil {
		t.Fatal(err)
	}
	p := decoded.Payload
	size := int(binary.BigEndian.Uint16(p[4:6]))
	want := fmt.Sprintf("QQT_EVENT|12|ROOM_COINS|3|99|75:%x|0:42|30:43", encodedNick)
	if decoded.Command != SectionChatNotifyCommand || string(p[6:6+size]) != want ||
		binary.BigEndian.Uint32(p[6+size:]) != 0 || binary.BigEndian.Uint32(p[10+size:]) != SectionChatSmallBugleIdentity {
		t.Fatalf("wrong room coin envelope for %q", want)
	}
	maxRows := make([]RoomCoinNoticeRow, MaxRoomSeatID)
	for i := range maxRows {
		maxRows[i] = RoomCoinNoticeRow{strings.Repeat("糖", 10), ^uint32(0)}
	}
	packet, err = BuildLocalRoomCoinNotice(template, ^uint32(0), ^uint16(0), ^uint32(0), maxRows)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err = InspectLocalPacket(packet)
	if err != nil || int(binary.BigEndian.Uint16(decoded.Payload[4:6])) > ChatContentMaximum {
		t.Fatalf("maximum roster exceeds native wire limit: %v", err)
	}
	if _, err := BuildLocalRoomCoinNotice(template, 12, 3, 99, append(maxRows, RoomCoinNoticeRow{})); err == nil {
		t.Fatal("accepted oversized roster")
	}
}

func TestRoomCoinNoticeHandlesLegacyNickname(t *testing.T) {
	want, _ := encodeLegacyGBKText("甲 ?乙", PlayerNicknameSlotSize)
	if got := string(roomCoinNickname("甲\n💰乙")); got != string(want) {
		t.Fatalf("unexpected legacy nickname: %x", got)
	}
	if got := roomCoinNickname(strings.Repeat("a", 19) + "甲"); len(got) != 19 {
		t.Fatalf("truncated half a glyph: %x", got)
	}
	if got := roomCoinNickname(""); len(got) == 0 {
		t.Fatal("empty nickname")
	}
}
