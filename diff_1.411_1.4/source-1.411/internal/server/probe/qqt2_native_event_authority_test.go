package probe

import (
	"bytes"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func qqt2AuthorityBomb(t *testing.T, owner uint16, schema uint32) game.BattleMessageData {
	t.Helper()
	body, err := (game.PlayerUseBombEvent{PlayerID: owner, ClientTime: 1000, BombID: 1, Row: 3, Column: 4, Power: 2}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.BattleMessageData{DataID: schema, Sequence: 5, Time: 1000, Data: body, GameTime: 1000}
}

func qqt2AuthoritySkill(t *testing.T) game.BattleMessageData {
	t.Helper()
	body, err := (game.NPCUseSkillEvent{ObjectID: 2, Time: 1000, SkillID: 4}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.BattleMessageData{DataID: game.NotifyNPCUseSkill, Sequence: 5, Time: 1000, Data: body, GameTime: 1000}
}

func TestQQT2NativeEventAuthorityFastBoundary(t *testing.T) {
	adventure, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                  string
		sender, author, owner uint16
		schema                uint32
		allow                 bool
	}{
		{"self", 2, 2, 2, game.PlayerUseBomb, true},
		{"spoof_teammate", 2, 2, 1, game.PlayerUseBomb, false},
		{"spoof_notify_alias", 2, 2, 1, game.NotifyPlayerUseBomb, false},
		{"spoof_npc", 2, 2, 30001, game.PlayerUseBomb, false},
		{"arbitrator_forward", 1, 2, 2, game.NotifyPlayerUseBomb, true},
		{"arbitrator_envelope", 1, 1, 2, game.PlayerUseBomb, true},
		{"arbitrator_npc", 1, 30001, 30001, game.PlayerUseBomb, true},
		{"unrelated_proxy_owner", 1, 30001, 2, game.PlayerUseBomb, false},
		{"unregistered_human", 1, 1, 8, game.PlayerUseBomb, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := game.GameplayDataPackage{GameID: 88, PlayerID: tc.author, Messages: []game.BattleMessageData{qqt2AuthorityBomb(t, tc.owner, tc.schema)}}
			err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 88, nil, adventure)
			if (err == nil) != tc.allow {
				t.Fatalf("allow=%v err=%v", tc.allow, err)
			}
		})
	}
	for _, sender := range []uint16{1, 2} {
		t.Run(map[uint16]string{1: "arbitrator_skill", 2: "secondary_skill"}[sender], func(t *testing.T) {
			packet := game.GameplayDataPackage{GameID: 88, PlayerID: sender, Messages: []game.BattleMessageData{qqt2AuthoritySkill(t)}}
			err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, 88, nil, adventure)
			if (err == nil) != (sender == 1) {
				t.Fatalf("sender=%d err=%v", sender, err)
			}
		})
	}
	malformed := game.GameplayDataPackage{GameID: 88, PlayerID: 2, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerUseBomb, Data: []byte{0, 2}}}}
	if err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{malformed}, 2, 88, nil, adventure); err == nil {
		t.Error("malformed known action passed")
	}
	competitive := newRoomFastBossBattle(t)
	for _, sender := range []uint16{1, 2} {
		packet := game.GameplayDataPackage{GameID: 8, PlayerID: sender, Messages: []game.BattleMessageData{qqt2AuthoritySkill(t)}}
		err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, 8, competitive, nil)
		if (err == nil) != (sender == 1) {
			t.Errorf("competitive skill sender=%d err=%v", sender, err)
		}
	}
}

