package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func qqt2RuleTestCatalog(t *testing.T) *mapdata.Catalog {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "runtime", "client-patched")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatalf("native rule fixture requires catalog: %v", err)
	}
	return catalog
}

func qqt2RuleTestRoom(t *testing.T, catalog *mapdata.Catalog, mapID uint32) (*Server, *connectionSession, *connectionSession, *match.CompetitiveBattle) {
	t.Helper()
	server, host, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.mapCatalog = catalog
	state, err := server.sessionRoom(host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.UpdateMatchSettings(host.Profile.PlayerID, roomstate.MatchSettings{Map: roomstate.FixedMapSelection(mapID), GameType: roomstate.GameTypeCompetitiveNoItem}); err != nil {
		t.Fatal(err)
	}
	if _, err = state.SetReady(peer.Profile.PlayerID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().StartMatchWithID(host.UIN, 77); err != nil {
		t.Fatal(err)
	}
	host.CurrentGameID, peer.CurrentGameID = 77, 77
	host.CurrentMapID, peer.CurrentMapID = mapID, mapID
	config := match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerTimedRespawn}
	if mapID == 1301 || mapID == 1401 {
		config.PlayerLifecycle, config.NativeHitLimit = match.CompetitivePlayerNativeDurability, 4
	}
	battle, err := match.NewCompetitiveBattleWithRuleConfig(77, mapID, 1, []match.CompetitiveParticipant{
		{PlayerID: 1, UIN: host.UIN, RoleID: 7, TeamID: 1}, {PlayerID: 2, UIN: peer.UIN, RoleID: 8, TeamID: 2},
	}, config)
	if err != nil {
		t.Fatal(err)
	}
	if mapID == 1401 {
		if err := battle.RegisterNativeNPCEntities([]uint16{30001}); err != nil {
			t.Fatal(err)
		}
	}
	server.competitiveBattles = map[uint32]*match.CompetitiveBattle{77: battle}
	return server, host, peer, battle
}

func qqt2RuleHarm(target uint16, loss uint16) game.BattleMessageData {
	body := make([]byte, 13)
	binary.BigEndian.PutUint16(body, target)
	binary.BigEndian.PutUint32(body[2:], 1000)
	binary.BigEndian.PutUint16(body[6:], 40)
	binary.BigEndian.PutUint16(body[8:], 80)
	binary.BigEndian.PutUint16(body[11:], loss)
	return game.BattleMessageData{DataID: game.PlayerBeHarmed, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
}

// Synthetic Type-2 packets go only to loopback test sockets. The same native
// bytes are submitted twice to ensure the guard preserves legal retransmits.
func qqt2RuleUDP(t *testing.T, server *Server, sender, target *connectionSession, packet game.GameplayDataPackage, allow bool) {
	t.Helper()
	listener, source, destination := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	defer listener.Close()
	defer source.Close()
	defer destination.Close()
	for _, setup := range []struct {
		s      *connectionSession
		socket *net.UDPConn
	}{{sender, source}, {target, destination}} {
		presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.s.UIN, PlayerID: setup.s.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := presence.Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(listener, "game-udp", "rule-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
	}
	payload, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 1, Package: packet}}})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: sender.UIN, PlayerID: sender.routingPlayerID(), PacketNumber: 10}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		server.handleLegacyUDPControl(listener, "game-udp", "rule-data", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
		wait := time.Second
		if !allow {
			wait = 20 * time.Millisecond
		}
		if err := destination.SetReadDeadline(time.Now().Add(wait)); err != nil {
			t.Fatal(err)
		}
		buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
		n, _, err := destination.ReadFromUDP(buffer)
		if !allow {
			if err == nil {
				t.Fatal("unauthorized native rule event reached UDP peer")
			}
			if e, ok := err.(net.Error); !ok || !e.Timeout() {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
		if err != nil || got.Multicast == nil || !bytes.Equal(got.Multicast.Data, payload) {
			t.Fatalf("accepted retransmit changed native bytes: %v", err)
		}
	}
	if !allow {
		server.roomPeerUDPMu.Lock()
		advanced := server.roomPeerUDPSequences[sender.UIN]
		server.roomPeerUDPMu.Unlock()
		if advanced.OutputHighWater != 0 {
			t.Fatalf("rejected event consumed relay sequence: %+v", advanced)
		}
	}
}

func qqt2RuleTCP(t *testing.T, server *Server, sender *connectionSession, message game.BattleMessageData) tcpDispatchOutcome {
	t.Helper()
	body, err := game.MarshalGameEventPayload(sender.UIN, 1, uint16(message.DataID), message.Data)
	if err != nil {
		t.Fatal(err)
	}
	wire := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, sender.Profile.PlayerID, sender.UIN, body)
	sender.mu.Lock()
	defer sender.mu.Unlock()
	return server.dispatchTCPMessage(ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameEventRelay: true}}, sender, "rule-test", "local", "remote", wire)
}

