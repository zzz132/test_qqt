package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

type v2CombatFixture struct {
	server   *Server
	players  [4]*connectionSession
	sockets  [4]*net.UDPConn
	listener *net.UDPConn
	battle   *match.CompetitiveBattle
	logs     bytes.Buffer
	outer    uint16
	sequence uint32
}

func v2CombatMessage(schema uint16, actor, destination uint16, tick uint32) game.BattleMessageData {
	var body []byte
	switch schema {
	case game.PlayerBeExploded, game.NotifyPlayerDieEvent:
		body = make([]byte, 11)
	case game.PlayerBeHarmed:
		body = make([]byte, 13)
	case game.RequestKillPlayer, game.RequestSavePlayer, game.NotifyPlayerSaved, game.NotifyPlayerKilled:
		body = make([]byte, 12)
		if schema == game.NotifyPlayerKilled {
			body = append(body, 0)
		}
	default:
		panic("unsupported player combat test schema")
	}
	binary.BigEndian.PutUint16(body, actor)
	binary.BigEndian.PutUint32(body[2:], tick)
	if schema == game.RequestKillPlayer || schema == game.RequestSavePlayer || schema == game.NotifyPlayerSaved || schema == game.NotifyPlayerKilled {
		binary.BigEndian.PutUint16(body[6:], destination)
		binary.BigEndian.PutUint16(body[8:], 40)
		binary.BigEndian.PutUint16(body[10:], 80)
	} else {
		binary.BigEndian.PutUint16(body[6:], 40)
		binary.BigEndian.PutUint16(body[8:], 80)
	}
	return game.BattleMessageData{DataID: uint32(schema), Data: body, Sequence: tick, Time: tick, GameTime: tick}
}