func TestQQT2NativeEventAuthorityUDPBeforeRelay(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		host, skill, opaque, stale, malformed, pending bool
		owner                                          uint16
		schema                                         uint32
		allow                                          bool
	}{
		{name: "self", owner: 2, schema: game.PlayerUseBomb, allow: true},
		{name: "spoof_teammate", owner: 1, schema: game.PlayerUseBomb},
		{name: "spoof_notify_alias", owner: 1, schema: game.NotifyPlayerUseBomb},
		{name: "spoof_npc", owner: 30001, schema: game.PlayerUseBomb},
		{name: "host_forward_after_stage", host: true, owner: 2, schema: game.NotifyPlayerUseBomb, allow: true},
		{name: "host_npc_after_stage", host: true, owner: 30001, schema: game.PlayerUseBomb, allow: true},
		{name: "secondary_skill", skill: true},
		{name: "host_skill_target", host: true, skill: true, allow: true},
		{name: "opaque_ack_compatible", opaque: true, allow: true},
		{name: "stale_after_anchor", owner: 2, schema: game.PlayerUseBomb, stale: true},
		{name: "malformed_known_action", owner: 2, schema: game.PlayerUseBomb, malformed: true},
		{name: "busy_secondary_new_stage", owner: 2, schema: game.PlayerUseBomb, pending: true, allow: true},
		{name: "busy_secondary_stale_stage", owner: 2, schema: game.PlayerUseBomb, pending: true, stale: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, host, secondary := newRoomPeerUDPTestServer(t)
			state, ok := server.worldState().Room(7)
			if !ok {
				t.Fatal("room missing")
			}
			if _, err := state.StartMatch(77); err != nil {
				t.Fatal(err)
			}
			if state.Snapshot().Phase != roomstate.PhaseInMatch {
				t.Fatal("fixture is not in match")
			}
			battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
			if err != nil {
				t.Fatal(err)
			}
			server.battles = map[uint32]*match.AdventureBattle{77: battle}
			host.CurrentGameID, secondary.CurrentGameID = 77, 77
			server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, 88, 1602, nil)
			listener, first, second := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
			defer listener.Close()
			defer first.Close()
			defer second.Close()
			for _, setup := range []struct {
				s      *connectionSession
				socket *net.UDPConn
			}{{host, first}, {secondary, second}} {
				presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.s.UIN, PlayerID: setup.s.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
				data, err := presence.Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "authority-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), data)
				expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
			}
			sender, target, sourceSocket, destination := secondary, host, second, first
			if tc.host {
				sender, target, sourceSocket, destination = host, secondary, first, second
			}
			encode := func(message game.BattleMessageData, stage uint32) []byte {
				data, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: stage, Entries: []game.GameplayBatchEntry{{Index: 5, Package: game.GameplayDataPackage{PlayerID: sender.routingPlayerID(), GameID: stage, Time: 1000, MessageIndexes: []uint32{5}, Messages: []game.BattleMessageData{message}}}}})
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			send := func(payload []byte, sequence uint32) {
				wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{UIN: sender.UIN, PlayerID: sender.routingPlayerID(), Type: game.LegacyUDPMulticastType, PacketNumber: sequence}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "authority-data", listener.LocalAddr().String(), sourceSocket.LocalAddr().(*net.UDPAddr), wire)
			}
			read := func(payload []byte, allow bool) {
				wait := time.Second
				if !allow {
					wait = 40 * time.Millisecond
				}
				if err := destination.SetReadDeadline(time.Now().Add(wait)); err != nil {
					t.Fatal(err)
				}
				buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
				n, _, err := destination.ReadFromUDP(buffer)
				if !allow {
					if err == nil {
						t.Fatal("unauthorized event reached real UDP peer")
					}
					if e, ok := err.(net.Error); !ok || !e.Timeout() {
						t.Fatal(err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				packet, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
				if err != nil {
					t.Fatal(err)
				}
				if packet.Multicast == nil || !bytes.Equal(packet.Multicast.Data, payload) {
					t.Fatal("native ciphertext changed")
				}
			}
			warmup := encode(qqt2AuthorityBomb(t, sender.routingPlayerID(), game.PlayerUseBomb), 88)
			send(warmup, 10)
			read(warmup, true)
			if tc.pending {
				sender.mu.Lock()
				defer sender.mu.Unlock()
				server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, 89, 1603, nil)
				if sender.CurrentStageGameID != 88 {
					t.Fatal("fixture did not defer busy connection projection")
				}
			}
			var message game.BattleMessageData
			if tc.skill || tc.opaque {
				message = qqt2AuthoritySkill(t)
			} else {
				message = qqt2AuthorityBomb(t, tc.owner, tc.schema)
			}
			if tc.malformed {
				message.Data = message.Data[:2]
			}
			stage := uint32(88)
			if tc.pending && !tc.stale {
				stage = 89
			} else if tc.stale && !tc.pending {
				stage = 77
			}
			payload := encode(message, stage)
			if tc.opaque {
				payload = []byte{1, 2, 3}
			}
			send(payload, 11)
			read(payload, tc.allow)
			if tc.allow {
				send(payload, 11)
				read(payload, true)
			}
		})
	}
}

func TestQQT2NativeEventAuthorityArbitratorDeparture(t *testing.T) {
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	packet := game.GameplayDataPackage{GameID: 88, PlayerID: 1, Messages: []game.BattleMessageData{qqt2AuthoritySkill(t)}}
	if err = validateNativeEventActors(packet, 1, nil, battle); err != nil {
		t.Fatal(err)
	}
	departure, err := battle.RemoveParticipant(1, match.AdventureDepartureDisconnected)
	if err != nil || departure.ArbitratorPlayerID != 2 {
		t.Fatalf("departure=%+v err=%v", departure, err)
	}
	if err = validateNativeEventActors(packet, 1, nil, battle); err == nil {
		t.Error("departed host still authored NPC skill")
	}
	packet.PlayerID = 2
	if err = validateNativeEventActors(packet, 2, nil, battle); err != nil {
		t.Fatalf("new host rejected: %v", err)
	}
	packet.PlayerID = 1
	packet.Messages = []game.BattleMessageData{qqt2AuthorityBomb(t, 1, game.PlayerUseBomb)}
	if err = validateNativeEventActors(packet, 1, nil, battle); err == nil {
		t.Error("departed member still authored own bubble")
	}
}

func BenchmarkQQT2NativeActorInspection(b *testing.B) {
	server, host, _ := newRoomPeerUDPTestServer(b)
	state, _ := server.worldState().Room(7)
	if _, err := state.StartMatch(77); err != nil {
		b.Fatal(err)
	}
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		b.Fatal(err)
	}
	server.battles = map[uint32]*match.AdventureBattle{77: battle}
	body, err := (game.PlayerUseBombEvent{PlayerID: 1, ClientTime: 1000, BombID: 1, Row: 3, Column: 4, Power: 2}).MarshalNetworkBinary()
	if err != nil {
		b.Fatal(err)
	}
	wire, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 88, Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: 1, GameID: 88, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{DataID: game.PlayerUseBomb, Data: body, Sequence: 1}}}}}})
	if err != nil {
		b.Fatal(err)
	}
	for _, check := range []bool{false, true} {
		name := "decode_only"
		if check {
			name = "decode_and_guard"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				batch, err := game.DecodeQQTPPPGameplayBatch(wire)
				if err != nil {
					b.Fatal(err)
				}
				if check {
					if err = server.validateNativeActorRelayBatch(batch, host.routingPlayerID(), 7, 88); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
