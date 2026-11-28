package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

// The pinned original QQTEncoder emits this exact 11-byte object for zero
// business messages. It is still an indexed QQTPPP entry, not an absent batch.
func TestQQT2EmptyPeerPackageNativeWireContract(t *testing.T) {
	wire := []byte{0, 2, 0x11, 0x22, 0x33, 0x44, 0, 0, 0, 77, 0}
	p, err := ParseGameplayDataPackage(wire)
	if err != nil {
		t.Fatalf("original encoder's empty package rejected: %v", err)
	}
	if p.PlayerID != 2 || p.Time != 0x11223344 || p.GameID != 77 || len(p.Messages) != 0 || len(p.MessageIndexes) != 0 {
		t.Fatalf("empty package changed identity or invented messages: %+v", p)
	}
	encoded, err := p.MarshalNetworkBinary()
	if err != nil || !bytes.Equal(encoded, wire) {
		t.Fatalf("empty package round trip=%x err=%v", encoded, err)
	}
	plain := []byte{1, 77, 0, 9, 0, 12, 0x93, 0, 1, 0, 11}
	plain = append(plain, wire...)
	cipher, err := qqtea.EncryptWithReader(plain, qqtpppGameplayKey, bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	b, recognized, err := InspectQQTPPPGameplayEnvelope(cipher)
	if err != nil || !recognized || b.GameID != 77 || len(b.Entries) != 1 || b.Entries[0].Index != 1 || b.AckFirstIndex != 9 || b.AckLastIndex != 12 || b.AckMask != 0x93 {
		t.Fatalf("indexed empty package / ACK window lost: %+v recognized=%t err=%v", b, recognized, err)
	}
	if GameplayBatchIsMovementOnly(b) {
		t.Fatal("empty package is not a movement sample")
	}
	// Optional, explicit offline-receiver input; never written in normal runs.
	if path := os.Getenv("QQT_EMPTY_PEER_FIXTURE"); path != "" {
		binary.BigEndian.PutUint16(plain[7:9], 2)
		second, err := qqtea.EncryptWithReader(plain, qqtpppGameplayKey, bytes.NewReader(make([]byte, 32)))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(map[string]any{"game_id": 77, "compact": hex.EncodeToString(wire), "first": hex.EncodeToString(cipher), "second": hex.EncodeToString(second)})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQQT2EmptyPeerPackageStillRejectsMalformed(t *testing.T) {
	valid := []byte{0, 2, 0x11, 0x22, 0x33, 0x44, 0, 0, 0, 77, 0}
	for _, name := range []string{"truncated", "tail", "player_zero", "game_zero", "count_65", "missing_message"} {
		t.Run(name, func(t *testing.T) {
			p := bytes.Clone(valid)
			switch name {
			case "truncated":
				p = p[:10]
			case "tail":
				p = append(p, 0)
			case "player_zero":
				binary.BigEndian.PutUint16(p, 0)
			case "game_zero":
				binary.BigEndian.PutUint32(p[6:], 0)
			case "count_65":
				p[10] = 65
			case "missing_message":
				p[10] = 1
			}
			if _, err := ParseGameplayDataPackage(p); err == nil {
				t.Fatal("malformed compact package accepted")
			}
		})
	}
	if _, err := (GameplayDataPackage{PlayerID: 2, GameID: 77, MessageIndexes: []uint32{1}}).MarshalNetworkBinary(); err == nil {
		t.Fatal("orphan index encoded")
	}
}
