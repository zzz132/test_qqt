package probe

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Ordinary Go protocol and actual loopback sockets; no native game or live player process.
func qqt2Map11Battle(t *testing.T) *match.CompetitiveBattle {
	t.Helper()
	b, err := match.NewCompetitiveBattleWithRuleConfig(77, 11, 1,
		[]match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}},
		match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule,
			PlayerLifecycle: match.CompetitivePlayerPermanentElimination, Objective: match.CompetitiveObjectiveBoss,
			TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "sailor"})
	if err != nil {
		t.Fatal(err)
	}
	if b.UsesNativeDurability() {
		t.Fatal("map11 unexpectedly entered rule7/8 durability")
	}
	return b
}

func qqt2Map11Messages(t *testing.T) []game.BattleMessageData {
	t.Helper()
	hit, err := (game.PlayerExplodedEvent{PlayerID: 2, ClientTime: 1000, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	death, err := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 1100, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	pickup, err := (game.PlayerItemEvent{PlayerID: 2, ClientTime: 900, ItemID: 21, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return []game.BattleMessageData{
		{DataID: game.NotifyPlayerGetItem, Sequence: 3, Data: pickup},
		{DataID: game.PlayerBeExploded, Sequence: 4, Data: hit},
		{DataID: game.NotifyPlayerDieEvent, Sequence: 5, Data: death},
	}
}

// Construct the empty native object independently of the production encoder,
// so the previous parser is tested with exactly the same wire bytes.
func qqt2Map11Wire(t *testing.T, emptyPosition string) []byte {
	t.Helper()
	critical, err := (game.GameplayDataPackage{PlayerID: 1, GameID: 77, Time: 1000,
		MessageIndexes: []uint32{3, 4, 5}, Messages: qqt2Map11Messages(t)}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	empty := []byte{0, 1, 0, 0, 3, 232, 0, 0, 0, 77, 0}
	objects := [][]byte{critical}
	if emptyPosition == "prefix" {
		objects = [][]byte{empty, critical}
	}
	if emptyPosition == "suffix" {
		objects = [][]byte{critical, empty}
	}
	plain := []byte{byte(len(objects)), 77, 0, 9, 0, 12, 0x93}
	for i, object := range objects {
		plain = binary.BigEndian.AppendUint16(plain, uint16(i+5))
		plain = binary.BigEndian.AppendUint16(plain, uint16(len(object)))
		plain = append(plain, object...)
	}
	wire, err := qqtea.EncryptWithReader(plain, []byte("qqt is the best!"), bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestQQT2Map11MixedEmptyCriticalRelay(t *testing.T) {
	for _, position := range []string{"none", "prefix", "suffix"} {
		t.Run(position, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			room, _ := f.server.worldState().Room(7)
			settings := room.Snapshot().Settings
			settings.GameType = roomstate.GameTypeCompetitiveNoItem
			settings.AdventureDifficulty = 0
			settings.Map = roomstate.FixedMapSelection(11)
			if _, err := room.UpdateMatchSettings(1, settings); err != nil {
				t.Fatal(err)
			}
			for _, member := range room.Snapshot().Members {
				member.TeamID = 1
				if _, err := room.UpdateMember(member); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := room.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			f.server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: qqt2Map11Battle(t)}
			f.sender.CurrentGameID, f.peer.CurrentGameID = 77, 77
			f.sender.CurrentMapID, f.peer.CurrentMapID = 11, 11
			wire := qqt2Map11Wire(t, position)
			f.send(t, wire, 10)
			f.read(t, wire, true)
			f.send(t, wire, 10)
			f.read(t, wire, true)
		})
	}
}

func TestQQT2Map11ReliableSelfAndHostDeath(t *testing.T) {
	for _, senderID := range []uint16{1, 2} {
		t.Run(map[uint16]string{1: "host_proxy", 2: "self"}[senderID], func(t *testing.T) {
			server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
			if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().StartMatchWithID(owner.UIN, 77); err != nil {
				t.Fatal(err)
			}
			b := qqt2Map11Battle(t)
			server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: b}
			server.projectRoomMatch(owner.RoomID, 77, 11)
			sender := owner
			if senderID == 2 {
				sender = peer
			}
			messages := qqt2Map11Messages(t)
			for _, message := range messages[1:] {
				got := sendAdventureTransitionEvent(t, server, sender, 1, uint16(message.DataID), message.Data)
				if len(got.response) == 0 || !strings.HasPrefix(got.result, "qqt_game_event_ack_") {
					t.Fatalf("schema=%x sender=%d result=%+v", message.DataID, senderID, got)
				}
			}
			// With peer death accepted, eliminating the last participant concludes.
			r, err := b.RecordDeath(1)
			if err != nil || !r.NewlyConcluded {
				t.Fatalf("peer death not applied: %+v %v", r, err)
			}
		})
	}
}
