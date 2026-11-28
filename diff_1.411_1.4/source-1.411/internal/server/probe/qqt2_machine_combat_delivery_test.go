package probe

// Regression coverage for native machine-mode critical messages. These tests
// exercise server handlers and real UDP receivers with a synthetic map catalog.
import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func qqt2MachineCombatRoom(t *testing.T, catalog *mapdata.Catalog, sameTeam bool) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	server, host, peer, _ := qqt2RuleTestRoom(t, catalog, 1302)
	team2 := byte(2)
	if sameTeam {
		team2 = 1
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, 1302, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, UIN: host.UIN, RoleID: 7, TeamID: 1},
		{PlayerID: 2, UIN: peer.UIN, RoleID: 8, TeamID: team2},
	}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerNativeDurability, NativeHitLimit: 4})
	if err != nil {
		t.Fatal(err)
	}
	server.competitiveBattles[77] = battle
	return server, host, peer, battle
}

func qqt2MachineCombatMessage(schema uint16, actor, destination uint16, tick uint32) game.BattleMessageData {
	var body []byte
	switch schema {
	case game.PlayerBeExploded, game.NotifyPlayerDieEvent:
		body = make([]byte, 11)
		binary.BigEndian.PutUint16(body, actor)
		binary.BigEndian.PutUint32(body[2:], tick)
		binary.BigEndian.PutUint16(body[6:], 40)
		binary.BigEndian.PutUint16(body[8:], 80)
	case game.PlayerBeHarmed:
		body = make([]byte, 13)
		binary.BigEndian.PutUint16(body, actor)
		binary.BigEndian.PutUint32(body[2:], tick)
		binary.BigEndian.PutUint16(body[6:], 40)
		binary.BigEndian.PutUint16(body[8:], 80)
	case game.RequestKillPlayer, game.RequestSavePlayer, game.NotifyPlayerSaved, game.NotifyPlayerKilled:
		body = make([]byte, 12)
		binary.BigEndian.PutUint16(body, actor)
		binary.BigEndian.PutUint32(body[2:], tick)
		binary.BigEndian.PutUint16(body[6:], destination)
		binary.BigEndian.PutUint16(body[8:], 40)
		binary.BigEndian.PutUint16(body[10:], 80)
		if schema == game.NotifyPlayerKilled {
			body = append(body, 0)
		}
	case game.RequestGetItem, game.NotifyPlayerGetItem:
		body = make([]byte, 14)
		binary.BigEndian.PutUint16(body, actor)
		binary.BigEndian.PutUint32(body[2:], tick)
		binary.BigEndian.PutUint32(body[6:], 101)
		binary.BigEndian.PutUint16(body[10:], 40)
		binary.BigEndian.PutUint16(body[12:], 80)
	default:
		panic("unsupported diagnostic schema")
	}
	return game.BattleMessageData{DataID: uint32(schema), Data: body, Sequence: tick, Time: tick, GameTime: tick}
}

