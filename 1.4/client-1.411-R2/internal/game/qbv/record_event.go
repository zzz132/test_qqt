package qbv

import (
	"fmt"
	"math"

	"qqtang/internal/protocol/game"
)

// EventFromBattleMessage mirrors the original 0x5F2DE2 -> 0x5F2F2B copy/write
// path, with explicit size/ID validation instead of native truncation. The
// payload is owned by the result so network scratch buffers can be reused.
//
// Time is the child message's simulation clock. Sequence, GameTime and Flag
// remain exact, including zeros and nonmonotonic values. Outer package time,
// sender identity/indexes and trusted stage/epoch must be journaled separately;
// this conversion neither authenticates them nor proves capture completeness.
func EventFromBattleMessage(message game.BattleMessageData) (Event, error) {
	if message.DataID > math.MaxUint16 {
		return Event{}, fmt.Errorf("QBV native event schema 0x%X exceeds uint16", message.DataID)
	}
	if len(message.Data) > NativeMaxEventDataSize {
		return Event{}, fmt.Errorf("QBV native event payload %d exceeds %d", len(message.Data), NativeMaxEventDataSize)
	}
	return Event{
		TimeMS: message.Time,
		Schema: uint16(message.DataID),
		Data:   append([]byte(nil), message.Data...),
		Opaque: [3]uint32{message.Sequence, message.GameTime, message.Flag},
	}, nil
}
