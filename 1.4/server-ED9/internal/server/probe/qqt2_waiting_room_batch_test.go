package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Synthetic ordinary protocol input. No native module or player data is loaded.
func deliveryR7WaitingCompact(t *testing.T, id game.RoomFastEventID, seat byte) []byte {
	t.Helper()
	size := 17
	if id == game.RoomPlayerPutBombEvent {
		size = 9
	}
	body := make([]byte, size)
	body[0] = seat
	compact, err := (game.RoomFastEvent{Time: 0x12345678, DataID: id, Sequence: 5, Data: body}).MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	return compact
}

func deliveryR7IndexedPlain(compacts ...[]byte) []byte {
	// Real QQTPPP outer framing, built independently of the gameplay encoder.
	// Nonzero ACK bounds/bitmap and wrapping entry indexes must remain exact.
	plain := []byte{byte(len(compacts)), 77, 0x12, 0x34, 0x56, 0x78, 0xa5}
	for index, compact := range compacts {
		plain = binary.BigEndian.AppendUint16(plain, uint16(65535+index))
		plain = binary.BigEndian.AppendUint16(plain, uint16(len(compact)))
		plain = append(plain, compact...)
	}
	return plain
}

func deliveryR7Cipher(t *testing.T, plain []byte) []byte {
	t.Helper()
	cipher, err := qqtea.EncryptWithReader(plain, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func TestDeliveryReviewR7WaitingShapes(t *testing.T) {
	for _, id := range []game.RoomFastEventID{game.RoomPlayerMoveInfoEvent, game.RoomPlayerPutBombEvent} {
		t.Run(fmt.Sprintf("schema_%04x", id), func(t *testing.T) {
			compact := deliveryR7WaitingCompact(t, id, 0)
			if _, err := game.ParseRoomMessageData(compact); err != nil {
				t.Fatal(err)
			}
			_, err := game.ParseGameplayDataPackage(compact)
			want := fmt.Sprintf("0x0FBD has %d trailing bytes", len(compact)-11)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err=%v want=%q", err, want)
			}
			t.Logf("ROOM_MSG_DATA schema=%04x compact_length=%d gameplay_misparse=%v", id, len(compact), err)
		})
	}
}

func TestDeliveryReviewR7IndexedWaitingRealUDP(t *testing.T) {
	move := deliveryR7WaitingCompact(t, game.RoomPlayerMoveInfoEvent, 0)
	bomb := deliveryR7WaitingCompact(t, game.RoomPlayerPutBombEvent, 0)
	for _, tc := range []struct {
		name     string
		compacts [][]byte
	}{
		{"move_18_trailing", [][]byte{move}},
		{"bomb_10_trailing", [][]byte{bomb}},
		{"move_then_bomb_ack", [][]byte{move, bomb}},
		{"bomb_then_move_ack", [][]byte{bomb, move}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			f.send(t, move, 10)
			f.read(t, move, true)
			cipher := deliveryR7Cipher(t, deliveryR7IndexedPlain(tc.compacts...))
			f.send(t, cipher, 11)
			t.Log(f.log.String())
			f.read(t, cipher, true)
			f.send(t, cipher, 11)
			f.read(t, cipher, true)
		})
	}
}

func TestDeliveryReviewR7IndexedWaitingRejectControls(t *testing.T) {
	move := deliveryR7WaitingCompact(t, game.RoomPlayerMoveInfoEvent, 0)
	bomb := deliveryR7WaitingCompact(t, game.RoomPlayerPutBombEvent, 0)
	other := deliveryR7WaitingCompact(t, game.RoomPlayerMoveInfoEvent, 1)
	wrongBody := bytes.Clone(bomb)
	wrongBody = append(wrongBody, make([]byte, 8)...)
	binary.BigEndian.PutUint16(wrongBody[6:8], 17)
	declared := bytes.Clone(move)
	binary.BigEndian.PutUint16(declared[6:8], 0xffff)
	empty, err := (game.GameplayDataPackage{PlayerID: 1, GameID: 77}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		plain []byte
	}{
		{"other_seat", deliveryR7IndexedPlain(other)},
		{"second_other_seat", deliveryR7IndexedPlain(move, other)},
		{"bomb_wrong_size", deliveryR7IndexedPlain(wrongBody)},
		{"declared_ffff", deliveryR7IndexedPlain(declared)},
		{"compact_tail", deliveryR7IndexedPlain(append(bytes.Clone(move), 0))},
		{"batch_tail", append(deliveryR7IndexedPlain(move), 0)},
		{"truncated_compact", deliveryR7IndexedPlain(move[:len(move)-1])},
		{"mixed_waiting_gameplay", deliveryR7IndexedPlain(move, empty)},
		{"mixed_gameplay_waiting", deliveryR7IndexedPlain(empty, move)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			f.send(t, move, 10)
			f.read(t, move, true)
			cipher := deliveryR7Cipher(t, tc.plain)
			f.send(t, cipher, 11)
			f.read(t, cipher, false)
			f.server.roomPeerUDPMu.Lock()
			high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
			f.server.roomPeerUDPMu.Unlock()
			if high != 10 {
				t.Fatalf("rejected input consumed sequence: %d", high)
			}
			f.send(t, move, 11)
			f.read(t, move, true)
		})
	}
}

