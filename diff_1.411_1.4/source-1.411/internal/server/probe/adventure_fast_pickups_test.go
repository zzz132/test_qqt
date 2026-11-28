package probe

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

func TestAdventureFastOnlyPickupsReachSettlementInventoryAndDeduplicateTCP(t *testing.T) {
	for _, reliableFirst := range []bool{false, true} {
		name := "fast_only_then_tcp"
		if reliableFirst {
			name = "tcp_then_fast"
		}
		t.Run(name, func(t *testing.T) {
			server, owner, peer := newRoomPeerUDPTestServer(t)
			if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().StartMatchWithID(owner.UIN, 8); err != nil {
				t.Fatal(err)
			}
			owner.CurrentGameID, peer.CurrentGameID = 8, 8
			battle := newAdventurePickupTestBattle(t)
			server.battles = map[uint32]*match.AdventureBattle{8: battle}
			server.config.AdventureRewards.ItemPickupScore = 7
			// A material and an extended pet card must both reach the peer's
			// settlement inventory even if no standalone TCP notify arrives.
			pickups := []game.PlayerItemEvent{
				{PlayerID: 2, ClientTime: 100, ItemID: 30058, PosX: 40, PosY: 80},
				{PlayerID: 2, ClientTime: 101, ItemID: 28057, PosX: 60, PosY: 80},
				{PlayerID: 2, ClientTime: 102, ItemID: 28080, PosX: 80, PosY: 80},
			}
			var messages []game.BattleMessageData
			for _, item := range pickups {
				messages = append(messages, adventurePickupTestMessage(t, game.NotifyPlayerGetItem, item))
			}
			input := adventurePickupTestPackage(1, 8, messages...)
			wire := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, input)
			recordReliable := func() {
				for _, item := range pickups {
					_, err := battle.RecordPlayerItemPickup(match.AdventureItemPickup{
						PlayerID: item.PlayerID, ClientTime: item.ClientTime,
						ItemID: item.ItemID, PosX: item.PosX, PosY: item.PosY,
					}, server.config.AdventureRewards.ItemPickupScore)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if reliableFirst {
				recordReliable()
			}
			for range 2 {
				if !server.handleRoomFastPacket(owner, "adventure-pickup", wire) {
					t.Fatal("fast pickup closed the connection")
				}
			}
			assertAdventurePickupTestItems(t, battle, map[uint32]uint32{30058: 1, 28057: 1, 28080: 1}, 3, 21)
			if !reliableFirst {
				recordReliable()
			}
			assertAdventurePickupTestItems(t, battle, map[uint32]uint32{30058: 1, 28057: 1, 28080: 1}, 3, 21)
			// The same material at a later client time is a distinct pickup.
			pickups[0].ClientTime++
			input = adventurePickupTestPackage(1, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem, pickups[0]))
			wire = encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, input)
			server.handleRoomFastPacket(owner, "adventure-pickup", wire)
			assertAdventurePickupTestItems(t, battle, map[uint32]uint32{30058: 2, 28057: 1, 28080: 1}, 4, 28)
		})
	}
}

