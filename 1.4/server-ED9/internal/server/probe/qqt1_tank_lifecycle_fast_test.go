package probe

import (
	"bytes"
	"encoding/binary"
	"testing"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func qqt1TankBattle(t *testing.T) *match.CompetitiveBattle {
	t.Helper()
	battle, err := match.NewCompetitiveBattleWithRuleConfig(19, 1701, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2},
	}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule,
		PlayerLifecycle: match.CompetitivePlayerTimedRespawn, Objective: match.CompetitiveObjectiveTankBase,
		TeamTopology: match.CompetitiveTeamsOpposed})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

func TestQQT1TankReliableDuplicateAfterRespawnDoesNotEliminateAgain(t *testing.T) {
	server, _, _ := newRoomPeerUDPTestServer(t)
	battle := qqt1TankBattle(t)
	packets := qqt1TankDeath(t, 2, 2, 10000)
	qqt1TankConsume(t, battle, packets)
	if err := battle.RecordRespawn(2); err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{19: battle}
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 2
	session := &connectionSession{UIN: 2, Profile: profile, CurrentGameID: 19}
	payload, err := game.MarshalGameEventPayload(2, 50, game.NotifyPlayerDieEvent, packets[0].Messages[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	packet := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, 2, 2, payload)
	result, err := server.handleCompetitiveDeath(session, packet)
	if err != nil || len(result.response) == 0 || result.roomSettlement != nil {
		t.Fatalf("reliable duplicate=%+v err=%v", result, err)
	}
	if qqt1DestroyBlueBase(t, battle).NewlyConcluded {
		t.Fatal("late reliable duplicate killed respawned player")
	}
}

func TestQQT1TankFirstFastDeathRetainsSceneWireAndIndexes(t *testing.T) {
	battle := qqt1TankBattle(t)
	packets := qqt1TankDeath(t, 2, 2, 10000)
	before, err := packets[0].MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	filtered, settlement, err := normalizeCompetitiveTankFastPackages(&Server{}, packets, battle)
	if err != nil || settlement != nil {
		t.Fatalf("normalizer=%+v / %v", settlement, err)
	}
	filtered, err = normalizeCompetitiveNativeRelayFastPackages(filtered, battle, nil)
	if err != nil || len(filtered) != 1 {
		t.Fatalf("first death missing from scene relay: %+v / %v", filtered, err)
	}
	after, err := filtered[0].MarshalNetworkBinary()
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("first scene notification changed: %x -> %x / %v", before, after, err)
	}
	filtered, settlement, err = normalizeCompetitiveTankFastPackages(&Server{}, packets, battle)
	if err != nil || settlement != nil || len(filtered) != 0 {
		t.Fatalf("duplicate fast death=%+v settlement=%+v err=%v", filtered, settlement, err)
	}
}

func TestQQT1TankNonPlayerDeathKeepsExistingNativeRelayDedup(t *testing.T) {
	battle := qqt1TankBattle(t)
	packets := qqt1TankDeath(t, 1, 30001, 10000)
	filtered, settlement, err := normalizeCompetitiveTankFastPackages(&Server{}, packets, battle)
	if err != nil || settlement != nil || len(filtered) != 1 {
		t.Fatalf("non-player event: %+v %+v %v", filtered, settlement, err)
	}
	filtered, err = normalizeCompetitiveNativeRelayFastPackages(filtered, battle, nil)
	if err != nil || len(filtered) != 1 {
		t.Fatalf("first native relay lost: %+v %v", filtered, err)
	}
	filtered, _, err = normalizeCompetitiveTankFastPackages(&Server{}, packets, battle)
	if err != nil {
		t.Fatal(err)
	}
	filtered, err = normalizeCompetitiveNativeRelayFastPackages(filtered, battle, nil)
	if err != nil || len(filtered) != 0 {
		t.Fatalf("native duplicate relay changed: %+v %v", filtered, err)
	}
}