func v2CombatRoom(t *testing.T, catalog *mapdata.Catalog, mapID uint32) *v2CombatFixture {
	t.Helper()
	f := &v2CombatFixture{}
	f.server, f.players[0], f.players[1] = newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	f.server.mapCatalog = catalog
	f.server.config.LogLevel = "debug"
	f.server.logWriter = &f.logs
	state, err := f.server.sessionRoom(f.players[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range state.Snapshot().Members {
		if member.PlayerID == 2 {
			member.TeamID = 1
			if _, err = state.UpdateMember(member); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := 2; i < 4; i++ {
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(i + 1)
		profile.GameInfo.RoleID = byte(i + 7)
		conn, client := net.Pipe()
		t.Cleanup(func() { conn.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		p := &connectionSession{UIN: 1000001 + uint32(i), Profile: profile, remoteAddress: fmt.Sprintf("127.0.0.1:%d", 41001+i), connection: conn}
		if err = f.server.worldState().EnterLobby(p.UIN, p.Profile); err != nil {
			t.Fatal(err)
		}
		if _, err = f.server.worldState().JoinRoom(p.UIN, p.Profile, 7, p.Profile.GameInfo.RoleID, 2); err != nil {
			t.Fatal(err)
		}
		p.setRoomID(7)
		p.worldUIN = p.UIN
		p.setUIN(p.UIN)
		f.server.liveSessions[conn] = p
		f.players[i] = p
	}
	if _, err = state.UpdateMatchSettings(1, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(mapID), GameType: roomstate.GameTypeCompetitiveNoItem}); err != nil {
		t.Fatal(err)
	}
	for _, p := range f.players[1:] {
		if _, err = state.SetReady(p.Profile.PlayerID, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = f.server.worldState().StartMatchWithID(f.players[0].UIN, 77); err != nil {
		t.Fatal(err)
	}
	selected, ok := catalog.CompetitiveMap(mapID)
	if !ok {
		t.Fatal("catalog map missing")
	}
	spec, ok := mapdata.LookupCompetitiveRuleByNativeID(selected.NativeRule)
	if !ok {
		t.Fatal("native rule missing")
	}
	lifecycle, err := competitivePlayerLifecycle(spec.PlayerLifecycle)
	if err != nil {
		t.Fatal(err)
	}
	conclusion := match.CompetitiveConclusionClientRule
	if selected.UsesServerElimination() {
		conclusion = match.CompetitiveConclusionOrdinaryElimination
	}
	participants := make([]match.CompetitiveParticipant, 0, 4)
	for i, p := range f.players {
		p.CurrentGameID = 77
		p.CurrentMapID = mapID
		participants = append(participants, match.CompetitiveParticipant{PlayerID: p.Profile.PlayerID, UIN: p.UIN, RoleID: p.Profile.GameInfo.RoleID, TeamID: byte(i/2 + 1)})
	}
	f.battle, err = match.NewCompetitiveBattleWithRuleConfig(77, mapID, 1, participants, match.CompetitiveRuleConfig{ConclusionPolicy: conclusion, PlayerLifecycle: lifecycle, Objective: competitiveObjective(spec.Objective), NativeHitLimit: spec.NativePlayerHitLimit})
	if err != nil {
		t.Fatal(err)
	}
	f.server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: f.battle}
	f.listener = listenRoomPeerUDPTest(t)
	t.Cleanup(func() { f.listener.Close() })
	for i, p := range f.players {
		s := listenRoomPeerUDPTest(t)
		f.sockets[i] = s
		t.Cleanup(func() { s.Close() })
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.Profile.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: uint16(s.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		f.server.handleLegacyUDPControl(f.listener, "game-udp", "v2-presence", f.listener.LocalAddr().String(), s.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, s, f.listener, presence)
	}
	return f
}

func (f *v2CombatFixture) tcp(t *testing.T, from int, message game.BattleMessageData, allow bool) tcpDispatchOutcome {
	t.Helper()
	p := f.players[from]
	f.sequence++
	payload, err := game.MarshalGameEventPayload(p.UIN, f.sequence, uint16(message.DataID), message.Data)
	if err != nil {
		t.Fatal(err)
	}
	wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, p.Profile.PlayerID, p.UIN, payload)
	p.mu.Lock()
	result := f.server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameEventRelay: true}}, p, "v2-reliable", "local", "remote", wire)
	p.mu.Unlock()
	if (len(result.response) > 0) != allow {
		t.Fatalf("reliable %04X from%d allow=%t result=%+v log=%s", message.DataID, from+1, allow, result, f.logs.Bytes())
	}
	if len(result.followUp) != 0 {
		t.Fatalf("reliable mirror duplicated scene: %04X", message.DataID)
	}
	return result
}
func (f *v2CombatFixture) fast(t *testing.T, from int, message game.BattleMessageData, allow bool) {
	t.Helper()
	p := f.players[from]
	f.logs.Reset()
	packet := adventurePickupTestPackage(p.Profile.PlayerID, 77, message)
	if !f.server.handleRoomFastPacket(p, "v2-fast", encodeAdventurePickupFastTest(t, p.UIN, f.players[(from+1)%4].Profile.PlayerID, packet)) {
		if allow {
			t.Fatal("fast closed connection")
		}
		return
	}
	if bytes.Contains(f.logs.Bytes(), []byte("room_fast_gameplay_accounted")) != allow {
		t.Fatalf("fast %04X from%d allow=%t logs=%s", message.DataID, from+1, allow, f.logs.Bytes())
	}
}
func (f *v2CombatFixture) udp(t *testing.T, from int, message game.BattleMessageData, stage uint32, allow bool) {
	t.Helper()
	p := f.players[from]
	to := (from + 1) % 4
	q := f.players[to]
	f.outer++
	payload, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: stage, Entries: []game.GameplayBatchEntry{{Index: f.outer, Package: adventurePickupTestPackage(p.Profile.PlayerID, stage, message)}}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: p.UIN, PlayerID: p.Profile.PlayerID, PacketNumber: uint32(f.outer)}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: q.UIN, PlayerID: q.Profile.PlayerID}}, Data: payload}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		f.server.handleLegacyUDPControl(f.listener, "game-udp", "v2-combat", f.listener.LocalAddr().String(), f.sockets[from].LocalAddr().(*net.UDPAddr), wire)
		deadline := time.Second
		if !allow {
			deadline = 20 * time.Millisecond
		}
		f.sockets[to].SetReadDeadline(time.Now().Add(deadline))
		buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
		n, _, err := f.sockets[to].ReadFromUDP(buffer)
		if !allow {
			if err == nil {
				t.Fatal("invalid Type2 reached peer")
			}
			if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("Type2 %04X from%d missing: %v logs=%s", message.DataID, from+1, err, f.logs.Bytes())
		}
		got, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
		if err != nil || got.Multicast == nil || !bytes.Equal(got.Multicast.Data, payload) {
			t.Fatalf("Type2 byte change: %v", err)
		}
	}
}
func (f *v2CombatFixture) mirror(t *testing.T, from int, message game.BattleMessageData, reliableFirst bool) {
	t.Helper()
	f.udp(t, from, message, 77, true)
	if reliableFirst {
		f.tcp(t, from, message, true)
		f.fast(t, from, message, true)
	} else {
		f.fast(t, from, message, true)
		f.tcp(t, from, message, true)
	}
	// A repeated audit while the same lifecycle state remains current.
	f.tcp(t, from, message, true)
	f.fast(t, from, message, true)
}
func v2Relive(t *testing.T, player uint16, at uint32) game.BattleMessageData {
	t.Helper()
	body, err := (game.PlayerReliveEvent{PlayerID: player, ClientTime: at, Row: 2, Col: 3}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.BattleMessageData{DataID: game.NotifyPlayerRelive, Data: body, Sequence: at, Time: at, GameTime: at}
}

func TestV2PlayerSyrupRescueKillDeathAcrossRules(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{104, 801, 1001, 1302, 1401} {
		for _, reliableFirst := range []bool{false, true} {
			for _, hostProxy := range []bool{false, true} {
				t.Run(fmt.Sprintf("map%d/reliableFirst_%t/hostProxy_%t", mapID, reliableFirst, hostProxy), func(t *testing.T) {
					f := v2CombatRoom(t, catalog, mapID)
					victimSender := 1
					if hostProxy {
						victimSender = 0
					}
					f.mirror(t, victimSender, v2CombatMessage(game.PlayerBeExploded, 2, 0, 100), reliableFirst)
					f.mirror(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 101), reliableFirst)
					f.mirror(t, 0, v2CombatMessage(game.NotifyPlayerSaved, 1, 2, 102), reliableFirst)
					stats, err := f.battle.PlayerStatistics(1)
					if err != nil || stats.RescueCount != 1 {
						t.Fatalf("rescue count=%+v err=%v", stats, err)
					}
					f.mirror(t, victimSender, v2CombatMessage(game.PlayerBeExploded, 2, 0, 200), reliableFirst)
					killerSender := 2
					if hostProxy {
						killerSender = 0
					}
					f.mirror(t, killerSender, v2CombatMessage(game.RequestKillPlayer, 3, 2, 201), reliableFirst)
					f.mirror(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 202), reliableFirst)
					if f.battle.UsesNativeDurability() {
						f.mirror(t, victimSender, v2CombatMessage(game.PlayerBeHarmed, 2, 0, 203), reliableFirst)
					}
					f.mirror(t, victimSender, v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 204), reliableFirst)
					stats, err = f.battle.PlayerStatistics(3)
					if err != nil || stats.KillCount != 1 {
						t.Fatalf("kill count=%+v err=%v", stats, err)
					}
					if mapID == 801 || mapID == 1001 {
						f.mirror(t, 0, v2Relive(t, 2, 300), reliableFirst)
						f.mirror(t, victimSender, v2CombatMessage(game.PlayerBeExploded, 2, 0, 400), reliableFirst)
						f.mirror(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 401), reliableFirst)
						stats, _ = f.battle.PlayerStatistics(1)
						if stats.RescueCount != 2 {
							t.Fatalf("after respawn rescue count=%+v", stats)
						}
					}
				})
			}
		}
	}
}