func TestQQT2MachineCriticalEventsThreeIngress(t *testing.T) {
	catalog := pairRule7Catalog(t)
	for _, tc := range []struct {
		name                       string
		schema                     uint16
		sender, actor, destination uint16
		sameTeam                   bool
	}{
		{"secondary_hit_self", game.PlayerBeExploded, 2, 2, 0, false},
		{"host_hit_peer", game.PlayerBeExploded, 1, 2, 0, false},
		{"secondary_harm_self", game.PlayerBeHarmed, 2, 2, 0, false},
		{"host_harm_peer", game.PlayerBeHarmed, 1, 2, 0, false},
		{"secondary_kill_request", game.RequestKillPlayer, 2, 2, 1, false},
		{"host_forwards_peer_kill_request", game.RequestKillPlayer, 1, 2, 1, false},
		{"host_notifies_peer_killed_host", game.NotifyPlayerKilled, 1, 2, 1, false},
		{"secondary_death_self", game.NotifyPlayerDieEvent, 2, 2, 0, false},
		{"host_death_peer", game.NotifyPlayerDieEvent, 1, 2, 0, false},
		{"secondary_item_request", game.RequestGetItem, 2, 2, 0, false},
		{"host_item_notify", game.NotifyPlayerGetItem, 1, 2, 0, false},
	} {
		for _, channel := range []string{"Type2", "fast", "reliable"} {
			t.Run(tc.name+"/"+channel, func(t *testing.T) {
				server, host, peer, battle := qqt2MachineCombatRoom(t, catalog, tc.sameTeam)
				sender, target := host, peer
				if tc.sender == 2 {
					sender, target = peer, host
				}
				if tc.sameTeam {
					if err := battle.RecordTrapped(tc.destination); err != nil {
						t.Fatal(err)
					}
				}
				message := qqt2MachineCombatMessage(tc.schema, tc.actor, tc.destination, 1000)
				packet := adventurePickupTestPackage(tc.sender, 77, message)
				switch channel {
				case "Type2":
					qqt2RuleUDP(t, server, sender, target, packet, true)
				case "fast":
					var logs bytes.Buffer
					server.config.LogLevel, server.logWriter = "debug", &logs
					if !server.handleRoomFastPacket(sender, "combat-fast", encodeAdventurePickupFastTest(t, sender.UIN, target.Profile.PlayerID, packet)) {
						t.Fatal("fast closed connection")
					}
					if !bytes.Contains(logs.Bytes(), []byte("room_fast_gameplay_accounted")) {
						t.Fatalf("valid native event rejected: %s", logs.Bytes())
					}
				case "reliable":
					result := sendReliableBossRuleEvent(t, server, sender, 1, tc.schema, message.Data)
					if !result.handled || len(result.response) == 0 {
						t.Fatalf("valid native event rejected: %+v", result)
					}
					if len(result.followUp) != 0 || result.afterResponse != nil {
						t.Fatalf("reliable mirror unexpectedly emitted a scene: %+v", result)
					}
				}
			})
		}
	}
}

func TestQQT2MachineCriticalEventsRejectMalformedAndForeignSources(t *testing.T) {
	catalog := pairRule7Catalog(t)
	for _, channel := range []string{"Type2", "fast", "reliable"} {
		for _, kind := range []string{"hit_trailing_byte", "kill_truncated", "harm_other_human", "harm_unknown_target"} {
			t.Run(kind+"/"+channel, func(t *testing.T) {
				server, host, peer, _ := qqt2MachineCombatRoom(t, catalog, false)
				message := qqt2MachineCombatMessage(game.PlayerBeHarmed, 1, 0, 1000)
				switch kind {
				case "hit_trailing_byte":
					message = qqt2MachineCombatMessage(game.PlayerBeExploded, 2, 0, 1000)
					message.Data = append(message.Data, 0)
				case "kill_truncated":
					message = qqt2MachineCombatMessage(game.RequestKillPlayer, 2, 1, 1000)
					message.Data = message.Data[:11]
				case "harm_unknown_target":
					message = qqt2MachineCombatMessage(game.PlayerBeHarmed, 99, 0, 1000)
				}
				packet := adventurePickupTestPackage(2, 77, message)
				switch channel {
				case "Type2":
					qqt2RuleUDP(t, server, peer, host, packet, false)
				case "fast":
					var logs bytes.Buffer
					server.config.LogLevel, server.logWriter = "debug", &logs
					server.handleRoomFastPacket(peer, "combat-control", encodeAdventurePickupFastTest(t, peer.UIN, 1, packet))
					if bytes.Contains(logs.Bytes(), []byte("room_fast_gameplay_accounted")) || !bytes.Contains(logs.Bytes(), []byte("match_input_rejected_summary")) {
						t.Fatalf("bad control not rejected: %s", logs.Bytes())
					}
				case "reliable":
					result := sendReliableBossRuleEvent(t, server, peer, 1, uint16(message.DataID), message.Data)
					if len(result.response) != 0 {
						t.Fatalf("bad control ACKed: %+v", result)
					}
				}
			})
		}
	}
}

