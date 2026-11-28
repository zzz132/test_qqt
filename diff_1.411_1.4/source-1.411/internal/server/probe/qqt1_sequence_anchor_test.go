package probe

import (
	"bytes"
	"reflect"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// This fixture exercises only the ordinary anchor/codec. It does not invoke
// the gameplay handler or business consumers, and is not full-scene evidence.
func qqt1AnchorBatch(t *testing.T, gameID uint32) []byte {
	t.Helper()
	move, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1, Move: game.PlayerMoveSequence{
		Sequence: 3, TimeStamp: 100, CurrentPosX: 40, CurrentPosY: 80,
		CornerPosX: 40, CornerPosY: 80, EndPosX: 40, EndPosY: 80, WalkAndDirection: 0x10, Speed: 5,
	}}}}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	batch, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: gameID, AckFirstIndex: 0x120, AckLastIndex: 0x128, AckMask: 0x5a, Entries: []game.GameplayBatchEntry{{Index: 1,
		Package: game.GameplayDataPackage{PlayerID: 1, Time: 100, GameID: gameID, MessageIndexes: []uint32{1},
			Messages: []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 3, GameTime: 100, Data: move}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return batch
}

func TestQQT1SequenceAnchorRejectsKnownOldInitialAndReregisteredBatch(t *testing.T) {
	const uin uint32 = 1_000_001
	for _, reregister := range []bool{false, true} {
		t.Run(map[bool]string{false: "first-presence", true: "reregistered-presence"}[reregister], func(t *testing.T) {
			server := &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{}}
			if reregister {
				server.roomPeerUDPSequences[uin] = &roomPeerUDPSequence{Generation: 2, GameID: 77, Active: false, HasOutput: true, OutputHighWater: 500}
			}
			server.roomPeerUDPMu.Lock()
			server.beginRoomPeerUDPSequenceGenerationLocked(uin, 10)
			server.roomPeerUDPMu.Unlock()
			before := *server.roomPeerUDPSequences[uin]
			old := qqt1AnchorBatch(t, 77)
			unchanged := bytes.Clone(old)
			// 77 and 333 share the native one-byte token. Require full GameID.
			if batch, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, old); err == nil || ready || batch.GameID != 77 {
				t.Fatalf("old full GameID became eligible for current anchor: batch=%+v ready=%v err=%v", batch, ready, err)
			}
			if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[uin]) || !bytes.Equal(old, unchanged) {
				t.Fatal("rejected packet changed sequence state or ciphertext")
			}
			current := qqt1AnchorBatch(t, 333)
			if batch, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, current); err != nil || !ready || batch.GameID != 333 || batch.AckFirstIndex != 0x120 || batch.AckLastIndex != 0x128 || batch.AckMask != 0x5a {
				t.Fatalf("current full GameID failed inspection: ready=%v err=%v", ready, err)
			}
			first, err := server.normalizeRoomPeerUDPPacketNumberForGame(uin, 1, 333)
			if err != nil || first.Normalized != before.OutputHighWater+1 || first.PreviouslySeen {
				t.Fatalf("current anchor = %+v, err=%v", first, err)
			}
			// Legitimate native retries remain eligible and retain their mapping.
			if _, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, current); err != nil || ready {
				t.Fatalf("established-round packet was newly decoded or rejected: %v/%v", ready, err)
			}
			retry, err := server.normalizeRoomPeerUDPPacketNumberForGame(uin, 1, 333)
			if err != nil || !retry.PreviouslySeen || retry.Normalized != first.Normalized {
				t.Fatalf("native retry mapping = %+v, err=%v", retry, err)
			}
		})
	}
}