func TestQQT1TankFastLifecycleAndBaseReportsKeepWireOrder(t *testing.T) {
	battle := qqt1TankBattle(t)
	death := qqt1TankDeath(t, 1, 2, 10000)[0].Messages[0]
	body, err := (game.PlayerReliveEvent{PlayerID: 2, ClientTime: 20000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	packet := game.GameplayDataPackage{PlayerID: 1, GameID: 19,
		MessageIndexes: []uint32{1, 2}, Messages: []game.BattleMessageData{death, {DataID: game.NotifyPlayerRelive, Data: body}}}
	for hit := 0; hit < 10; hit++ {
		body := make([]byte, 10)
		binary.BigEndian.PutUint16(body[0:2], 1)
		binary.BigEndian.PutUint32(body[2:6], uint32(30000+hit))
		binary.BigEndian.PutUint16(body[6:8], 2)
		binary.BigEndian.PutUint16(body[8:10], 0xfff6)
		packet.Messages = append(packet.Messages, game.BattleMessageData{DataID: uint32(game.RequestTankBaseHP), Data: body})
		packet.MessageIndexes = append(packet.MessageIndexes, uint32(3+hit))
	}
	server, _, _ := newRoomPeerUDPTestServer(t)
	filtered, settlement, err := normalizeCompetitiveTankFastPackages(server, []game.GameplayDataPackage{packet}, battle)
	if err != nil || settlement != nil || len(filtered) != 1 || len(filtered[0].Messages) != 12 {
		t.Fatalf("ordered death/respawn/base batch: packets=%+v settlement=%+v err=%v", filtered, settlement, err)
	}
	if qqt1TankConsume(t, battle, qqt1TankDeath(t, 2, 2, 40000)) == nil {
		t.Fatal("fresh death after zero base did not conclude")
	}
}

func TestQQT1TankFastRejectsOtherPlayersDeathAndPeerRespawn(t *testing.T) {
	battle := qqt1TankBattle(t)
	if _, _, err := normalizeCompetitiveTankFastPackages(&Server{}, qqt1TankDeath(t, 2, 1, 10000), battle); err == nil {
		t.Fatal("peer forged another participant's death")
	}
	body, err := (game.PlayerReliveEvent{PlayerID: 2, ClientTime: 20000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	packets := []game.GameplayDataPackage{{PlayerID: 2, GameID: 19, MessageIndexes: []uint32{2}, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerRelive, Data: body}}}}
	if _, _, err := normalizeCompetitiveTankFastPackages(&Server{}, packets, battle); err == nil {
		t.Fatal("non-arbitrator respawn accepted")
	}
	// An unauthorised attempt must not poison the legitimate death's dedup key.
	if qqt1TankConsume(t, battle, qqt1TankDeath(t, 1, 1, 10000)) != nil {
		t.Fatal("death with intact base concluded")
	}
}

func qqt1TankDeath(t *testing.T, reporter, target uint16, clock uint32) []game.GameplayDataPackage {
	t.Helper()
	body, err := (game.PlayerDeathEvent{PlayerID: target, ClientTime: clock, PosX: 120, PosY: 120}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return []game.GameplayDataPackage{{PlayerID: reporter, GameID: 19, MessageIndexes: []uint32{clock},
		Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerDieEvent, Data: body}}}}
}

func qqt1TankConsume(t *testing.T, battle *match.CompetitiveBattle, packets []game.GameplayDataPackage) *competitiveRoomSettlementCommit {
	t.Helper()
	filtered, settlement, err := normalizeCompetitiveTankFastPackages(&Server{}, packets, battle)
	if err != nil {
		t.Fatal(err)
	}
	if settlement != nil {
		return settlement
	}
	filtered, err = normalizeCompetitiveNativeRelayFastPackages(filtered, battle, nil)
	if err != nil {
		t.Fatal(err)
	}
	settlement, err = consumeCompetitiveFastPackages(filtered, battle)
	if err != nil {
		t.Fatal(err)
	}
	return settlement
}

func qqt1DestroyBlueBase(t *testing.T, battle *match.CompetitiveBattle) match.CompetitiveResolution {
	t.Helper()
	var resolution match.CompetitiveResolution
	for i := 0; i < 10; i++ {
		result, err := battle.RecordTankBaseHPChange(1, 2, -10)
		if err != nil {
			t.Fatal(err)
		}
		resolution = result.Resolution
	}
	return resolution
}

func TestQQT1TankFastDeathAfterBaseDestructionSettles(t *testing.T) {
	for _, reporter := range []uint16{1, 2} {
		t.Run(map[uint16]string{1: "arbitrator", 2: "self"}[reporter], func(t *testing.T) {
			battle := qqt1TankBattle(t)
			if qqt1DestroyBlueBase(t, battle).NewlyConcluded {
				t.Fatal("living player must keep destroyed-base team viable")
			}
			settlement := qqt1TankConsume(t, battle, qqt1TankDeath(t, reporter, 2, 20000))
			if settlement == nil {
				t.Fatal("fast-only death after zero-HP base did not settle")
			}
			for _, result := range settlement.GameOver.Results {
				if result.PlayerID == 1 && result.Result != game.GameResultWin {
					t.Fatalf("red result=%+v", result)
				}
				if result.PlayerID == 2 && result.Result != game.GameResultLoss {
					t.Fatalf("blue result=%+v", result)
				}
			}
			if qqt1TankConsume(t, battle, qqt1TankDeath(t, reporter, 2, 20000)) != nil {
				t.Fatal("duplicate death settled twice")
			}
		})
	}
}

func TestQQT1TankFastDeathBeforeBaseDestructionSettles(t *testing.T) {
	battle := qqt1TankBattle(t)
	if qqt1TankConsume(t, battle, qqt1TankDeath(t, 2, 2, 10000)) != nil {
		t.Fatal("death with intact base settled early")
	}
	resolution := qqt1DestroyBlueBase(t, battle)
	if !resolution.NewlyConcluded || resolution.WinnerTeamID != 1 {
		t.Fatalf("base destroyed after fast-only death=%+v", resolution)
	}
}

func TestQQT1TankFastRespawnKeepsPlayerAliveUntilNextDeath(t *testing.T) {
	battle := qqt1TankBattle(t)
	qqt1TankConsume(t, battle, qqt1TankDeath(t, 2, 2, 10000))
	body, err := (game.PlayerReliveEvent{PlayerID: 2, ClientTime: 20000, Row: 3, Col: 4}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	packets := []game.GameplayDataPackage{{PlayerID: 1, GameID: 19, MessageIndexes: []uint32{20}, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerRelive, Data: body}}}}
	qqt1TankConsume(t, battle, packets)
	if qqt1DestroyBlueBase(t, battle).NewlyConcluded {
		t.Fatal("respawned avatar was treated as dead when base reached zero")
	}
	if qqt1TankConsume(t, battle, qqt1TankDeath(t, 2, 2, 10000)) != nil {
		t.Fatal("old duplicate death eliminated respawned avatar")
	}
	if qqt1TankConsume(t, battle, qqt1TankDeath(t, 2, 2, 30000)) == nil {
		t.Fatal("fresh death after respawn did not settle")
	}
}