func TestV2PlayerTimedLateDeathAuditMustNotBlockRescue(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		for _, late := range []string{"none", "reliable_repeat", "first_reliable_after_fast"} {
			t.Run(fmt.Sprintf("map%d/%s", mapID, late), func(t *testing.T) {
				f := v2CombatRoom(t, catalog, mapID)
				death := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
				// Scene death and its fast audit precede the arbitrator's separate
				// confirmed kill/respawn uplink. The victim's reliable copy may lag.
				f.udp(t, 1, death, 77, true)
				f.fast(t, 1, death, true)
				if late != "first_reliable_after_fast" {
					f.tcp(t, 1, death, true)
				}
				f.tcp(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 101), true)
				f.tcp(t, 0, v2Relive(t, 2, 300), true)
				if late != "none" {
					f.tcp(t, 1, death, true)
				}
				f.tcp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 400), true)
				f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 401), true)
			})
		}
	}
}

func TestV2PlayerLifetimeMalformedAndStageControls(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{104, 801, 1001, 1302, 1401} {
		t.Run(fmt.Sprintf("map%d", mapID), func(t *testing.T) {
			f := v2CombatRoom(t, catalog, mapID)
			bad := v2CombatMessage(game.RequestSavePlayer, 1, 2, 100)
			bad.Data = bad.Data[:11]
			f.udp(t, 0, bad, 77, false)
			f.fast(t, 0, bad, false)
			f.tcp(t, 0, bad, false)
			f.udp(t, 0, v2CombatMessage(game.PlayerBeExploded, 2, 0, 100), 76, false)
			// Unrelated peer cannot report this player's reliable death.
			f.tcp(t, 2, v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100), false)
		})
	}
}

func TestV2PlayerFastDeathBeforeSeparateHostKillKeepsCredit(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		t.Run(fmt.Sprintf("map%d", mapID), func(t *testing.T) {
			f := v2CombatRoom(t, catalog, mapID)
			f.tcp(t, 1, v2CombatMessage(game.PlayerBeExploded, 2, 0, 90), true)
			f.fast(t, 1, v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100), true)
			f.tcp(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 101), true)
			stats, err := f.battle.PlayerStatistics(3)
			if err != nil || stats.KillCount != 1 {
				t.Fatalf("separate authenticated host kill lost credit: %+v err=%v", stats, err)
			}
		})
	}
}

