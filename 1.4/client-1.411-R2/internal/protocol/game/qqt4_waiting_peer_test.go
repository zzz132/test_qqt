package game

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

func TestQQT4WaitingRoomClassifierPreservesEncryptedACKCollision(t *testing.T) {
	// Fixed entropy produces genuine encrypted ACK bytes 4..5 == 0x0BB9.
	// Classifying those ciphertext bytes as a raw room header breaks ACKs.
	entropy := []byte{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0}
	plain := []byte{0, 77, 0, 1, 0, 7, 0x93}
	cipher, err := qqtea.EncryptWithReader(plain, qqtpppGameplayKey, bytes.NewReader(entropy))
	if err != nil {
		t.Fatal(err)
	}
	if binary.BigEndian.Uint16(cipher[4:6]) != uint16(RoomPlayerPutBombEvent) {
		t.Fatal("fixture lost schema collision")
	}
	before := bytes.Clone(cipher)
	if _, recognized, err := InspectWaitingRoomPeerPayload(cipher); recognized || err != nil {
		t.Fatalf("encrypted ACK misclassified: %t %v", recognized, err)
	}
	decoded, err := qqtea.Decrypt(cipher, qqtpppGameplayKey)
	if err != nil || !bytes.Equal(decoded, plain) || !bytes.Equal(before, cipher) {
		t.Fatal("ACK changed")
	}
}

func TestQQT4WaitingRoomClassifierBounds(t *testing.T) {
	for n := 0; n < 12; n++ {
		payload := make([]byte, n)
		if n >= 6 {
			binary.BigEndian.PutUint16(payload[4:6], uint16(RoomPlayerPutBombEvent))
		}
		_, recognized, err := InspectWaitingRoomPeerPayload(payload)
		if recognized != (n >= 6) || (err != nil) != (n >= 6) {
			t.Fatalf("length %d recognized=%t err=%v", n, recognized, err)
		}
	}
	body := make([]byte, 21)
	binary.BigEndian.PutUint16(body[4:6], uint16(RoomPlayerPutBombEvent))
	binary.BigEndian.PutUint16(body[6:8], 0xffff)
	if _, recognized, err := InspectWaitingRoomPeerPayload(body); !recognized || err == nil {
		t.Fatal("oversized declared body accepted")
	}
	// An unrelated schema is still opaque; the guard is not a new protocol allowlist.
	binary.BigEndian.PutUint16(body[4:6], 0x1000)
	if _, recognized, err := InspectWaitingRoomPeerPayload(body); recognized || err != nil {
		t.Fatal("unknown schema contract changed")
	}
}
