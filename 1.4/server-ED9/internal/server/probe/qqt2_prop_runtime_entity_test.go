package probe

import (
	"encoding/binary"
	"strings"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

// 0x10F7 carries the native scene actor, not necessarily a human player.
// These fixtures exercise ordinary protocol code and loopback sockets only.
func qqt2PropRuntimeBody(user uint16, affected ...uint16) []byte {
	body := make([]byte, 24+11*len(affected))
	binary.BigEndian.PutUint32(body[0:4], 99)
	binary.BigEndian.PutUint32(body[4:8], 1000)
	binary.BigEndian.PutUint16(body[8:10], user)
	binary.BigEndian.PutUint32(body[10:14], 65535)
	binary.BigEndian.PutUint32(body[14:18], 65535)
	body[18] = 3
	body[19] = byte(len(affected))
	for i, id := range affected {
		at := 20 + 11*i
		binary.BigEndian.PutUint16(body[at:at+2], id)
		binary.BigEndian.PutUint32(body[at+2:at+6], 65535)
		binary.BigEndian.PutUint32(body[at+6:at+10], 65535)
		body[at+10] = 3
	}
	binary.BigEndian.PutUint32(body[len(body)-4:], 1)
	return body
}

func qqt2PropRuntimeBattle(t *testing.T, count uint32) *match.AdventureBattle {
	t.Helper()
	// Route 6's first map, 1628, has nine NPCInfo records: 30300..30308.
	battle, err := match.NewAdventureBattleWithStage(77, 1628, 17, count, 1,
		[]match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}, {PlayerID: 3, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

func qqt2PropRuntimePackage(sender uint16, body []byte) game.GameplayDataPackage {
	return game.GameplayDataPackage{PlayerID: sender, GameID: 77, MessageIndexes: []uint32{5},
		Messages: []game.BattleMessageData{{DataID: game.NotifyPropTrigger, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}}}
}

func TestQQT2PropRuntimeEntityFastBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sender uint16
		body   []byte
		allow  bool
	}{
		{"participant", 1, qqt2PropRuntimeBody(1, 2), true},
		{"first_stage_npc_user", 1, qqt2PropRuntimeBody(30300, 2), true},
		{"last_stage_npc_user", 1, qqt2PropRuntimeBody(30308, 2), true},
		{"stage_npc_target", 1, qqt2PropRuntimeBody(1, 30307), true},
		{"npc_and_player_targets", 1, qqt2PropRuntimeBody(30305, 30308, 2), true},
		{"npc_no_target", 1, qqt2PropRuntimeBody(30306), true},
		{"secondary_npc_forgery", 2, qqt2PropRuntimeBody(30305, 2), false},
		{"secondary_human_forgery", 2, qqt2PropRuntimeBody(2, 1), false},
		{"unknown_human_user", 1, qqt2PropRuntimeBody(8, 2), false},
		{"unknown_human_target", 1, qqt2PropRuntimeBody(1, 8), false},
		{"below_stage_namespace", 1, qqt2PropRuntimeBody(30299, 2), false},
		{"base_type_is_not_runtime_id", 1, qqt2PropRuntimeBody(30001, 2), false},
		{"one_past_stage_user", 1, qqt2PropRuntimeBody(30309, 2), false},
		{"one_past_stage_target", 1, qqt2PropRuntimeBody(1, 30309), false},
		{"arbitrary_high_id", 1, qqt2PropRuntimeBody(65535, 2), false},
		{"duplicate_target", 1, qqt2PropRuntimeBody(30308, 2, 2), false},
		{"truncated", 1, qqt2PropRuntimeBody(30308, 2)[:34], false},
		{"zero_user", 1, qqt2PropRuntimeBody(0, 2), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			battle := qqt2PropRuntimeBattle(t, 9)
			packet := qqt2PropRuntimePackage(tc.sender, tc.body)
			err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 77, nil, battle)
			if (err == nil) != tc.allow {
				t.Fatalf("allow=%t err=%v", tc.allow, err)
			}
		})
	}
	packet := qqt2PropRuntimePackage(1, qqt2PropRuntimeBody(30300, 2))
	if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 1, 77, nil, qqt2PropRuntimeBattle(t, 0)); err == nil {
		t.Fatal("unknown stage count created native object authority")
	}
}

func TestQQT2PropRuntimeEntityReliableDispatch(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sender uint16
		body   []byte
		allow  bool
	}{
		{"npc_user", 1, qqt2PropRuntimeBody(30308, 2), true},
		{"npc_target", 1, qqt2PropRuntimeBody(1, 30308), true},
		{"human", 1, qqt2PropRuntimeBody(1, 2), true},
		{"secondary", 2, qqt2PropRuntimeBody(30308, 2), false},
		{"unregistered", 1, qqt2PropRuntimeBody(30309, 2), false},
		{"wrong_human", 1, qqt2PropRuntimeBody(1, 8), false},
		{"truncated", 1, qqt2PropRuntimeBody(30308, 2)[:34], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, peer, _ := newAdventureKillTransitionFixture(t)
			server.battles[77] = qqt2PropRuntimeBattle(t, 9)
			owner.CurrentMapID, peer.CurrentMapID = 1628, 1628
			sender := owner
			if tc.sender == 2 {
				sender = peer
			}
			result := sendAdventureTransitionEvent(t, server, sender, 1, game.NotifyPropTrigger, tc.body)
			accepted := strings.HasPrefix(result.result, "qqt_game_event_ack_prop_trigger_")
			if accepted != tc.allow || (tc.allow && len(result.response) == 0) {
				t.Fatalf("allow=%t result=%+v", tc.allow, result)
			}
			if tc.allow && (len(result.followUp) != 0 || result.afterResponse != nil) {
				t.Fatal("reliable native mirror produced a second scene delivery")
			}
		})
	}
}