func TestDeliveryReviewR7IndexedWaitingPhaseBoundary(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		t.Run(fmt.Sprintf("indexed_%t", indexed), func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			compact := deliveryR7WaitingCompact(t, game.RoomPlayerMoveInfoEvent, 0)
			f.send(t, compact, 10)
			f.read(t, compact, true)
			state, ok := f.server.worldState().Room(7)
			if !ok {
				t.Fatal("fixture room is absent")
			}
			if _, err := state.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			payload := compact
			if indexed {
				payload = deliveryR7Cipher(t, deliveryR7IndexedPlain(compact))
			}
			f.send(t, payload, 11)
			f.read(t, payload, false)
			f.server.roomPeerUDPMu.Lock()
			high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
			f.server.roomPeerUDPMu.Unlock()
			if high != 10 {
				t.Fatalf("phase rejection consumed sequence: %d", high)
			}
		})
	}
}

func TestDeliveryReviewR7WaitingAcrossRoundsSameSocket(t *testing.T) {
	for _, clearProjection := range []bool{true, false} {
		t.Run(fmt.Sprintf("session_cleared_%t", clearProjection), func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			state, ok := f.server.worldState().Room(7)
			if !ok {
				t.Fatal("fixture room is absent")
			}
			gameWire := func(gameID uint32) []byte {
				wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{
					GameID: gameID, AckFirstIndex: 0x1234, AckLastIndex: 0x5678, AckMask: 0xa5,
					Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: 1, GameID: gameID}}},
				})
				if err != nil {
					t.Fatal(err)
				}
				return wire
			}
			if _, err := state.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			f.sender.CurrentGameID, f.peer.CurrentGameID = 77, 77
			first := gameWire(77)
			f.send(t, first, 50)
			f.read(t, first, true)
			if _, err := state.BeginSettlement(77); err != nil {
				t.Fatal(err)
			}
			if _, err := state.CompleteMatch(77); err != nil {
				t.Fatal(err)
			}
			if clearProjection {
				f.sender.CurrentGameID, f.peer.CurrentGameID = 0, 0
				f.sender.CurrentStageGameID, f.peer.CurrentStageGameID = 0, 0
			}
			move := deliveryR7WaitingCompact(t, game.RoomPlayerMoveInfoEvent, 0)
			bomb := deliveryR7WaitingCompact(t, game.RoomPlayerPutBombEvent, 0)
			waiting := deliveryR7Cipher(t, deliveryR7IndexedPlain(move, bomb))
			f.send(t, waiting, 51)
			t.Log(f.log.String())
			f.read(t, waiting, true)
			f.send(t, waiting, 51)
			f.read(t, waiting, true)
			if _, err := state.StartMatch(78); err != nil {
				t.Fatal(err)
			}
			f.sender.CurrentGameID, f.peer.CurrentGameID = 78, 78
			f.sender.CurrentStageGameID, f.peer.CurrentStageGameID = 0, 0
			f.send(t, first, 1)
			f.read(t, first, false)
			// Once the room starts, an old waiting-room event must not establish
			// the new gameplay anchor. Genuine new-round empty packages still can.
			f.send(t, waiting, 1)
			f.read(t, waiting, false)
			second := gameWire(78)
			f.send(t, second, 1)
			f.read(t, second, true)
			ack := deliveryR7Cipher(t, []byte{0, 78, 0x12, 0x34, 0x56, 0x78, 0xa5})
			f.send(t, ack, 2)
			f.read(t, ack, true)
		})
	}
}