func TestQQT2MachineSkillBatchPreservesCriticalDelivery(t *testing.T) {
	catalog := pairRule7Catalog(t)
	// A legitimate host skill must not suppress any co-batched critical event.
	for _, critical := range []uint16{game.PlayerBeExploded, game.PlayerBeHarmed, game.RequestKillPlayer, game.NotifyPlayerKilled, game.NotifyPlayerDieEvent, game.NotifyPlayerGetItem} {
		t.Run(fmt.Sprintf("schema_%04X", critical), func(t *testing.T) {
			message := qqt2MachineCombatMessage(critical, 2, 1, 1000)
			for _, withSkill := range []bool{false, true} {
				t.Run(fmt.Sprintf("with_115B_%t", withSkill), func(t *testing.T) {
					server, host, peer, _ := qqt2MachineCombatRoom(t, catalog, false)
					messages := []game.BattleMessageData{message}
					if withSkill {
						body, err := (game.WrestleAction{SkillType: 0x21, FirstTeam: 1, PlayerPos: 0x65, PlayerID: 2, Time: 1001}).MarshalNetworkBinary()
						if err != nil {
							t.Fatal(err)
						}
						messages = append(messages, game.BattleMessageData{DataID: game.NotifyWrestleSkill, Data: body, Sequence: 1001, Time: 1001, GameTime: 1001})
					}
					packet := adventurePickupTestPackage(1, 77, messages...)
					qqt2RuleUDP(t, server, host, peer, packet, true)
					var logs bytes.Buffer
					server.config.LogLevel, server.logWriter = "debug", &logs
					server.handleRoomFastPacket(host, "combat-mirror", encodeAdventurePickupFastTest(t, host.UIN, 2, packet))
					if !bytes.Contains(logs.Bytes(), []byte("room_fast_gameplay_accounted")) {
						t.Fatalf("unexpected fast result: %s", logs.Bytes())
					}
					ack := sendReliableBossRuleEvent(t, server, host, 1, critical, message.Data)
					if len(ack.response) == 0 || len(ack.followUp) != 0 || ack.afterResponse != nil {
						t.Fatalf("reliable expected ACK without peer scene: %+v", ack)
					}
				})
			}
		})
	}
}

func TestQQT2MachineMirrorOrderingPreservesType2(t *testing.T) {
	catalog := pairRule7Catalog(t)
	for _, reliableFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("reliable_first_%t", reliableFirst), func(t *testing.T) {
			server, host, peer, battle := qqt2MachineCombatRoom(t, catalog, false)
			for hit := uint32(1); hit <= 1; hit++ {
				harm := qqt2MachineCombatMessage(game.PlayerBeHarmed, 2, 0, hit*100)
				death := qqt2MachineCombatMessage(game.NotifyPlayerDieEvent, 2, 0, hit*100+1)
				for _, item := range []struct {
					s      *connectionSession
					target *connectionSession
					m      game.BattleMessageData
				}{{host, peer, harm}, {peer, host, death}} {
					packet := adventurePickupTestPackage(item.s.Profile.PlayerID, 77, item.m)
					fast := func() {
						server.handleRoomFastPacket(item.s, "combat-order", encodeAdventurePickupFastTest(t, item.s.UIN, item.target.Profile.PlayerID, packet))
					}
					reliable := func() {
						result := sendReliableBossRuleEvent(t, server, item.s, hit*2, uint16(item.m.DataID), item.m.Data)
						if len(result.response) == 0 {
							t.Fatalf("mirror ACK missing: %+v", result)
						}
					}
					if reliableFirst {
						reliable()
						fast()
					} else {
						fast()
						reliable()
					}
				}
				// Use one socket lifetime: the old helper registers fresh Type1
				// sockets per call and cannot be used for unproved socket migration.
				// Both bookkeeping mirrors have run. The original combined scene
				// record and its native retransmit must remain byte-identical.
				qqt2RuleUDP(t, server, host, peer, adventurePickupTestPackage(1, 77, harm, death), true)
				if battle.IsConcluded() {
					t.Fatalf("hit %d conclusion=%t", hit, battle.IsConcluded())
				}
			}
		})
	}
}
