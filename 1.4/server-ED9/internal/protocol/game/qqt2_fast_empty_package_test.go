package game

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/qqtea"
)

// Preserve the captured 0x0065 header and replace only its compact vector.
func qqt2EmptyFastWire(t *testing.T, compacts ...[]byte) []byte {
	t.Helper()
	template := decodeRoomFastVector(t, capturedMatchFastPacket)
	plain, err := qqtea.Decrypt(template[23:], directory.LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	plain = append(append([]byte(nil), plain[:14]...), byte(len(compacts)))
	for _, compact := range compacts {
		plain = binary.BigEndian.AppendUint32(plain, 0x11223344)
		plain = binary.BigEndian.AppendUint32(plain, 0x80)
		plain = binary.BigEndian.AppendUint16(plain, uint16(len(compact)))
		plain = append(plain, compact...)
	}
	ciphertext, err := qqtea.EncryptWithReader(plain, directory.LocalKey, bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	wire := append(append([]byte(nil), template[:23]...), ciphertext...)
	binary.BigEndian.PutUint32(wire[:4], uint32(len(wire)))
	return wire
}

func TestQQT2FastEmptyPackagePreservesWholeBatch(t *testing.T) {
	captured, err := InspectRoomFastPacket(decodeRoomFastVector(t, capturedMatchFastPacket))
	if err != nil {
		t.Fatal(err)
	}
	critical, err := captured.GameplayPackages[0].MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	empty, err := (GameplayDataPackage{PlayerID: 2, Time: 0x11223344, GameID: 1}).MarshalNetworkBinary()
	if err != nil || len(empty) != 11 {
		t.Fatalf("native empty object: length=%d error=%v", len(empty), err)
	}
	for _, tc := range []struct {
		name     string
		compacts [][]byte
	}{
		{"empty_only", [][]byte{empty}},
		{"empty_then_bomb", [][]byte{empty, critical}},
		{"bomb_then_empty", [][]byte{critical, empty}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := qqt2EmptyFastWire(t, tc.compacts...)
			before := append([]byte(nil), wire...)
			got, err := InspectRoomFastPacket(wire)
			if err != nil {
				t.Fatalf("valid 11-byte empty object poisoned TCP fast batch: %v", err)
			}
			if got.PayloadKind != RoomFastPayloadGameplay || len(got.GameplayPackages) != len(tc.compacts) || len(got.Events) != 0 {
				t.Fatalf("wrong classification: %+v", got)
			}
			for i, packet := range got.GameplayPackages {
				encoded, err := packet.MarshalNetworkBinary()
				if err != nil || !bytes.Equal(encoded, tc.compacts[i]) {
					t.Fatalf("entry %d lost identity/index/event bytes: %x error=%v", i, encoded, err)
				}
			}
			if !bytes.Equal(wire, before) {
				t.Fatal("inspection mutated the original encrypted frame")
			}
		})
	}
}

func TestQQT2FastEmptyPackageKeepsStrictShapes(t *testing.T) {
	empty, err := (GameplayDataPackage{PlayerID: 2, GameID: 1}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string][]byte{}
	for size := 0; size < 11; size++ {
		bad[fmt.Sprintf("short_%d", size)] = append([]byte(nil), empty[:size]...)
	}
	bad["zero_player"] = append([]byte(nil), empty...)
	bad["zero_player"][0], bad["zero_player"][1] = 0, 0
	bad["zero_game"] = append([]byte(nil), empty...)
	clear(bad["zero_game"][6:10])
	bad["undeclared_messages"] = append([]byte(nil), empty...)
	bad["undeclared_messages"][10] = 1
	bad["trailing_bytes"] = append(append([]byte(nil), empty...), 0, 0)
	for name, compact := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := InspectRoomFastPacket(qqt2EmptyFastWire(t, compact)); err == nil {
				t.Fatal("malformed compact entered a typed batch")
			}
		})
	}
	room, err := (RoomFastEvent{Time: 3, DataID: RoomPlayerPutBombEvent, Sequence: 5, Data: make([]byte, 9)}).MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := InspectRoomFastPacket(qqt2EmptyFastWire(t, room)); err != nil || got.PayloadKind != RoomFastPayloadWaitingRoom {
		t.Fatalf("valid ROOM_MSG_DATA changed: %+v %v", got, err)
	}
	for _, compacts := range [][][]byte{{empty, room}, {room, empty}} {
		if _, err := InspectRoomFastPacket(qqt2EmptyFastWire(t, compacts...)); err == nil {
			t.Fatal("mixed waiting/gameplay vector accepted")
		}
	}
}