func TestQQT2NativeRuleAuthorityHarmAcrossTransports(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, mapID := range []uint32{1301, 1401} {
		for _, tc := range []struct {
			name                         string
			sender, author, target, loss uint16
			allow                        bool
		}{
			{"self", 2, 2, 2, 0, true},
			{"self_non_scalar_marker", 2, 2, 2, 500, true},
			{"host_peer_observation", 1, 1, 2, 25, true},
			{"peer_spoofs_host", 2, 2, 1, 0, false},
			{"unknown_target", 1, 1, 99, 0, false},
			{"host_npc_target", 1, 1, 30001, 0, mapID == 1401},
			{"peer_spoofs_npc", 2, 2, 30001, 0, false},
		} {
			for _, channel := range []string{"TCP", "fast", "UDP"} {
				t.Run(fmt.Sprintf("%d/%s/%s", mapID, tc.name, channel), func(t *testing.T) {
					server, host, peer, battle := qqt2RuleTestRoom(t, catalog, mapID)
					sender, target := peer, host
					if tc.sender == 1 {
						sender, target = host, peer
					}
					message := qqt2RuleHarm(tc.target, tc.loss)
					packet := adventurePickupTestPackage(tc.author, 77, message)
					switch channel {
					case "TCP":
						result := qqt2RuleTCP(t, server, sender, message)
						if (len(result.response) > 0) != tc.allow {
							t.Fatalf("allow=%v result=%+v", tc.allow, result)
						}
						if len(result.followUp) != 0 || result.completeCompetitiveAfterSend {
							t.Fatal("harm emitted another scene or settlement")
						}
					case "fast":
						var log bytes.Buffer
						server.config.LogLevel = "debug"
						server.logWriter = &log
						wire := encodeAdventurePickupFastTest(t, sender.UIN, target.Profile.PlayerID, packet)
						if !server.handleRoomFastPacket(sender, "rule-test", wire) {
							t.Fatal("handler closed connection")
						}
						if bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) != tc.allow {
							t.Fatalf("allow=%v log=%s", tc.allow, log.Bytes())
						}
					case "UDP":
						qqt2RuleUDP(t, server, sender, target, packet, tc.allow)
					}
					if battle.HasParticipant(tc.target) {
						_, fresh, err := battle.RecordNativeHarm(tc.target, 1000, 40, 80, false, tc.loss)
						if err != nil || fresh != (channel == "UDP" || !tc.allow) {
							t.Fatalf("unexpected harm accounting: fresh=%v err=%v", fresh, err)
						}
					}
				})
			}
		}
	}
}

func TestQQT2NativeRuleAuthorityDispatchAcrossTransports(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	for _, tc := range []struct {
		name                  string
		mapID                 uint32
		sender, author, inner uint16
		allow                 bool
	}{
		{"rule2_host", 701, 1, 1, 1, true},
		{"rule2_secondary", 701, 2, 2, 2, false},
		{"rule2_forged_inner", 701, 1, 1, 2, false},
		{"rule2_forged_outer", 701, 1, 2, 1, false},
		{"rule1_host", 411, 1, 1, 1, false},
		{"rule7_host", 1301, 1, 1, 1, false},
		{"rule8_host", 1401, 1, 1, 1, false},
	} {
		for _, channel := range []string{"TCP", "fast", "UDP"} {
			if channel == "TCP" && tc.author != tc.sender {
				continue
			} // TCP has no inner gameplay package author.
			t.Run(tc.name+"/"+channel, func(t *testing.T) {
				server, host, peer, _ := qqt2RuleTestRoom(t, catalog, tc.mapID)
				sender, target := host, peer
				if tc.sender == 2 {
					sender, target = peer, host
				}
				body, err := (game.DispatchBombData{PlayerID: tc.inner, Time: 1000, Bombs: []game.DispatchBomb{{SceneID: 1, Prop: 1, Row: 3, Col: 4}}}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				message := game.BattleMessageData{DataID: game.NotifyDispatchBomb, Data: body, Sequence: 1, Time: 1000, GameTime: 1000}
				packet := adventurePickupTestPackage(tc.author, 77, message)
				switch channel {
				case "TCP":
					result := qqt2RuleTCP(t, server, sender, message)
					if (len(result.response) > 0) != tc.allow {
						t.Fatalf("allow=%v result=%+v", tc.allow, result)
					}
				case "fast":
					var log bytes.Buffer
					server.config.LogLevel = "debug"
					server.logWriter = &log
					wire := encodeAdventurePickupFastTest(t, sender.UIN, target.Profile.PlayerID, packet)
					if !server.handleRoomFastPacket(sender, "rule-test", wire) {
						t.Fatal("handler closed connection")
					}
					if bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) != tc.allow {
						t.Fatalf("allow=%v log=%s", tc.allow, log.Bytes())
					}
				case "UDP":
					qqt2RuleUDP(t, server, sender, target, packet, tc.allow)
				}
			})
		}
	}
}

