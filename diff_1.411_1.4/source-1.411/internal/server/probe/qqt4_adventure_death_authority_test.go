package probe

import (
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// The reliable NOTIFY_PLAYER_DIE dispatcher already permits self reports or
// the current arbitrator. Its raw UDP mirror must not allow a secondary to
// kill an NPC/another participant before that reliable gate rejects it.
func TestQQT4AdventureDeathAuthorityBeforeRelay(t *testing.T) {
	for _, tc := range []struct {
		name           string
		sender, target uint16
		allow          bool
	}{
		{"secondary_self", 2, 2, true},
		{"host_same_subject", 1, 2, true},
		{"host_npc", 1, 30001, true},
		{"secondary_forged_npc", 2, 30001, false},
		{"secondary_forged_host", 2, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			if tc.sender == 2 {
				f.sender, f.peer = f.peer, f.sender
				f.source, f.target = f.target, f.source
			}
			body, err := (game.PlayerDeathEvent{PlayerID: tc.target, ClientTime: 1000}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			pkg := game.GameplayDataPackage{PlayerID: tc.sender, GameID: 77, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerDieEvent, Sequence: 1, Data: body}}}
			fastErr := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, tc.sender, 77, nil, battle)
			if (fastErr == nil) != tc.allow {
				t.Errorf("fast mirror allow=%t err=%v", tc.allow, fastErr)
			}
			wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 1, Package: pkg}}})
			if err != nil {
				t.Fatal(err)
			}
			f.send(t, wire, 10)
			f.read(t, wire, tc.allow)
			if tc.allow {
				f.send(t, wire, 10)
				f.read(t, wire, true)
			}
		})
	}
}

func TestQQT4AdventureDeathAuthorityChangesWithArbitrator(t *testing.T) {
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}, {PlayerID: 3, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := (game.PlayerDeathEvent{PlayerID: 30001, ClientTime: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	packet := game.GameplayDataPackage{PlayerID: 2, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerDieEvent, Data: body}}}
	if err = validateNativeEventActors(packet, 2, nil, battle); err == nil {
		t.Error("secondary accepted before election")
	}
	departure, err := battle.RemoveParticipant(1, match.AdventureDepartureDisconnected)
	if err != nil || departure.ArbitratorPlayerID != 2 {
		t.Fatalf("departure=%+v err=%v", departure, err)
	}
	if err = validateNativeEventActors(packet, 2, nil, battle); err != nil {
		t.Errorf("new arbitrator rejected: %v", err)
	}
	if err = validateNativeEventActors(packet, 1, nil, battle); err == nil {
		t.Error("departed arbitrator accepted")
	}
	packet.PlayerID = 3
	if err = validateNativeEventActors(packet, 3, nil, battle); err == nil {
		t.Error("other secondary inherited host authority")
	}
}
