package game

import (
	"encoding/binary"
	"fmt"

	"qqtang/internal/protocol/qqtea"
)

// InspectQQTPPPWaitingRoomBatch recognizes the known ROOM_MSG_DATA entries
// inside the ordinary QQTPPP indexed envelope. The transport envelope is also
// used outside gameplay; it is not by itself a 0x0FBD schema discriminator.
// This function does not authorize a sender or change indices, ACKs or bytes.
// Callers must enforce the current room phase and every event's seat owner.
func InspectQQTPPPWaitingRoomBatch(ciphertext []byte) ([]RoomFastEvent, bool, error) {
	plain, err := qqtea.Decrypt(ciphertext, qqtpppGameplayKey)
	if err != nil || len(plain) < 17 || plain[0] == 0 {
		return nil, false, nil
	}
	id := RoomFastEventID(binary.BigEndian.Uint16(plain[15:17]))
	if id != RoomPlayerMoveInfoEvent && id != RoomPlayerPutBombEvent {
		return nil, false, nil
	}
	events, err := parseQQTPPPWaitingRoomBatch(plain)
	return events, true, err
}

// An alternative to ParseGameplayBatch only when the entire nonempty batch
// has the exact known waiting-room form. Unknown entries, mixed formats,
// partial entries, wrong body sizes and trailing bytes cannot enter this path.
func parseQQTPPPWaitingRoomBatch(plain []byte) ([]RoomFastEvent, error) {
	if len(plain) < 7 {
		return nil, fmt.Errorf("waiting-room batch header is truncated")
	}
	count := int(plain[0])
	if count == 0 || count > maxQQTPPPGameplayBatchEntries {
		return nil, fmt.Errorf("waiting-room batch count %d is outside 1..%d", count, maxQQTPPPGameplayBatchEntries)
	}
	events := make([]RoomFastEvent, 0, count)
	at := 7
	for index := 0; index < count; index++ {
		if len(plain)-at < 4 {
			return nil, fmt.Errorf("waiting-room batch entry %d header is truncated", index)
		}
		size := int(binary.BigEndian.Uint16(plain[at+2 : at+4]))
		at += 4
		if size == 0 || size > len(plain)-at {
			return nil, fmt.Errorf("waiting-room batch entry %d length %d is invalid", index, size)
		}
		event, err := ParseRoomMessageData(plain[at : at+size])
		if err != nil {
			return nil, fmt.Errorf("waiting-room batch entry %d: %w", index, err)
		}
		expected := 0
		switch event.DataID {
		case RoomPlayerMoveInfoEvent:
			expected = 17
		case RoomPlayerPutBombEvent:
			expected = 9
		default:
			return nil, fmt.Errorf("waiting-room batch entry %d schema 0x%04X is unsupported", index, uint16(event.DataID))
		}
		if len(event.Data) != expected {
			return nil, fmt.Errorf("waiting-room batch entry %d schema 0x%04X body length %d, want %d", index, uint16(event.DataID), len(event.Data), expected)
		}
		events = append(events, event)
		at += size
	}
	if at != len(plain) {
		return nil, fmt.Errorf("waiting-room batch has %d trailing bytes", len(plain)-at)
	}
	return events, nil
}