func TestQQT2NativeRuleAuthorityHarmTransportMirrors(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	server, _, peer, battle := qqt2RuleTestRoom(t, catalog, 1301)
	for _, loss := range []uint16{0, 25, 500, 65535} {
		message := qqt2RuleHarm(2, loss)
		if result := qqt2RuleTCP(t, server, peer, message); len(result.response) == 0 {
			t.Fatal("self harm did not retain ACK")
		}
		packet := adventurePickupTestPackage(2, 77, message)
		if !server.handleRoomFastPacket(peer, "mirror", encodeAdventurePickupFastTest(t, peer.UIN, 1, packet)) {
			t.Fatal("mirror closed connection")
		}
	}
	remaining, fresh, err := battle.RecordNativeHarm(2, 2000, 40, 80, false, 0)
	if err != nil || !fresh || remaining != 2 {
		t.Fatalf("same hit's scalar variants consumed more than one life: %d %v %v", remaining, fresh, err)
	}
}

func TestQQT2NativeRuleAuthorityElectionAndNativeCompatibility(t *testing.T) {
	catalog := qqt2RuleTestCatalog(t)
	participants := []match.CompetitiveParticipant{{PlayerID: 1, RoleID: 7, TeamID: 1}, {PlayerID: 2, RoleID: 8, TeamID: 2}, {PlayerID: 3, RoleID: 9, TeamID: 3}}
	for _, mapID := range []uint32{701, 1401} {
		lifecycle := match.CompetitivePlayerTimedRespawn
		if mapID == 1401 {
			lifecycle = match.CompetitivePlayerNativeDurability
		}
		battle, err := match.NewCompetitiveBattleWithRules(77, mapID, 1, participants, match.CompetitiveConclusionClientRule, lifecycle)
		if err != nil {
			t.Fatal(err)
		}
		server := &Server{mapCatalog: catalog}
		if _, err := battle.RecordDeparture(1); err != nil {
			t.Fatal(err)
		}
		if battle.ArbitratorPlayerID() != 2 {
			t.Fatal("departure did not elect peer")
		}
		for _, sender := range []uint16{1, 2, 3} {
			message := qqt2RuleHarm(3, 0)
			if mapID == 701 {
				body, err := (game.DispatchBombData{PlayerID: sender, Time: 1000}).MarshalNetworkBinary()
				if err != nil {
					t.Fatal(err)
				}
				message = game.BattleMessageData{DataID: game.NotifyDispatchBomb, Data: body}
			}
			packet := adventurePickupTestPackage(sender, 77, message)
			err := validateNativeEventActors(packet, sender, battle, nil)
			if err == nil {
				err = server.validateNativeBombDispatchPackages([]game.GameplayDataPackage{packet}, sender, battle)
			}
			allow := sender == 2 || mapID == 1401 && sender == 3
			if (err == nil) != allow {
				t.Fatalf("map %d sender %d after election: allow=%v err=%v", mapID, sender, allow, err)
			}
		}
	}
	// Native NPC package author is not the authenticated TCP sender. Preserve
	// the elected host's NPC-to-player observation and unchanged Boss scalars.
	_, _, _, box := qqt2RuleTestRoom(t, catalog, 1401)
	packet := adventurePickupTestPackage(30001, 77, qqt2RuleHarm(2, 0))
	if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 1, 77, box, nil); err != nil {
		t.Fatal(err)
	}
	if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 2, 77, box, nil); err == nil {
		t.Fatal("peer claimed NPC producer")
	}
	boss := newRoomFastBossBattle(t)
	for _, loss := range []uint16{0, 500} {
		packet = adventurePickupTestPackage(30001, 8, qqt2RuleHarm(30001, loss))
		if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, 1, 8, boss, nil); err != nil {
			t.Fatalf("Boss scalar %d: %v", loss, err)
		}
	}
	_, host, _, adventure := newAdventureKillTransitionFixture(t)
	packet = adventurePickupTestPackage(host.Profile.PlayerID, host.gameplayGameID(), qqt2RuleHarm(30001, 2500))
	if err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, host.Profile.PlayerID, host.gameplayGameID(), nil, adventure); err != nil {
		t.Fatalf("PVE semantics changed: %v", err)
	}
}

func TestQQT2NativeRuleAuthorityRejectsWholeFastBatch(t *testing.T) {
	server, host, peer, battle := qqt2RuleTestRoom(t, qqt2RuleTestCatalog(t), 1301)
	packet := adventurePickupTestPackage(2, 77, qqt2RuleHarm(2, 0), qqt2RuleHarm(1, 0))
	var log bytes.Buffer
	server.logWriter = &log
	server.config.LogLevel = "debug"
	if !server.handleRoomFastPacket(peer, "mixed-harm", encodeAdventurePickupFastTest(t, peer.UIN, host.Profile.PlayerID, packet)) {
		t.Fatal("handler closed connection")
	}
	if bytes.Contains(log.Bytes(), []byte("room_fast_gameplay_accounted")) {
		t.Fatal("partly bad batch reached accounting")
	}
	remaining, fresh, err := battle.RecordNativeHarm(2, 1000, 40, 80, false, 0)
	if err != nil || !fresh || remaining != 3 {
		t.Fatalf("earlier valid record mutated life before batch rejection: %d %v %v", remaining, fresh, err)
	}
}
