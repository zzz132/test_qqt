package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"reflect"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func qqt4LeaveFixture(t *testing.T) (*qqt4WaitingFixture, *match.AdventureBattle) {
	t.Helper()
	f := qqt4NewWaitingFixture(t)
	room, _ := f.server.worldState().Room(7)
	if _, err := room.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	f.server.battles = map[uint32]*match.AdventureBattle{77: battle}
	f.sender.CurrentGameID, f.peer.CurrentGameID = 77, 77
	return f, battle
}

// This is the supplied pseudo-leave event's field layout, encoded as a
// protocol fixture, not execution of the sample or injection into a client.
func qqt4ForgedLeaveBody(target uint16) []byte {
	body := make([]byte, 10)
	binary.BigEndian.PutUint16(body, target)
	binary.BigEndian.PutUint32(body[2:], 1000)
	binary.BigEndian.PutUint16(body[6:], 128)
	binary.BigEndian.PutUint16(body[8:], 160)
	return body
}

func qqt4LeaveBatch(t *testing.T, sender uint16, messages ...game.BattleMessageData) ([]byte, game.GameplayDataPackage) {
	t.Helper()
	indexes := make([]uint32, len(messages))
	for i := range indexes {
		indexes[i] = uint32(i + 5)
	}
	pkg := game.GameplayDataPackage{PlayerID: sender, GameID: 77, MessageIndexes: indexes, Messages: messages}
	wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 5, Package: pkg}}})
	if err != nil {
		t.Fatal(err)
	}
	return wire, pkg
}

func TestQQT4ForgedLeaveRejectsUDPAndFastBeforePeerDelivery(t *testing.T) {
	for _, sender := range []uint16{1, 2} {
		for _, target := range []uint16{0, 1, 2, 30001, 65535} {
			t.Run(fmt.Sprintf("sender_%d_target_%d", sender, target), func(t *testing.T) {
				f, battle := qqt4LeaveFixture(t)
				if sender == 2 {
					f.sender, f.peer = f.peer, f.sender
					f.source, f.target = f.target, f.source
				}
				room, _ := f.server.worldState().Room(7)
				before := room.Snapshot()
				bomb := qqt2AuthorityBomb(t, sender, game.PlayerUseBomb)
				good, _ := qqt4LeaveBatch(t, sender, bomb)
				f.send(t, good, 10)
				f.read(t, good, true)
				bad, pkg := qqt4LeaveBatch(t, sender, bomb, game.BattleMessageData{DataID: game.NotifyPlayerLeave, Sequence: 6, Data: qqt4ForgedLeaveBody(target)})
				if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, sender, 77, nil, battle); err == nil {
					t.Error("fast audit accepted a client-generated scene leave")
				}
				f.send(t, bad, 11)
				f.read(t, bad, false)
				f.server.roomPeerUDPMu.Lock()
				high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
				f.server.roomPeerUDPMu.Unlock()
				if high != 10 {
					t.Fatalf("rejected batch changed the output sequence to %d", high)
				}
				if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
					t.Fatal("spoofed departure changed room or authority")
				}
				// The same unused sequence and an ordinary retransmit both work.
				f.send(t, good, 11)
				f.read(t, good, true)
				f.send(t, good, 11)
				f.read(t, good, true)
			})
		}
	}
}

func TestQQT4ForgedLeaveReliableRejectsAndBoundsLogs(t *testing.T) {
	f, battle := qqt4LeaveFixture(t)
	room, _ := f.server.worldState().Room(7)
	before := room.Snapshot()
	for i := 0; i < 1000; i++ {
		result := sendReliableBossRuleEvent(t, f.server, f.sender, uint32(i+1), game.NotifyPlayerLeave, qqt4ForgedLeaveBody(2))
		if !result.handled || len(result.response) != 0 || len(result.followUp) != 0 || len(result.startFollowUp) != 0 || result.afterResponse != nil || result.adventureSettlement != nil || result.competitiveRoomSettlement != nil {
			t.Fatalf("forged leave produced success/delivery/settlement: %+v", result)
		}
	}
	if !reflect.DeepEqual(room.Snapshot(), before) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
		t.Fatal("reliable forgery changed room state")
	}
	if count := bytes.Count(f.log.Bytes(), []byte("match_input_rejected_summary")); count != 1 {
		t.Fatalf("1000 reliable rejects emitted %d summary records", count)
	}
	if bytes.Count(f.log.Bytes(), []byte{'\n'}) != 1 {
		t.Fatal("rejection flooded other logs")
	}
	// Reliable normal placement still gets its ACK after the rejected burst.
	bomb := qqt2AuthorityBomb(t, 1, game.PlayerUseBomb)
	result := sendReliableBossRuleEvent(t, f.server, f.sender, 1001, game.PlayerUseBomb, bomb.Data)
	if len(result.response) == 0 {
		t.Fatalf("normal event was stuck after rejected leave: %+v", result)
	}
}

func TestQQT4ForgedLeaveCompetitiveDoesNotGrantHostException(t *testing.T) {
	for _, sender := range []uint16{1, 2} {
		for _, body := range [][]byte{nil, {0}, qqt4ForgedLeaveBody(2), bytes.Repeat([]byte{0xff}, 32)} {
			battle := newRoomFastBossBattle(t)
			pkg := game.GameplayDataPackage{PlayerID: sender, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerLeave, Data: body}}}
			if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, sender, 77, battle, nil); err == nil {
				t.Errorf("sender %d accepted leave body length %d", sender, len(body))
			}
		}
	}
}

func TestQQT4ClientIdentitySwapCannotAuthorizeSecondaryBombs(t *testing.T) {
	for _, tc := range []struct {
		name          string
		packagePlayer uint16
		bombOwner     uint16
		allow         bool
	}{
		{"own_identity", 2, 2, true},
		{"changed_local_owner", 2, 1, false},
		{"changed_package_and_owner", 1, 1, false},
		{"changed_npc_owner", 2, 30001, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, battle := qqt4LeaveFixture(t)
			f.sender, f.peer = f.peer, f.sender
			f.source, f.target = f.target, f.source
			wire, pkg := qqt4LeaveBatch(t, tc.packagePlayer, qqt2AuthorityBomb(t, tc.bombOwner, game.PlayerUseBomb))
			if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, 2, 77, nil, battle); (err == nil) != tc.allow {
				t.Fatalf("fast allow=%t err=%v", tc.allow, err)
			}
			f.send(t, wire, 10)
			f.read(t, wire, tc.allow)
			if f.sender.routingPlayerID() != 2 || f.sender.UIN == f.peer.UIN || !battle.IsArbitrator(1) {
				t.Fatal("client body changed connection identity or authority")
			}
			good, _ := qqt4LeaveBatch(t, 2, qqt2AuthorityBomb(t, 2, game.PlayerUseBomb))
			f.send(t, good, 11)
			f.read(t, good, true)
		})
	}
}
