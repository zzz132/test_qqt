package probe

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

func qqt2EmptyFastRejected(output []byte) bool {
	return bytes.Contains(output, []byte("room_fast_packet_rejected")) || bytes.Contains(output, []byte("match_input_rejected_summary"))
}

func qqt2EmptyFastRoom(t *testing.T, playing bool) (*Server, *connectionSession, *connectionSession, *match.AdventureBattle, *bytes.Buffer) {
	t.Helper()
	server, host, peer := newRoomPeerUDPTestServer(t)
	battle := newAdventurePickupTestBattle(t)
	server.battles = map[uint32]*match.AdventureBattle{8: battle}
	if playing {
		if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
			t.Fatal(err)
		}
		if _, err := server.worldState().StartMatchWithID(host.UIN, 8); err != nil {
			t.Fatal(err)
		}
		host.CurrentGameID, peer.CurrentGameID = 8, 8
	}
	output := &bytes.Buffer{}
	server.config.LogLevel = "debug"
	server.config.AdventureRewards.ItemPickupScore = 7
	server.logWriter = output
	return server, host, peer, battle, output
}

func TestQQT2FastEmptyPackageHandlerKeepsAccountingAndDedup(t *testing.T) {
	for _, order := range []string{"empty_only", "empty_first", "empty_last"} {
		t.Run(order, func(t *testing.T) {
			server, host, peer, battle, output := qqt2EmptyFastRoom(t, true)
			empty := game.GameplayDataPackage{PlayerID: host.Profile.PlayerID, Time: 99, GameID: 8}
			critical := adventurePickupTestPackage(host.Profile.PlayerID, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem,
				game.PlayerItemEvent{PlayerID: peer.Profile.PlayerID, ClientTime: 100, ItemID: 30058, PosX: 40, PosY: 80}))
			packets := []game.GameplayDataPackage{empty}
			wantItems, wantCount, wantScore := map[uint32]uint32{}, uint32(0), uint32(0)
			if order != "empty_only" {
				wantItems, wantCount, wantScore = map[uint32]uint32{30058: 1}, 1, 7
				if order == "empty_first" {
					packets = append(packets, critical)
				} else {
					packets = append([]game.GameplayDataPackage{critical}, packets...)
				}
			}
			wire := encodeAdventurePickupFastTest(t, host.UIN, peer.Profile.PlayerID, packets...)
			original := append([]byte(nil), wire...)
			for attempt := 0; attempt < 2; attempt++ {
				output.Reset()
				if !server.handleRoomFastPacket(host, "empty-fast", wire) {
					t.Fatal("valid fast mirror closed the connection")
				}
				if !bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) || qqt2EmptyFastRejected(output.Bytes()) {
					t.Fatalf("valid batch failed before accounting: %s", output.Bytes())
				}
				assertAdventurePickupTestItems(t, battle, wantItems, wantCount, wantScore)
			}
			if !bytes.Equal(wire, original) {
				t.Fatal("handler changed the incoming encrypted frame")
			}
		})
	}
}

func TestQQT2FastEmptyPackageHandlerRetainsIdentityAndPhase(t *testing.T) {
	for _, tc := range []struct {
		name    string
		playing bool
	}{
		{"previous_game", true}, {"wrong_outer_uin", true}, {"wrong_empty_author", true},
		{"invalid_critical_body", true}, {"outside_match", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, host, peer, battle, output := qqt2EmptyFastRoom(t, tc.playing)
			empty := game.GameplayDataPackage{PlayerID: host.Profile.PlayerID, GameID: 8}
			critical := adventurePickupTestPackage(host.Profile.PlayerID, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem,
				game.PlayerItemEvent{PlayerID: peer.Profile.PlayerID, ClientTime: 100, ItemID: 30058, PosX: 40, PosY: 80}))
			switch tc.name {
			case "previous_game":
				empty.GameID = 7
			case "wrong_empty_author":
				empty.PlayerID = 99
			case "invalid_critical_body":
				critical.Messages[0].Data = []byte{1}
			}
			wire := encodeAdventurePickupFastTest(t, host.UIN, peer.Profile.PlayerID, empty, critical)
			if tc.name == "wrong_outer_uin" {
				binary.BigEndian.PutUint32(wire[12:16], peer.UIN)
			}
			if !server.handleRoomFastPacket(host, "empty-fast-denied", wire) {
				t.Fatal("rejection closed connection")
			}
			if bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) || !qqt2EmptyFastRejected(output.Bytes()) {
				t.Fatalf("invalid batch accepted: %s", output.Bytes())
			}
			assertAdventurePickupTestItems(t, battle, map[uint32]uint32{}, 0, 0)
		})
	}
}

func TestQQT2FastEmptyPackageCannotMasqueradeAsShortRoomMessage(t *testing.T) {
	server, host, peer, battle, output := qqt2EmptyFastRoom(t, false)
	// A valid 12-byte ROOM_MSG_DATA header still needs the exact known body.
	compact, err := (game.RoomFastEvent{Time: 3, DataID: game.RoomPlayerPutBombEvent, Sequence: 5}).MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	template := encodeAdventurePickupFastTest(t, host.UIN, peer.Profile.PlayerID, game.GameplayDataPackage{PlayerID: host.Profile.PlayerID, GameID: 8})
	plain, err := qqtea.Decrypt(template[23:], directory.LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	plain = append(append([]byte(nil), plain[:14]...), 1)
	plain = append(plain, make([]byte, 8)...)
	plain = binary.BigEndian.AppendUint16(plain, uint16(len(compact)))
	plain = append(plain, compact...)
	ciphertext, err := qqtea.EncryptWithReader(plain, directory.LocalKey, bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	wire := append(append([]byte(nil), template[:23]...), ciphertext...)
	binary.BigEndian.PutUint32(wire[:4], uint32(len(wire)))
	if !server.handleRoomFastPacket(host, "short-room", wire) {
		t.Fatal("rejection closed connection")
	}
	if bytes.Contains(output.Bytes(), []byte("room_fast_gameplay_accounted")) || !qqt2EmptyFastRejected(output.Bytes()) {
		t.Fatalf("short known waiting-room event accepted: %s", output.Bytes())
	}
	assertAdventurePickupTestItems(t, battle, map[uint32]uint32{}, 0, 0)
}