func TestAdventureFastPickupValidatesWholeBatchWithoutRewritingSceneEvents(t *testing.T) {
	valid := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{
		PlayerID: 2, ClientTime: 100, ItemID: 30058, PosX: 40, PosY: 80,
	})
	for _, test := range []struct {
		name     string
		senderID uint16
		messages []game.BattleMessageData
		wantErr  bool
		wantItem bool
	}{
		{"ordinary_player_notify", 2, []game.BattleMessageData{valid}, true, false},
		{"request_only", 2, []game.BattleMessageData{adventurePickupTestMessage(t, game.RequestGetItem, game.PlayerItemEvent{PlayerID: 2, ItemID: 30058})}, false, false},
		{"temporary_scene_pickups", 1, []game.BattleMessageData{
			adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ItemID: 1}),
			adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ItemID: uint32(sceneelement.Experience20)}),
		}, false, false},
		{"malformed_later_notify", 1, []game.BattleMessageData{valid, {DataID: game.NotifyPlayerGetItem, Data: []byte{1}}}, true, false},
		{"unknown_later_player", 1, []game.BattleMessageData{valid, adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 3, ItemID: 28057})}, true, false},
		{"native_npc_pickup", 1, []game.BattleMessageData{adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 30300, ItemID: 21}), valid}, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			battle := newAdventurePickupTestBattle(t)
			packet := adventurePickupTestPackage(test.senderID, 8, test.messages...)
			before, err := packet.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			err = consumeAdventureItemPickupFastPackages([]game.GameplayDataPackage{packet}, test.senderID, battle, 7, nil)
			if (err != nil) != test.wantErr {
				t.Fatalf("pickup error = %v, want error=%v", err, test.wantErr)
			}
			after, err := packet.MarshalNetworkBinary()
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("pickup accounting changed the native scene batch: %v", err)
			}
			want := map[uint32]uint32{}
			var count uint32
			if test.wantItem {
				want[30058], count = 1, 1
			}
			assertAdventurePickupTestItems(t, battle, want, count, count*7)
		})
	}
}

func TestAdventureFastPickupsRejectPreviousStageAndKeepNewStageInventory(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServer(t)
	if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().StartMatchWithID(owner.UIN, 8); err != nil {
		t.Fatal(err)
	}
	owner.CurrentGameID, peer.CurrentGameID = 8, 8
	owner.CurrentStageGameID, peer.CurrentStageGameID = 9, 9
	battle := newAdventurePickupTestBattle(t)
	if err := battle.AdvanceStage(1650, 2, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}}); err != nil {
		t.Fatal(err)
	}
	if !battle.PublishWireStage(8, 9) {
		t.Fatal("next-stage identity was not published by the battle")
	}
	server.battles = map[uint32]*match.AdventureBattle{8: battle}
	server.config.AdventureRewards.ItemPickupScore = 7
	message := adventurePickupTestMessage(t, game.NotifyPlayerGetItem, game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 28057})
	for _, test := range []struct {
		sender *connectionSession
		gameID uint32
		count  uint32
	}{
		{owner, 9, 0}, // The former host no longer owns the native rule.
		{peer, 8, 0},  // Late previous-stage mirror must not award new loot.
		{peer, 9, 1},
	} {
		packet := adventurePickupTestPackage(test.sender.Profile.PlayerID, test.gameID, message)
		target := owner.Profile.PlayerID
		if test.sender == owner {
			target = peer.Profile.PlayerID
		}
		server.handleRoomFastPacket(test.sender, "adventure-new-stage", encodeAdventurePickupFastTest(t, test.sender.UIN, target, packet))
		want := map[uint32]uint32{}
		if test.count != 0 {
			want[28057] = test.count
		}
		assertAdventurePickupTestItems(t, battle, want, test.count, test.count*7)
	}
}

