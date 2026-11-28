package probe

// Source-only protocol fixtures and real UDP sockets. Client.exe is never run.
// qqt2_pair_startup_test.go supplies the empty-table login/Type1 fixture.
import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func pairRule7Catalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{
		"map/mapDesc.py":            []byte("(1601, 'pve', 'unused metadata', 15, 13, 4, 'pve01.map', 'x', 'x', 0, '', 1, 3),\n"),
		"map/pve01.map":             []byte("unused-pve-catalog-entry"),
		"config/Continue.ini":       []byte("[public]\ncontinuenum=1\n[continue1]\nmaps=1601\n"),
		"object/mapElem/mapElem.py": []byte("class QQTMapElem1(QQTMapElem):\n    imageID = 1\n    GridAttr = (0,)\n"),
	}
	for mapID, nativeRule := range map[uint32]uint32{13: 1, 819: 3, 1001: 4, 1302: 7, 1401: 8} {
		name := fmt.Sprintf("pair%d.map", mapID)
		files["map/mapDesc.py"] = append(files["map/mapDesc.py"], []byte(fmt.Sprintf("(%d, 'machine', 'protocol fixture', 15, 13, 8, '%s', 'x', 'x', 0, '', 1, 0),\n", mapID, name))...)
		data := make([]byte, 12+3*15*13*4+5*4)
		binary.LittleEndian.PutUint32(data[0:4], 3)
		binary.LittleEndian.PutUint32(data[4:8], nativeRule)
		binary.LittleEndian.PutUint32(data[8:12], 8)
		files["map/"+name] = data
	}
	for name, data := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func pairRule7Battle(t *testing.T, mapID uint32) *match.CompetitiveBattle {
	t.Helper()
	objective := map[uint32]match.CompetitiveObjectiveKind{13: match.CompetitiveObjectiveNone, 819: match.CompetitiveObjectiveBun, 1001: match.CompetitiveObjectiveWrestle, 1302: match.CompetitiveObjectiveNone, 1401: match.CompetitiveObjectiveNone}[mapID]
	config := match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerTimedRespawn, Objective: objective}
	if mapID == 1302 || mapID == 1401 {
		config.PlayerLifecycle = match.CompetitivePlayerNativeDurability
		config.NativeHitLimit = 4
	}
	b, err := match.NewCompetitiveBattleWithRuleConfig(77, mapID, 1, []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}}, config)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pairRule7Room(t *testing.T, mapID uint32) *pairStartupChain {
	t.Helper()
	r := pairNewStartupChain(t, false)
	state, _ := r.f.server.worldState().Room(7)
	if _, err := state.UpdateMatchSettings(1, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(mapID), GameType: roomstate.GameTypeCompetitiveNoItem}); err != nil {
		t.Fatal(err)
	}
	if _, err := state.SetReady(2, true); err != nil {
		t.Fatal(err)
	}
	if _, err := r.f.server.worldState().StartMatchWithID(r.f.players[0].UIN, 77); err != nil {
		t.Fatal(err)
	}
	r.f.server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: pairRule7Battle(t, mapID)}
	r.f.server.mapCatalog = pairRule7Catalog(t)
	for _, p := range r.f.players {
		p.CurrentGameID = 77
		p.CurrentMapID = mapID
	}
	for i := 0; i < 2; i++ {
		r.type1(t, i, r.mode1[i], true)
	}
	return r
}

