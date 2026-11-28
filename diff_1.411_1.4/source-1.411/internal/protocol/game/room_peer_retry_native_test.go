package game

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Input to the original x86 QQTPPP pending-send loop and receive oracle. The
// pending-record virtual calls and final send sink are fixture boundaries;
// retry selection and serialization execute the real, hash-pinned DLL code.
func TestGameplayBatchNativeNPCRetryFixtures(t *testing.T) {
	type fixture struct {
		Name    string `json:"name"`
		GameID  uint32 `json:"game_id"`
		Batch   string `json:"batch"`
		Compact string `json:"compact"`
	}
	var fixtures []fixture
	for _, count := range []int{1, 4, 16} {
		movement := PlayerMove{PlayerID: 2, SeqReply: 3}
		for i := 0; i < count; i++ {
			movement.Entries = append(movement.Entries, PlayerMoveEntry{
				PlayerID: uint16(20001 + i), Move: PlayerMoveSequence{
					Sequence: 5, TimeStamp: 500, CurrentPosX: 100, CurrentPosY: 100,
					CornerPosX: 100, CornerPosY: 100, EndPosX: 140, EndPosY: 100,
					WalkAndDirection: 0x10, Speed: 5,
				},
			})
		}
		body, err := movement.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		pkg := GameplayDataPackage{PlayerID: 2, GameID: 77, Time: 500,
			MessageIndexes: []uint32{5}, Messages: []BattleMessageData{
				{Time: 500, DataID: uint32(PlayerMoveSchema), Sequence: 5, Data: body, GameTime: 500},
			}}
		compact, err := pkg.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		batch := GameplayBatch{GameID: 77, Entries: []GameplayBatchEntry{{Index: 1, Package: pkg}}}
		ciphertext, err := EncodeQQTPPPGameplayBatch(batch)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := DecodeQQTPPPGameplayBatch(ciphertext)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParsePlayerMove(decoded.Entries[0].Package.Messages[0].Data)
		if err != nil || len(got.Entries) != count || got.PlayerID != 2 || got.Entries[count-1].PlayerID != uint16(20000+count) {
			t.Fatalf("NPC movement changed: %+v, %v", got, err)
		}
		fixtures = append(fixtures, fixture{fmt.Sprintf("npc_count_%d", count), 77, hex.EncodeToString(ciphertext), hex.EncodeToString(compact)})
	}
	if directory := os.Getenv("QQT_NATIVE_PEER_FIXTURES"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		data, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "npc-retry-fixtures.json"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}
