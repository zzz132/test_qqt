package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"qqtang/internal/protocol/qqtea"
)

// This captured PLAYER_MOVE also runs through the original QQTPPP.dll in
// scripts/verify-native-room-peer-receive.py. Its native seven-byte header is
// 01 10 0000 0000 00, not count + a four-byte GameID + FirstIndex.
const nativeMovementBatchHex = "55a8ae5212d5e6c1530f2b44a83022fc69454c0dfbc6eba4de36228d7b7cfe652329225fa074dfcf660dae2289252571a6865030142e7099dc56623c8006353307c1914f8dab84772f3dec0c697e35dc62895e75d8cf2702"

func nativeMovementBatchPlaintext(t *testing.T) []byte {
	t.Helper()
	ciphertext, err := hex.DecodeString(nativeMovementBatchHex)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := qqtea.Decrypt(ciphertext, qqtpppGameplayKey)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plaintext[:7], []byte{1, 16, 0, 0, 0, 0, 0}) {
		t.Fatalf("captured native header = %x", plaintext[:7])
	}
	return plaintext
}

func TestParseGameplayBatchNativeACKWindowDoesNotChangeGameID(t *testing.T) {
	plaintext := nativeMovementBatchPlaintext(t)
	copy(plaintext[:7], []byte{1, 16, 0x12, 0x34, 0x13, 0x57, 0xa5})
	batch, err := ParseGameplayBatch(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if batch.GameID != 16 || batch.GameToken != 16 || batch.AckFirstIndex != 0x1234 || batch.AckLastIndex != 0x1357 || batch.AckMask != 0xa5 {
		t.Fatalf("native ACK header was not preserved: %+v", batch)
	}
}

func TestGameplayBatchNativeGameIDAndACKInterop(t *testing.T) {
	type fixture struct {
		Name    string `json:"name"`
		GameID  uint32 `json:"game_id"`
		Batch   string `json:"batch"`
		Compact string `json:"compact"`
		Header  string `json:"header"`
	}
	var fixtures []fixture
	for _, gameID := range []uint32{16, 255, 256, 257, 65535, 65536, 0x12345678} {
		t.Run(fmt.Sprint(gameID), func(t *testing.T) {
			// Patch the full GameID of a captured compact package independently
			// of the encoder, retaining its authentic movement event bytes.
			plaintext := nativeMovementBatchPlaintext(t)
			header := []byte{1, byte(gameID), 0, 1, 0, 7, 0x93}
			copy(plaintext[:7], header)
			binary.BigEndian.PutUint32(plaintext[11+6:11+10], gameID)
			batch, err := ParseGameplayBatch(plaintext)
			if err != nil {
				t.Fatal(err)
			}
			if batch.GameID != gameID {
				t.Fatalf("game = %d, want %d", batch.GameID, gameID)
			}
			encoded, err := EncodeQQTPPPGameplayBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			got, err := qqtea.Decrypt(encoded, qqtpppGameplayKey)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, plaintext) {
				t.Fatalf("native wire changed\n got %x\nwant %x", got, plaintext)
			}
			fixtures = append(fixtures, fixture{Name: fmt.Sprintf("game_%d_with_ack", gameID), GameID: gameID, Batch: hex.EncodeToString(encoded), Compact: hex.EncodeToString(plaintext[11:]), Header: hex.EncodeToString(header)})
		})
	}
	// Optional artifact for the independent native x86 receiver oracle. Normal
	// test runs write nothing outside t.TempDir; production has no such switch.
	if directory := os.Getenv("QQT_NATIVE_PEER_FIXTURES"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "batch-fixtures.json"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGameplayBatchRejectsMixedGameAndWrongNativeToken(t *testing.T) {
	plaintext := nativeMovementBatchPlaintext(t)
	plaintext[1]++
	if _, err := ParseGameplayBatch(plaintext); err == nil {
		t.Fatal("wrong native game token accepted")
	}
	plaintext = nativeMovementBatchPlaintext(t)
	plaintext[0] = 2
	other := append([]byte(nil), plaintext[7:]...)
	binary.BigEndian.PutUint32(other[4+6:4+10], 272) // Same low-byte token, different full match.
	if _, err := ParseGameplayBatch(append(plaintext, other...)); err == nil {
		t.Fatal("mixed full game IDs accepted")
	}
	plaintext = nativeMovementBatchPlaintext(t)
	batch, err := ParseGameplayBatch(plaintext)
	if err != nil {
		t.Fatal(err)
	}
	batch.GameID = 272
	if _, err := EncodeQQTPPPGameplayBatch(batch); err == nil {
		t.Fatal("encoder accepted mixed game IDs")
	}
}
