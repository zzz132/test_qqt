package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// These are synthetic protocol inputs for the existing loopback fixture.
// No sample executable, native client process or public endpoint is used.
func TestQQT4RelayEnvelopeCannotHideSceneLeave(t *testing.T) {
	type nativeCase struct {
		Name    string `json:"name"`
		GameID  uint32 `json:"game_id"`
		Batch   string `json:"batch"`
		Compact string `json:"compact"`
	}
	var nativeCases []nativeCase
	for _, tc := range []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"batch_trailing_byte", func(p []byte) []byte { return append(p, 0) }},
		{"compact_trailing_byte", func(p []byte) []byte {
			binary.BigEndian.PutUint16(p[9:11], binary.BigEndian.Uint16(p[9:11])+1)
			return append(p, 0)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := qqt4LeaveFixture(t)
			good, _ := qqt4LeaveBatch(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb))
			f.send(t, good, 10)
			f.read(t, good, true)
			bad, _ := qqt4LeaveBatch(t, 1, game.BattleMessageData{DataID: game.NotifyPlayerLeave, Sequence: 6, Data: qqt4ForgedLeaveBody(2)})
			plain, err := qqtea.Decrypt(bad, []byte("qqt is the best!"))
			if err != nil {
				t.Fatal(err)
			}
			// A fresh original receiver starts at batch index 1. Inner gameplay
			// message indexes and the outer UDP sequence are separate domains.
			binary.BigEndian.PutUint16(plain[7:9], 1)
			plain = tc.mutate(plain)
			bad, err = qqtea.EncryptWithReader(plain, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := game.DecodeQQTPPPGameplayBatch(bad); err == nil {
				t.Fatal("fixture must fail the strict inspection decoder")
			}
			length := int(binary.BigEndian.Uint16(plain[9:11]))
			nativeCases = append(nativeCases, nativeCase{Name: tc.name, GameID: 77, Batch: hex.EncodeToString(bad), Compact: hex.EncodeToString(plain[11 : 11+length])})
			f.send(t, bad, 11)
			f.read(t, bad, false)
			f.server.roomPeerUDPMu.Lock()
			high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
			f.server.roomPeerUDPMu.Unlock()
			if high != 10 {
				t.Fatalf("malformed envelope changed output high-water to %d", high)
			}
			f.send(t, good, 11)
			f.read(t, good, true)
		})
	}
	// Explicit test-only artifact, consumed by a separate pinned x86 receiver
	// oracle. Ordinary runs do not write outside testing's own temp paths.
	if path := os.Getenv("QQT4_RELAY_ENVELOPE_FIXTURES"); path != "" {
		data, err := json.MarshalIndent(nativeCases, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQQT4RelayEnvelopeControlsAndRejectionBurstContinue(t *testing.T) {
	f, _ := qqt4LeaveFixture(t)
	good, _ := qqt4LeaveBatch(t, 1, qqt2AuthorityBomb(t, 1, game.PlayerUseBomb))
	f.send(t, good, 10)
	f.read(t, good, true)
	bad, err := qqtea.EncryptWithReader([]byte{1, 77, 0, 0, 0, 0, 0}, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.log.Reset()
	for range 1000 {
		f.send(t, bad, 11)
	}
	f.read(t, nil, false)
	if bytes.Count(f.log.Bytes(), []byte{'\n'}) > 2 || !bytes.Contains(f.log.Bytes(), []byte("invalid_gameplay_envelope")) {
		t.Fatal("malformed envelope diagnostics were missing or unbounded")
	}
	f.server.roomPeerUDPMu.Lock()
	high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
	f.server.roomPeerUDPMu.Unlock()
	if high != 10 {
		t.Fatalf("rejected burst consumed output sequence %d", high)
	}
	ack, err := qqtea.EncryptWithReader([]byte{0, 77, 0, 1, 0, 7, 0x93}, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range [][]byte{ack, {1, 2, 3, 4}, good, good} {
		sequence := uint32(11 + i)
		if i == 3 {
			sequence-- // Legitimate repeat retains identical outer sequence.
		}
		f.send(t, payload, sequence)
		f.read(t, payload, true)
	}
}
