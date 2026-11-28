package probe

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func petrificationProbeFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	s, a, b := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	state, err := s.sessionRoom(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.UpdateMatchSettings(a.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(511), GameType: roomstate.GameTypeCompetitiveNoItem}); err != nil {
		t.Fatal(err)
	}
	if _, err = state.SetReady(b.Profile.PlayerID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = s.worldState().StartMatchWithID(a.UIN, 1); err != nil {
		t.Fatal(err)
	}
	a.CurrentGameID, a.CurrentMapID = 1, 511
	b.CurrentGameID, b.CurrentMapID = 1, 511
	s.serverLifecycle = newServerLifecycle()
	t.Cleanup(func() { _ = s.Close() })
	if err := s.replaceCompetitiveBattle(1, 511, 1, []match.CompetitiveParticipant{{UIN: a.UIN, PlayerID: 1, RoleID: 7, TeamID: 1}, {UIN: b.UIN, PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{
		ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerPermanentElimination, Objective: match.CompetitiveObjectiveBoss,
		TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "ghost_griffin", BossSkills: map[uint16][]uint16{30001: {1, 2}},
	}); err != nil {
		t.Fatal(err)
	}
	battle, _ := s.competitiveBattle(1)
	battle.ConfigurePetrification(map[uint16][2]uint16{1: {60, 100}, 2: {100, 100}})
	for _, p := range []*connectionSession{a, b} {
		p.petrificationReady.Store(true)
		p.lastPacket.Store(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, p.Profile.PlayerID, p.UIN, nil))
	}
	return s, a, b, battle
}
func petrificationRecords(t *testing.T, s *Server, p *connectionSession, w *roundDispatchWrittenConn) []string {
	t.Helper()
	var records []string
	for _, packet := range matchStartDeliveredPackets(t, s, p, w) {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n+6 > len(packet.Payload) {
			t.Fatal("truncated state")
		}
		text := string(packet.Payload[6 : 6+n])
		if strings.HasPrefix(text, "QQT_PETRIFY|") {
			records = append(records, text)
		}
	}
	return records
}
func TestPetrificationReliableWarningReachesBothPlayers(t *testing.T) {
	s, owner, peer, b := petrificationProbeFixture(t)
	wires := retryTimerRecordWires(s, []*connectionSession{owner, peer})
	for _, p := range []*connectionSession{owner, peer} {
		wire := s.petrificationPrefix(1, p, p.packetTemplate())
		if len(wire) == 0 {
			t.Fatal("missing ordered pre-GAME_BEGIN ARM")
		}
	}
	body, _ := (game.NPCUseSkillEvent{ObjectID: 2, Time: 1000, SkillID: 2}).MarshalNetworkBinary()
	r := sendReliableBossRuleEvent(t, s, owner, 1, game.NotifyNPCUseSkill, body)
	if len(r.response) == 0 || r.afterResponse == nil || len(r.followUp) != 0 {
		t.Fatalf("missing committed state callback: %+v", r)
	}
	r.afterResponse()
	first := petrificationRecords(t, s, owner, wires[0])
	second := petrificationRecords(t, s, peer, wires[1])
	if len(first) != 1 || len(second) != 1 || first[0] != second[0] || !strings.Contains(first[0], "|1,2,30001,") {
		t.Fatalf("different/missing reliable snapshots %v / %v", first, second)
	}
	_, casts := b.Petrifications(time.Now())
	if len(casts) != 1 || casts[0].StartAt-casts[0].WarnAt != 3000 || casts[0].EndAt-casts[0].StartAt != 5000 {
		t.Fatal(casts)
	}
	repeat := sendReliableBossRuleEvent(t, s, owner, 2, game.NotifyNPCUseSkill, body)
	if repeat.afterResponse != nil {
		t.Fatal("duplicate scheduled another warning/timer")
	}
	forged := sendReliableBossRuleEvent(t, s, peer, 3, game.NotifyNPCUseSkill, body)
	if len(forged.response) != 0 || forged.afterResponse != nil {
		t.Fatal("peer forged boss skill")
	}
}
func TestPetrificationBlocksRawAndReliableActionsOnlyForTarget(t *testing.T) {
	s, owner, _, b := petrificationProbeFixture(t)
	if _, ok := b.BeginPetrification(1, 30001, 2, 1000, time.Now().Add(-4*time.Second)); !ok {
		t.Fatal("cast")
	}
	for _, id := range []uint16{1, 2, 30001} {
		body, _ := (game.PlayerUseBombEvent{PlayerID: id, ClientTime: 5000, BombID: 1, Row: 2, Column: 2, Power: 1}).MarshalNetworkBinary()
		e := game.GameEvent{Schema: game.PlayerUseBomb, Body: body}
		err := validatePetrificationEvent(b, e)
		if (err != nil) != (id == 2) {
			t.Fatalf("bubble guard id=%d err=%v", id, err)
		}
	}
	for _, tick := range []uint32{3999, 4000} {
		body, _ := (game.PlayerMove{PlayerID: 2, Entries: []game.PlayerMoveEntry{{PlayerID: 2, Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: tick, CurrentPosX: 100, CurrentPosY: 100, EndPosX: 140, EndPosY: 100, WalkAndDirection: 0x10, Speed: 5}}}}).MarshalNetworkBinary()
		packet := game.GameplayDataPackage{PlayerID: 2, GameID: 1, Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema), Data: body}}}
		err := validateNativeEventActors(packet, 2, b, nil)
		if (err != nil) != (tick >= 4000) {
			t.Fatalf("raw movement tick=%d err=%v", tick, err)
		}
	}
	body, _ := (game.PlayerUseBombEvent{PlayerID: 2, ClientTime: 5000, BombID: 1, Row: 2, Column: 2, Power: 1}).MarshalNetworkBinary()
	r := sendReliableBossRuleEvent(t, s, owner, 10, game.PlayerUseBomb, body)
	if len(r.response) != 0 || r.afterResponse != nil {
		t.Fatal("reliable frozen placement accepted")
	}
}
func TestPetrificationClockOptInAndLateArm(t *testing.T) {
	s, owner, _, _ := petrificationProbeFixture(t)
	wires := retryTimerRecordWires(s, []*connectionSession{owner})
	owner.petrificationReady.Store(false)
	if len(s.petrificationPrefix(1, owner, owner.packetTemplate())) != 0 {
		t.Fatal("machine text sent to old client")
	}
	r := s.handlePetrificationCommand(owner, nil, []string{"petrify", "sync", "123"})
	if r.postResponse == nil || !owner.petrificationReady.Load() {
		t.Fatal(r)
	}
	r.postResponse()
	records := petrificationRecords(t, s, owner, wires[0])
	if len(records) != 3 || !strings.HasPrefix(records[0], "QQT_PETRIFY|S|123|") || !strings.HasPrefix(records[1], "QQT_PETRIFY|A|") || !strings.HasPrefix(records[2], "QQT_PETRIFY|F2|") {
		t.Fatal("late clock/arm ordering", records)
	}
}

