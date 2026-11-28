package game

import (
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type RoomCoinNoticeRow struct {
	Nickname string
	Amount   uint32
}

// The event envelope is recognized by the shipped native private-notice queue.
// Each recipient gets a single TCP record containing the full room summary.
func BuildLocalRoomCoinNotice(template []byte, uin uint32, roomID uint16, gameID uint32, rows []RoomCoinNoticeRow) ([]byte, error) {
	if uin == 0 || roomID == 0 || gameID == 0 || len(rows) == 0 || len(rows) > MaxRoomSeatID {
		return nil, fmt.Errorf("invalid room coin notice identity or recipient count")
	}
	var message strings.Builder
	fmt.Fprintf(&message, "QQT_EVENT|%d|ROOM_COINS|%d|%d", uin, roomID, gameID)
	for _, row := range rows {
		fmt.Fprintf(&message, "|%d:%x", row.Amount, roomCoinNickname(row.Nickname))
	}
	if message.Len() > ChatContentMaximum {
		return nil, fmt.Errorf("room coin notice exceeds private queue size")
	}
	return BuildLocalRawSectionChatNotification(template, message.String())
}

func roomCoinNickname(name string) []byte {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
	if name == "" {
		name = "未命名玩家"
	}
	if encoded, err := encodeLegacyGBKText(name, PlayerNicknameSlotSize); err == nil {
		return encoded
	}
	// A legacy save can contain a longer or non-GBK name. Keep complete glyphs
	// and let the other players' receipt lines through.
	var out []byte
	encoder := simplifiedchinese.GBK.NewEncoder()
	for _, c := range name {
		glyph, err := encoder.Bytes([]byte(string(c)))
		if err != nil {
			glyph = []byte{'?'}
		}
		if len(out)+len(glyph) > PlayerNicknameSlotSize {
			break
		}
		out = append(out, glyph...)
	}
	return out
}