func TestAdventureFastPetPickupDuringFinalLootGraceSurvivesConclusion(t *testing.T) {
	battle, err := match.NewAdventureBattleWithStage(8, 1650, 1, 1, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if progress, err := battle.RecordNPCDeath(0); err != nil || !progress.NewlyCompleted {
		t.Fatalf("clear final Boss: %+v, %v", progress, err)
	}
	if pending, err := battle.BeginFinalStageVictory(); err != nil || !pending.NewlyConcluded {
		t.Fatalf("begin final loot grace: %+v, %v", pending, err)
	}
	packet := adventurePickupTestPackage(1, 8, adventurePickupTestMessage(t, game.NotifyPlayerGetItem,
		game.PlayerItemEvent{PlayerID: 2, ClientTime: 100, ItemID: 28057, PosX: 40, PosY: 80}))
	notices := 0
	for range 2 {
		if err := consumeAdventureItemPickupFastPackages([]game.GameplayDataPackage{packet}, 1, battle, 7, func(playerID uint16, itemID uint32) {
			if playerID != 2 || itemID != 28057 {
				t.Fatalf("pickup notice for %d and %d", playerID, itemID)
			}
			notices++
		}); err != nil {
			t.Fatal(err)
		}
	}
	if notices != 1 {
		t.Fatalf("got %d copies of the pet pickup notice", notices)
	}
	if final, err := battle.FinalizePendingVictory(); err != nil || !final.NewlyConcluded {
		t.Fatalf("finish final loot grace: %+v, %v", final, err)
	}
	assertAdventurePickupTestItems(t, battle, map[uint32]uint32{28057: 1}, 1, 7)
	if err := consumeAdventureItemPickupFastPackages([]game.GameplayDataPackage{packet}, 1, battle, 7, nil); err == nil {
		t.Fatal("pickup after final settlement was accepted")
	}
	assertAdventurePickupTestItems(t, battle, map[uint32]uint32{28057: 1}, 1, 7)
}

func newAdventurePickupTestBattle(t *testing.T) *match.AdventureBattle {
	t.Helper()
	battle, err := match.NewAdventureBattle(8, 1649, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

func adventurePickupTestMessage(t *testing.T, schema uint32, item game.PlayerItemEvent) game.BattleMessageData {
	t.Helper()
	body, err := item.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.BattleMessageData{DataID: schema, Data: body}
}

func adventurePickupTestPackage(senderID uint16, gameID uint32, messages ...game.BattleMessageData) game.GameplayDataPackage {
	indexes := make([]uint32, len(messages))
	for index := range indexes {
		indexes[index] = uint32(index + 1)
	}
	return game.GameplayDataPackage{PlayerID: senderID, GameID: gameID, MessageIndexes: indexes, Messages: messages}
}

func assertAdventurePickupTestItems(t *testing.T, battle *match.AdventureBattle, want map[uint32]uint32, count, score uint32) {
	t.Helper()
	items, err := battle.CollectedItems(2)
	if err != nil || !reflect.DeepEqual(items, want) {
		t.Fatalf("settlement inventory = %v, want %v: %v", items, want, err)
	}
	statistics, err := battle.PlayerStatistics(2)
	if err != nil || statistics.RewardCount != count || statistics.RewardScore != score {
		t.Fatalf("pickup statistics = %+v, want %d/%d: %v", statistics, count, score, err)
	}
}

func encodeAdventurePickupFastTest(t *testing.T, uin uint32, recipientID uint16, packets ...game.GameplayDataPackage) []byte {
	t.Helper()
	plaintext := make([]byte, 14)
	binary.BigEndian.PutUint16(plaintext[6:8], 1)
	binary.BigEndian.PutUint16(plaintext[8:10], 1)
	binary.BigEndian.PutUint16(plaintext[10:12], 0xFFFF)
	binary.BigEndian.PutUint16(plaintext[12:14], 1)
	plaintext = append(plaintext, byte(len(packets)))
	for _, packet := range packets {
		compact, err := packet.MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		plaintext = binary.BigEndian.AppendUint32(plaintext, 100)
		plaintext = binary.BigEndian.AppendUint32(plaintext, 0)
		plaintext = binary.BigEndian.AppendUint16(plaintext, uint16(len(compact)))
		plaintext = append(plaintext, compact...)
	}
	ciphertext, err := qqtea.EncryptWithReader(plaintext, directory.LocalKey, bytes.NewReader(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	wire := make([]byte, 23)
	binary.BigEndian.PutUint32(wire[:4], uint32(len(wire)+len(ciphertext)))
	binary.BigEndian.PutUint16(wire[8:10], 1)
	binary.BigEndian.PutUint16(wire[10:12], 0xFFFF)
	binary.BigEndian.PutUint32(wire[12:16], uin)
	wire[16], wire[17] = 1, 5
	binary.BigEndian.PutUint16(wire[18:20], 0x0065)
	wire[20] = 1
	binary.BigEndian.PutUint16(wire[21:23], recipientID)
	return append(wire, ciphertext...)
}
