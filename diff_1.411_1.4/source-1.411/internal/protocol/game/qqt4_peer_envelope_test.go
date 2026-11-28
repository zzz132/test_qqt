package game

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

func TestQQT4PeerEnvelopeClassification(t *testing.T) {
	valid := nativeMovementBatchPlaintext(t)
	compactTail := append(bytes.Clone(valid), 0)
	binary.BigEndian.PutUint16(compactTail[9:11], binary.BigEndian.Uint16(compactTail[9:11])+1)
	wrongToken := bytes.Clone(valid)
	wrongToken[1]++
	tooMany := bytes.Clone(valid)
	tooMany[0] = 255
	secondMissing := bytes.Clone(valid)
	secondMissing[0] = 2
	for _, tc := range []struct {
		name       string
		plain      []byte
		recognized bool
		invalid    bool
	}{
		{"captured_movement", valid, true, false},
		{"batch_tail", append(bytes.Clone(valid), 0), true, true},
		{"compact_tail", compactTail, true, true},
		{"missing_second", secondMissing, true, true},
		{"truncated_compact", bytes.Clone(valid[:len(valid)-1]), true, true},
		{"wrong_token", wrongToken, true, true},
		{"too_many", tooMany, true, true},
		{"missing_entry", []byte{1, 16, 0, 0, 0, 0, 0}, true, true},
		{"ack_window", []byte{0, 16, 0x12, 0x34, 0x56, 0x78, 0xff}, false, false},
		{"opaque_short", []byte{1, 2, 3}, false, false},
		{"empty_plain", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cipher, err := qqtea.EncryptWithReader(tc.plain, qqtpppGameplayKey, bytes.NewReader(make([]byte, 32)))
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(cipher)
			batch, recognized, err := InspectQQTPPPGameplayEnvelope(cipher)
			if recognized != tc.recognized || (err != nil) != tc.invalid {
				t.Fatalf("recognized=%t err=%v", recognized, err)
			}
			if !bytes.Equal(cipher, before) {
				t.Fatal("inspection changed ciphertext")
			}
			if recognized && err == nil && (batch.GameID != 16 || len(batch.Entries) != 1) {
				t.Fatalf("valid native batch lost: %+v", batch)
			}
		})
	}
	for _, opaque := range [][]byte{nil, {1, 2, 3, 4}, make([]byte, 16)} {
		if _, recognized, err := InspectQQTPPPGameplayEnvelope(opaque); recognized || err != nil {
			t.Fatalf("opaque control changed contract: recognized=%t err=%v", recognized, err)
		}
	}
}