func pairRule7Skill(t *testing.T, target uint16) []byte {
	t.Helper()
	body, err := (game.WrestleAction{SkillType: 0x21, FirstTeam: 1, PlayerPos: 0x65, PlayerID: target, Time: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func pairOrdinaryPickup(t *testing.T, target uint16) []byte {
	t.Helper()
	body, err := (game.PlayerItemEvent{PlayerID: target, ClientTime: 900, ItemID: 1, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestPairRule7SkillBoundary(t *testing.T) {
	s := &Server{mapCatalog: pairRule7Catalog(t)}
	for _, tc := range []struct {
		name           string
		sender, target uint16
		mapID, stage   uint32
		delta          int
		allow          bool
	}{
		{"host_self", 1, 1, 1302, 77, 0, true},
		{"host_other", 1, 2, 1302, 77, 0, true},
		{"non_host_self", 2, 2, 1302, 77, 0, false},
		{"unknown_target", 1, 9, 1302, 77, 0, false},
		{"npc_target", 1, 30001, 1302, 77, 0, false},
		{"unproven_rule1", 1, 2, 13, 77, 0, false},
		{"unproven_rule3", 1, 2, 819, 77, 0, false},
		{"unproven_rule4", 1, 2, 1001, 77, 0, false},
		{"unproven_rule8", 1, 2, 1401, 77, 0, false},
		{"stale_stage", 1, 2, 1302, 76, 0, false},
		{"short_body", 1, 2, 1302, 77, -1, false},
		{"trailing_byte", 1, 2, 1302, 77, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := pairRule7Skill(t, tc.target)
			if tc.delta == -1 {
				body = body[:len(body)-1]
			} else if tc.delta == 1 {
				body = append(body, 0)
			}
			pkg := game.GameplayDataPackage{PlayerID: tc.sender, GameID: tc.stage, Messages: []game.BattleMessageData{{DataID: game.NotifyWrestleSkill, Data: body}}}
			battle := pairRule7Battle(t, tc.mapID)
			err := s.validateNativeMachinePackages([]game.GameplayDataPackage{pkg}, tc.sender, battle)
			if err == nil {
				err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{pkg}, tc.sender, 77, battle, nil)
			}
			if (err == nil) != tc.allow {
				t.Fatalf("allow=%t error=%v", tc.allow, err)
			}
		})
	}
}

func pairRule7Mixed(t *testing.T, sender, target uint16, stage uint32, invalidSkill bool) []byte {
	t.Helper()
	move := make([]byte, 29)
	binary.BigEndian.PutUint16(move, sender)
	move[2] = 1
	binary.BigEndian.PutUint32(move[len(move)-4:], 900)
	hit, err := (game.PlayerExplodedEvent{PlayerID: 2, ClientTime: 1000, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	death, err := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 1100, PosX: 40, PosY: 80}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	skill := pairRule7Skill(t, target)
	if invalidSkill {
		skill = append(skill, 0)
	}
	batch := game.GameplayBatch{GameID: stage, AckFirstIndex: 1, AckLastIndex: 8, AckMask: 0x93, Entries: []game.GameplayBatchEntry{
		{Index: 3, Package: game.GameplayDataPackage{PlayerID: sender, GameID: stage, MessageIndexes: []uint32{3, 4, 5, 6}, Messages: []game.BattleMessageData{
			{DataID: uint32(game.PlayerMoveSchema), Sequence: 3, Data: move},
			{DataID: game.NotifyPlayerGetItem, Sequence: 4, Data: pairOrdinaryPickup(t, 2)},
			{DataID: game.PlayerBeExploded, Sequence: 5, Data: hit},
			{DataID: game.NotifyPlayerDieEvent, Sequence: 6, Data: death},
		}}},
		{Index: 4, Package: game.GameplayDataPackage{PlayerID: sender, GameID: stage, MessageIndexes: []uint32{7}, Messages: []game.BattleMessageData{{DataID: game.NotifyWrestleSkill, Sequence: 7, Data: skill}}}},
	}}
	payload, err := game.EncodeQQTPPPGameplayBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func pairRule7UDP(t *testing.T, r *pairStartupChain, from int, payload []byte, expect bool) {
	t.Helper()
	sender, target := r.f.players[from], r.f.players[1-from]
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: sender.UIN, PlayerID: sender.routingPlayerID(), PacketNumber: 11}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		r.f.dispatch(t, r.mode1[from], wire)
		got := r.f.collect(t)
		if !expect {
			if len(got) != 0 {
				t.Fatalf("unauthorized batch reached UDP peer, attempt=%d", attempt)
			}
			continue
		}
		if len(got) != 1 || len(got[r.mode1[1-from]]) != 1 {
			t.Fatalf("expected exact native batch: attempt=%d got=%v log=%s", attempt, got, r.log.String())
		}
		packet, err := game.DecodeLegacyUDPControlPacket(got[r.mode1[1-from]][0])
		if err != nil || packet.Multicast == nil || !bytes.Equal(packet.Multicast.Data, payload) {
			t.Fatal("native batch/ACK changed")
		}
	}
}

func TestPairRule7PickupDeathMixedUDP(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from     int
		target   uint16
		mapID    uint32
		stage    uint32
		badShape bool
		allow    bool
	}{
		{"host_movement_pickup_hit_death_skill_ack", 0, 2, 1302, 77, false, true},
		{"non_host_notify", 1, 2, 1302, 77, false, false},
		{"unknown_skill_target", 0, 9, 1302, 77, false, false},
		{"wrong_rule", 0, 2, 13, 77, false, false},
		{"stale_stage", 0, 2, 1302, 76, false, false},
		{"trailing_skill_byte", 0, 2, 1302, 77, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := pairRule7Room(t, tc.mapID)
			pairRule7UDP(t, r, tc.from, pairRule7Mixed(t, r.f.players[tc.from].routingPlayerID(), tc.target, tc.stage, tc.badShape), tc.allow)
		})
	}
}

func TestPairRule7SkillReliableMirror(t *testing.T) {
	for _, tc := range []struct {
		name           string
		from           int
		schema, target uint16
		mapID          uint32
		allow          bool
	}{
		{"host_notify_self", 0, game.NotifyWrestleSkill, 1, 1302, true},
		{"host_notify_other", 0, game.NotifyWrestleSkill, 2, 1302, true},
		{"peer_forged_notify", 1, game.NotifyWrestleSkill, 2, 1302, false},
		{"host_unknown_notify", 0, game.NotifyWrestleSkill, 9, 1302, false},
		{"unproven_rule_notify", 0, game.NotifyWrestleSkill, 2, 1001, false},
		{"peer_self_request_rule7", 1, game.RequestWrestle, 2, 1302, true},
		{"host_self_request_rule7", 0, game.RequestWrestle, 1, 1302, true},
		{"peer_forged_request", 1, game.RequestWrestle, 1, 1302, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := pairRule7Room(t, tc.mapID)
			result := sendReliableBossRuleEvent(t, r.f.server, r.f.players[tc.from], 1, tc.schema, pairRule7Skill(t, tc.target))
			if (len(result.response) != 0) != tc.allow {
				t.Fatalf("allow=%t response=%d result=%s log=%s", tc.allow, len(result.response), result.result, r.log.String())
			}
			if len(result.followUp) != 0 || result.afterResponse != nil {
				t.Fatal("native rule7 copy generated a second scene downlink")
			}
		})
	}
}

func TestPairCompetitivePickupReliableControls(t *testing.T) {
	for _, mapID := range []uint32{13, 1302} {
		for _, tc := range []struct {
			name           string
			from           int
			schema, target uint16
			allow          bool
		}{
			{"host_self_request", 0, game.RequestGetItem, 1, true},
			{"peer_self_request", 1, game.RequestGetItem, 2, true},
			{"host_self_confirm", 0, game.NotifyPlayerGetItem, 1, true},
			{"host_other_confirm", 0, game.NotifyPlayerGetItem, 2, true},
			{"peer_forged_confirm", 1, game.NotifyPlayerGetItem, 2, false},
			{"peer_other_request", 1, game.RequestGetItem, 1, false},
			{"host_other_request", 0, game.RequestGetItem, 2, false},
			{"host_unknown_confirm", 0, game.NotifyPlayerGetItem, 9, false},
		} {
			t.Run(fmt.Sprintf("map%d_%s", mapID, tc.name), func(t *testing.T) {
				r := pairRule7Room(t, mapID)
				for attempt := 0; attempt < 2; attempt++ {
					result := sendReliableBossRuleEvent(t, r.f.server, r.f.players[tc.from], uint32(attempt+1), tc.schema, pairOrdinaryPickup(t, tc.target))
					if (len(result.response) > 0) != tc.allow || len(result.followUp) != 0 || result.afterResponse != nil {
						t.Fatalf("allow=%t response=%d result=%s", tc.allow, len(result.response), result.result)
					}
					if tc.allow && !strings.Contains(result.result, "ack_get_item") {
						t.Fatalf("not pickup ACK: %s", result.result)
					}
				}
			})
		}
	}
}

func TestPairCompetitivePickupNativeRoundTrip(t *testing.T) {
	for _, mapID := range []uint32{13, 1302} {
		t.Run(fmt.Sprintf("map%d", mapID), func(t *testing.T) {
			r := pairRule7Room(t, mapID)
			for _, step := range []struct {
				from   int
				schema uint32
			}{{1, game.RequestGetItem}, {0, game.NotifyPlayerGetItem}} {
				payload, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, AckFirstIndex: 1, AckLastIndex: 4, AckMask: 9,
					Entries: []game.GameplayBatchEntry{{Index: 3, Package: game.GameplayDataPackage{PlayerID: r.f.players[step.from].routingPlayerID(), GameID: 77,
						MessageIndexes: []uint32{3}, Messages: []game.BattleMessageData{{DataID: step.schema, Data: pairOrdinaryPickup(t, 2)}}}}}})
				if err != nil {
					t.Fatal(err)
				}
				pairRule7UDP(t, r, step.from, payload, true)
			}
		})
	}
}
