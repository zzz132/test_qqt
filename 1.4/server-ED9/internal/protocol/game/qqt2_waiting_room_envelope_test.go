package game

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

func TestDeliveryReviewR7GameplayTimestampCollision(t *testing.T) {
	for _, marker := range []RoomFastEventID{RoomPlayerMoveInfoEvent, RoomPlayerPutBombEvent} {
		for _, empty := range []bool{false, true} {
			plain := nativeMovementBatchPlaintext(t)
			if empty {
				plain = []byte{1, 16, 0x12, 0x34, 0x56, 0x78, 0xa5, 0, 1, 0, 11, 0, 1, 0, 0, 0, 0, 0, 0, 0, 16, 0}
			}
			// A valid gameplay timestamp can have low16 == a waiting schema.
			binary.BigEndian.PutUint16(plain[15:17], uint16(marker))
			cipher, err := qqtea.EncryptWithReader(plain, qqtpppGameplayKey, bytes.NewReader(make([]byte, 32)))
			if err != nil {
				t.Fatal(err)
			}
			batch, recognized, err := InspectQQTPPPGameplayEnvelope(cipher)
			if err != nil || !recognized || batch.GameID != 16 || len(batch.Entries) != 1 {
				t.Fatalf("marker=%x empty=%t recognized=%t game=%d err=%v", marker, empty, recognized, batch.GameID, err)
			}
		}
	}
}