func TestQQT2PropRuntimeEntityTCPFastPreservesPickupAccounting(t *testing.T) {
	for _, user := range []uint16{30308, 30309} {
		server, owner, peer, _ := newAdventureKillTransitionFixture(t)
		battle := qqt2PropRuntimeBattle(t, 9)
		server.battles[77] = battle
		server.config.AdventureRewards.ItemPickupScore = 7
		pickup := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{
			PlayerID: 2, ClientTime: 1000, ItemID: 30058, PosX: 40, PosY: 80,
		})
		packet := adventurePickupTestPackage(1, 77, pickup,
			game.BattleMessageData{DataID: game.NotifyPropTrigger, Data: qqt2PropRuntimeBody(user, 2)})
		wire := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, packet)
		for range 2 {
			if !server.handleRoomFastPacket(owner, "prop-runtime-pickup", wire) {
				t.Fatal("ordinary fast mirror closed the connection")
			}
		}
		items, err := battle.CollectedItems(2)
		if err != nil {
			t.Fatal(err)
		}
		want := uint32(0)
		if user == 30308 {
			want = 1
		}
		if items[30058] != want {
			t.Fatalf("prop user=%d pickup count=%d want=%d", user, items[30058], want)
		}
	}
}

func TestQQT2PropRuntimeEntityMixedUDPBatch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		user  uint16
		allow bool
	}{
		{"legitimate_npc_keeps_death_and_pickup", 30308, true},
		{"unknown_entity_rejects_entire_batch", 30309, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			room, _ := f.server.worldState().Room(7)
			if _, err := room.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			f.server.battles = map[uint32]*match.AdventureBattle{77: qqt2PropRuntimeBattle(t, 9)}
			f.sender.CurrentGameID, f.peer.CurrentGameID = 77, 77
			death, err := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 1000}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			pickup, err := (game.PlayerItemEvent{PlayerID: 2, ClientTime: 1000, ItemID: 21, PosX: 5, PosY: 6}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			batch := game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{
				{Index: 4, Package: game.GameplayDataPackage{PlayerID: 1, GameID: 77, MessageIndexes: []uint32{3, 4}, Messages: []game.BattleMessageData{
					{DataID: game.NotifyPlayerDieEvent, Sequence: 3, Data: death},
					{DataID: game.NotifyPlayerGetItem, Sequence: 4, Data: pickup},
				}}},
				{Index: 5, Package: qqt2PropRuntimePackage(1, qqt2PropRuntimeBody(tc.user, 2))},
			}}
			wire, err := game.EncodeQQTPPPGameplayBatch(batch)
			if err != nil {
				t.Fatal(err)
			}
			f.send(t, wire, 10)
			f.read(t, wire, tc.allow)
			if tc.allow {
				f.send(t, wire, 10)
				f.read(t, wire, true)
			} else {
				if !strings.Contains(f.log.String(), "native_actor_unauthorized") {
					t.Fatal("unregistered entity lost its rejection diagnostic")
				}
				// The rejected packet must not consume the sender's sequence.
				batch.Entries = batch.Entries[:1]
				good, err := game.EncodeQQTPPPGameplayBatch(batch)
				if err != nil {
					t.Fatal(err)
				}
				f.send(t, good, 10)
				f.read(t, good, true)
			}
		})
	}
}

func TestQQT2PropRuntimeEntityStageAndArbitrator(t *testing.T) {
	battle := qqt2PropRuntimeBattle(t, 9)
	validate := func(sender, user uint16, want bool) {
		t.Helper()
		packet := qqt2PropRuntimePackage(sender, qqt2PropRuntimeBody(user, 2))
		err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, 77, nil, battle)
		if (err == nil) != want {
			t.Fatalf("sender=%d user=%d want=%t err=%v", sender, user, want, err)
		}
	}
	validate(1, 30308, true)
	validate(2, 30308, false)
	if _, err := battle.RemoveParticipant(1, match.AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	validate(1, 30308, false)
	validate(2, 30308, true)
	if err := battle.AdvanceStageWithRule(1650, 18, 3, 2, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	validate(2, 30302, true)
	validate(2, 30303, false)
	validate(2, 30308, false)
}

func TestQQT2PropRuntimeEntityCompetitiveRegistry(t *testing.T) {
	boss := newRoomFastBossBattle(t)
	native, err := match.NewCompetitiveBattleWithRuleConfig(77, 1401, 1,
		[]match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}},
		match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule,
			PlayerLifecycle: match.CompetitivePlayerNativeDurability, NativeHitLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := native.RegisterNativeNPCEntities([]uint16{20001}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sender, user, target uint16
		allow                bool
	}{
		{1, 30001, 2, true}, {1, 1, 30001, true},
		{1, 20001, 2, true}, {1, 1, 20001, true},
		{2, 30001, 2, false}, {2, 20001, 2, false},
		{1, 30308, 2, false}, {1, 1, 30308, false},
		{1, 65535, 2, false},
	} {
		battle := boss
		if tc.user == 20001 || tc.target == 20001 {
			battle = native
		}
		packet := qqt2PropRuntimePackage(tc.sender, qqt2PropRuntimeBody(tc.user, tc.target))
		err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 77, battle, nil)
		if (err == nil) != tc.allow {
			t.Errorf("sender=%d user=%d target=%d allow=%t err=%v", tc.sender, tc.user, tc.target, tc.allow, err)
		}
	}
}