func TestQQT1SequenceAnchorPreservesUnidentifiableInitialBatches(t *testing.T) {
	const uin uint32 = 1_000_001
	key := []byte("qqt is the best!")
	current, err := qqtea.Decrypt(qqt1AnchorBatch(t, 333), key)
	if err != nil {
		t.Fatal(err)
	}
	old, err := qqtea.Decrypt(qqt1AnchorBatch(t, 77), key)
	if err != nil {
		t.Fatal(err)
	}
	wrongToken := bytes.Clone(current)
	wrongToken[1]++
	mixed := bytes.Clone(current)
	mixed[0] = 2
	mixed = append(mixed, old[7:]...)
	for name, plaintext := range map[string][]byte{
		"wrong-token":         wrongToken,
		"mixed-full-game-ids": mixed,
		"truncated-entry":     current[:len(current)-1],
		"trailing-data":       append(bytes.Clone(current), 0xff),
		"count-zero":          {0, 77, 1, 0x20, 1, 0x28, 0x5a},
	} {
		t.Run(name, func(t *testing.T) {
			payload, err := qqtea.Encrypt(plaintext, key)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := game.DecodeQQTPPPGameplayBatch(payload); err == nil {
				t.Fatal("fixture unexpectedly carried a fully valid game ID")
			}
			server := &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{uin: {Generation: 1, Active: true, HasOutput: true, OutputHighWater: 10}}}
			before := *server.roomPeerUDPSequences[uin]
			unchanged := bytes.Clone(payload)
			if _, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, payload); ready || err != nil {
				t.Fatal("unidentifiable initial batch received a new rejection", ready, err)
			}
			if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[uin]) || !bytes.Equal(payload, unchanged) {
				t.Fatal("inspection modified an unidentifiable packet")
			}
		})
	}
}

func TestQQT1SequenceAnchorRetainsExistingStrictRoundChange(t *testing.T) {
	const uin uint32 = 1_000_001
	for name, payload := range map[string][]byte{"old-same-token": qqt1AnchorBatch(t, 77), "opaque": {1, 2, 3}, "current": qqt1AnchorBatch(t, 333)} {
		t.Run(name, func(t *testing.T) {
			server := &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{uin: {Generation: 2, GameID: 77, Active: true, HasOutput: true, OutputHighWater: 500}}}
			before := *server.roomPeerUDPSequences[uin]
			_, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, payload)
			if name == "current" {
				if err != nil || !ready {
					t.Fatal("current round failed existing strict inspection", ready, err)
				}
			} else if err == nil || ready {
				t.Fatal("existing strict cross-round rejection disappeared", ready, err)
			}
			if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[uin]) {
				t.Fatal("inspection changed the old round state")
			}
		})
	}
}

func TestQQT1SequenceAnchorDoesNotInventMissingSessionIdentity(t *testing.T) {
	const uin uint32 = 1_000_001
	for name, server := range map[string]*Server{
		"missing-presence":  {},
		"inactive-presence": {roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{uin: {GameID: 77, Active: false, HasOutput: true}}},
		"no-current-game":   {roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{uin: {GameID: 77, Active: true, HasOutput: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			current := uint32(333)
			if name == "no-current-game" {
				current = 0
			}
			if _, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, current, qqt1AnchorBatch(t, 77)); ready || err != nil {
				t.Fatal("inspection invented a presence or current game", ready, err)
			}
		})
	}
}

func TestQQT1SequenceAnchorPreservesOpaqueInitialAndEstablishedPackets(t *testing.T) {
	const uin uint32 = 1_000_001
	ack, err := qqtea.Encrypt([]byte{0, 77, 0, 1, 0, 1, 0}, []byte("qqt is the best!"))
	if err != nil {
		t.Fatal(err)
	}
	for _, previous := range []uint32{0, 333} {
		for name, payload := range map[string][]byte{"ack-only": ack, "opaque": {1, 2, 3}, "old-after-anchor": qqt1AnchorBatch(t, 77)} {
			if previous == 0 && name == "old-after-anchor" {
				continue // Verified stale initial data belongs to the rejection test.
			}
			t.Run(name+map[uint32]string{0: "-initial", 333: "-established"}[previous], func(t *testing.T) {
				server := &Server{roomPeerUDPSequences: map[uint32]*roomPeerUDPSequence{uin: {Generation: 1, GameID: previous, Active: true, HasOutput: true, OutputHighWater: 10}}}
				before := *server.roomPeerUDPSequences[uin]
				unchanged := bytes.Clone(payload)
				if _, ready, err := server.inspectRoomPeerUDPSequenceAnchor(uin, 333, payload); err != nil || ready {
					t.Fatalf("opaque/native ACK/established payload rejected or decoded: ready=%v err=%v", ready, err)
				}
				if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[uin]) || !bytes.Equal(payload, unchanged) {
					t.Fatal("inspection mutated opaque packet or state")
				}
			})
		}
	}
}