func TestV2PlayerTimedEpochOldMirrorsAndNewIdentity(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		for _, hostProxy := range []bool{false, true} {
			for _, firstFast := range []bool{false, true} {
				for _, lateFastFirst := range []bool{false, true} {
					t.Run(fmt.Sprintf("map%d/host_%t/firstFast_%t/lateFast_%t", mapID, hostProxy, firstFast, lateFastFirst), func(t *testing.T) {
						f := v2CombatRoom(t, catalog, mapID)
						sender := 1
						if hostProxy {
							sender = 0
						}
						oldDeath := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
						if firstFast {
							f.fast(t, sender, oldDeath, true)
						} else {
							f.tcp(t, sender, oldDeath, true)
						}
						f.tcp(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 101), true)
						oldRelive := v2Relive(t, 2, 300)
						f.fast(t, 0, oldRelive, true)
						f.tcp(t, 0, oldRelive, true)
						f.udp(t, sender, oldDeath, 77, true)
						if lateFastFirst {
							f.fast(t, sender, oldDeath, true)
							f.tcp(t, sender, oldDeath, true)
						} else {
							f.tcp(t, sender, oldDeath, true)
							f.fast(t, sender, oldDeath, true)
						}
						f.tcp(t, sender, v2CombatMessage(game.PlayerBeExploded, 2, 0, 400), true)
						f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 401), true)

						// A different native identity remains new even when its clock
						// value is lower. The fix must not infer a time/cheat ordering.
						newDeath := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 50)
						f.fast(t, sender, newDeath, true)
						f.tcp(t, sender, newDeath, true)
						f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 501), false)
						f.tcp(t, 0, oldRelive, true)
						f.fast(t, 0, oldRelive, true)
						f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 502), false)
						f.tcp(t, 0, v2Relive(t, 2, 600), true)
						f.tcp(t, sender, v2CombatMessage(game.PlayerBeExploded, 2, 0, 601), true)
						f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 602), true)

						// The same native time belongs to a different participant.
						otherSender := 3
						if hostProxy {
							otherSender = 0
						}
						otherDeath := v2CombatMessage(game.NotifyPlayerDieEvent, 4, 0, 50)
						f.fast(t, otherSender, otherDeath, true)
						f.tcp(t, otherSender, otherDeath, true)
						f.tcp(t, 2, v2CombatMessage(game.RequestSavePlayer, 3, 4, 603), false)
						f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 604), true)
					})
				}
			}
		}
	}
}

func TestV2PlayerUnobservedLateDeathKeepsOriginalHandling(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		t.Run(fmt.Sprintf("map%d", mapID), func(t *testing.T) {
			f := v2CombatRoom(t, catalog, mapID)
			f.tcp(t, 0, v2CombatMessage(game.NotifyPlayerKilled, 3, 2, 101), true)
			f.tcp(t, 0, v2Relive(t, 2, 300), true)
			// This body has never been observed. Even though its client clock
			// is lower, it cannot be proven to belong to the previous life.
			f.tcp(t, 1, v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100), true)
			f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 401), false)
		})
	}
}

func TestV2PlayerTimedOldSessionStillRejected(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		for _, revoke := range []string{"left_room", "retired_login"} {
			t.Run(fmt.Sprintf("map%d/%s", mapID, revoke), func(t *testing.T) {
				f := v2CombatRoom(t, catalog, mapID)
				death := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
				f.fast(t, 1, death, true)
				if revoke == "left_room" {
					if _, err := f.server.leaveSessionRoom(f.players[1], roomstate.LeaveVoluntary); err != nil {
						t.Fatal(err)
					}
				} else {
					f.players[1].liveUIN.Store(0)
					f.players[1].transportClosed.Store(true)
				}
				f.tcp(t, 1, death, false)
				f.fast(t, 1, death, false)
				f.udp(t, 1, death, 77, false)
			})
		}
	}
}

func TestV2PlayerTimedUnauthorizedRespawnCannotAgeObservedDeath(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{801, 1001} {
		t.Run(fmt.Sprintf("map%d", mapID), func(t *testing.T) {
			f := v2CombatRoom(t, catalog, mapID)
			death := v2CombatMessage(game.NotifyPlayerDieEvent, 2, 0, 100)
			f.fast(t, 1, death, true)
			f.tcp(t, 1, v2Relive(t, 2, 300), false)
			f.fast(t, 1, v2Relive(t, 2, 300), false)
			bad := v2Relive(t, 2, 301)
			bad.Data = bad.Data[:7]
			f.tcp(t, 0, bad, false)
			f.fast(t, 0, bad, false)
			f.tcp(t, 1, death, true)
			f.tcp(t, 0, v2CombatMessage(game.RequestSavePlayer, 1, 2, 401), false)
		})
	}
}