func TestPetrificationFreezeReportBoundToTargetConnection(t *testing.T) {
	s, owner, peer, battle := petrificationProbeFixture(t)
	p, ok := battle.BeginPetrification(1, 30001, 2, 1000, time.Now().Add(-3*time.Second))
	if !ok {
		t.Fatal("cast rejected")
	}
	wire, mapID, nonce := battle.PetrificationIdentity()
	args := []string{"petrify", "freeze", nonce, fmt.Sprint(wire), fmt.Sprint(mapID), fmt.Sprint(p.Sequence), "340", "300"}
	if r := s.handlePetrificationCommand(owner, nil, args); r.postResponse != nil {
		t.Fatal("other player confirmed target position")
	}
	bad := append([]string(nil), args...)
	bad[2] = strings.Repeat("b", 32)
	if r := s.handlePetrificationCommand(peer, nil, bad); r.postResponse != nil {
		t.Fatal("stale nonce accepted")
	}
	r := s.handlePetrificationCommand(peer, nil, args)
	if r.result != "qqt_petrification_freeze_confirmed" || r.postResponse == nil {
		t.Fatal(r)
	}
	_, casts := battle.Petrifications(time.Now())
	if len(casts) != 1 || !casts[0].PositionConfirmed || casts[0].X != 340 || casts[0].Y != 300 {
		t.Fatal(casts)
	}
	args[6] = "500"
	if r := s.handlePetrificationCommand(peer, nil, args); r.postResponse != nil {
		t.Fatal("replay moved statue")
	}
}

func TestPetrificationInitializesFromGameBeginSpawnRoster(t *testing.T) {
	s, a, b, _ := petrificationProbeFixture(t)
	fresh, err := match.NewCompetitiveBattleWithRuleConfig(1, 511, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{
		ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerPermanentElimination, Objective: match.CompetitiveObjectiveBoss,
		TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "ghost_griffin", BossSkills: map[uint16][]uint16{30001: {1, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.competitiveBattles[1] = fresh
	data := game.GameBeginData{GameID: 1, MapID: 511, SpawnSeed: 123, Players: []game.PlayerGameInfo{{PlayerID: a.Profile.PlayerID, TeamID: 1}, {PlayerID: b.Profile.PlayerID, TeamID: 1}}}
	m := mapdata.CompetitiveMap{ID: 511, SpawnGroupA: []mapdata.CompetitiveCell{{Row: 1, Col: 1}, {Row: 2, Col: 2}, {Row: 3, Col: 3}, {Row: 4, Col: 4}}}
	s.initializePetrification(data, m)
	if _, _, nonce := fresh.PetrificationIdentity(); len(nonce) != 32 {
		t.Fatal("GAME_BEGIN did not arm a scoped round")
	}
	p, ok := fresh.BeginPetrification(1, 0, 2, 1000, time.Now())
	if !ok || p.X%40 != 20 || p.Y%40 != 20 || p.X < 60 || p.X > 180 || p.X != p.Y {
		t.Fatalf("spawn position %+v/%v", p, ok)
	}
}
