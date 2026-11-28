package game

import (
	"bytes"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

func TestQQT2FirstAckExactCodecClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plain []byte
		want  bool
	}{
		{"zero-window", []byte{0, 0, 0, 0, 0, 0, 0}, true},
		{"nonzero-window", []byte{0, 77, 0x12, 0x34, 0x13, 0x57, 0xa5}, true},
		{"unrelated-token", []byte{0, 255, 255, 255, 0, 0, 255}, true},
		{"short", []byte{0, 77, 0, 1, 0, 1}, false},
		{"trailing", []byte{0, 77, 0, 1, 0, 1, 0, 1}, false},
		{"one-entry-without-body", []byte{1, 77, 0, 1, 0, 1, 0}, false},
		{"empty", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := qqtea.EncryptWithReader(tc.plain, qqtpppGameplayKey, bytes.NewReader(make([]byte, 16)))
			if err != nil {
				t.Fatal(err)
			}
			before := bytes.Clone(wire)
			if got := IsQQTPPPExactAck(wire); got != tc.want {
				t.Fatalf("exact ACK=%v want %v", got, tc.want)
			}
			if !bytes.Equal(wire, before) {
				t.Fatal("classifier rewrote ciphertext")
			}
			if tc.want {
				if _, ready, err := InspectQQTPPPGameplayEnvelope(wire); ready || err != nil {
					t.Fatalf("existing ACK contract changed: %v/%v", ready, err)
				}
			}
		})
	}
	for _, wire := range [][]byte{nil, {1, 2, 3}, make([]byte, 16), make([]byte, 17)} {
		if IsQQTPPPExactAck(wire) {
			t.Fatal("non-QQTEA data classified as exact ACK")
		}
	}
}
