package game

import (
	"encoding/binary"

	"qqtang/internal/protocol/qqtea"
)

// InspectWaitingRoomPeerPayload recognizes the two proven plaintext
// ROOM_MSG_DATA schemas on Type 2. They are not QQT_DATA_PACKAGE and therefore
// cannot be protected by DecodeQQTPPPGameplayBatch alone. Unknown/short opaque
// controls and successfully decoded encrypted traffic keep their own contract.
// A successful QQ-TEA decode is a format discriminator, never authentication.
func InspectWaitingRoomPeerPayload(payload []byte) (RoomFastEvent, bool, error) {
	if len(payload) < 6 {
		return RoomFastEvent{}, false, nil
	}
	id := RoomFastEventID(binary.BigEndian.Uint16(payload[4:6]))
	if id != RoomPlayerMoveInfoEvent && id != RoomPlayerPutBombEvent {
		return RoomFastEvent{}, false, nil
	}
	// Ciphertext can coincidentally contain a waiting-room schema at bytes 4..5.
	// In particular ACK-only ciphertext fails the gameplay-batch decoder.
	if len(payload) >= 16 && len(payload)%8 == 0 {
		if _, err := qqtea.Decrypt(payload, qqtpppGameplayKey); err == nil {
			return RoomFastEvent{}, false, nil
		}
	}
	event, err := ParseRoomMessageData(payload)
	return event, true, err
}
