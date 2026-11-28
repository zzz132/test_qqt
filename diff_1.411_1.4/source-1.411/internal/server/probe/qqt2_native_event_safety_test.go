package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"testing"
	"time"

	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

type qqt2SafetyCase struct {
	name    string
	sender  uint16
	message game.BattleMessageData
	allow   bool
}

func qqt2SafetyCases(t *testing.T) []qqt2SafetyCase {
	t.Helper()
	msg := func(schema uint32, body []byte) game.BattleMessageData {
		return game.BattleMessageData{DataID: schema, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}
	}
	relive := func(player uint16) []byte {
		body, err := (game.PlayerReliveEvent{PlayerID: player, ClientTime: 1000, Row: 25, Col: 30}).MarshalNetworkBinary()
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	prop := func(target uint16) []byte {
		body := make([]byte, 35)
		binary.BigEndian.PutUint32(body[:4], 99)
		binary.BigEndian.PutUint16(body[8:10], 2)
		body[19] = 1
		binary.BigEndian.PutUint16(body[20:22], target)
		binary.BigEndian.PutUint32(body[31:], 1)
		return body
	}
	death, err := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	drop, err := (game.NPCDropItemEvent{ObjectID: 30001}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := (game.DispatchItemData{Time: 1000}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	invalidDeath := append([]byte(nil), death...)
	invalidDeath[10] = 255
	invalidProp := prop(2)
	invalidProp[19] = 255
	items := make([]game.GameItem, 64)
	for i := range items {
		items[i] = game.GameItem{ItemID: uint32(100 + i), Row: byte(i % 13), Col: byte(i % 15)}
	}
	maxDeath, err := (game.PlayerDeathEvent{PlayerID: 2, ClientTime: 1000, Items: items}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	maxDrop, err := (game.NPCDropItemEvent{ObjectID: 30001, Items: items}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	// The event schema permits 64, but a native QQT_MSG_DATA body is limited
	// to 800 bytes: the real UDP carrier fits at most 60 of these records.
	bombs := make([]game.ExplodedBomb, 60)
	for i := range bombs {
		bombs[i] = game.ExplodedBomb{PlayerID: 2, BombID: 1, ClientTime: uint32(i + 1)}
	}
	maxExplosion, err := (game.BombExplodeEvent{PlayerID: 2, Bombs: bombs}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	maxBoxes := make([]byte, 1+20*8)
	maxBoxes[0] = 20
	talk, err := (game.NPCTalkEvent{ObjectID: 30001, Words: bytes.Repeat([]byte{0xA1}, 512)}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	oversizedTalk := append(append([]byte(nil), talk...), 0xA1)
	binary.BigEndian.PutUint16(oversizedTalk[2:4], 513)
	zeroTalk := append([]byte(nil), talk...)
	binary.BigEndian.PutUint16(zeroTalk, 0)
	recovery, err := (game.AvatarRecoveryEvent{PlayerID: 2, Time: 1000, PosX: 65535, PosY: 65535}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	exploded, err := (game.PlayerExplodedEvent{PlayerID: 2, ClientTime: 1000, PosX: 65535, PosY: 65535}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	avatarExploded := bytes.Clone(exploded)
	avatarExploded[10] = 255 // The existing decoder accepts every nonzero boolean.
	npcExploded := bytes.Clone(exploded)
	binary.BigEndian.PutUint16(npcExploded, 30001)
	zeroExploded := bytes.Clone(exploded)
	binary.BigEndian.PutUint16(zeroExploded, 0)
	cases := []qqt2SafetyCase{
		{"secondary_exploded_full_position", 2, msg(game.PlayerBeExploded, exploded), true},
		{"host_exploded_avatar_nonzero_flag", 1, msg(game.PlayerBeExploded, avatarExploded), true},
		{"host_exploded_native_object_shape", 1, msg(game.PlayerBeExploded, npcExploded), true},
		{"secondary_exploded_empty", 2, msg(game.PlayerBeExploded, nil), false},
		{"host_exploded_truncated", 1, msg(game.PlayerBeExploded, exploded[:10]), false},
		{"secondary_exploded_trailing_byte", 2, msg(game.PlayerBeExploded, append(bytes.Clone(exploded), 0)), false},
		{"host_exploded_zero_target", 1, msg(game.PlayerBeExploded, zeroExploded), false},
		{"unknown_exploded_high_dword_compatibility", 2, msg(uint32(game.PlayerBeExploded)|0x1000000, []byte{255}), true},
		{"host_npc_talk_512_bytes", 1, msg(game.NotifyNPCTalk, talk), true},
		{"host_npc_talk_empty", 1, msg(game.NotifyNPCTalk, []byte{0x75, 0x31, 0, 0}), true},
		{"host_npc_talk_truncated_header", 1, msg(game.NotifyNPCTalk, []byte{0x75, 0x31, 0}), false},
		{"host_npc_talk_truncated_words", 1, msg(game.NotifyNPCTalk, talk[:len(talk)-1]), false},
		{"host_npc_talk_trailing_byte", 1, msg(game.NotifyNPCTalk, append(append([]byte(nil), talk...), 0)), false},
		{"host_npc_talk_513_bytes", 1, msg(game.NotifyNPCTalk, oversizedTalk), false},
		{"secondary_npc_talk_zero_target", 2, msg(game.NotifyNPCTalk, zeroTalk), false},
		{"host_avatar_recovery_full_position", 1, msg(game.NotifyRecoverAvatar, recovery), true},
		{"host_avatar_recovery_truncated", 1, msg(game.NotifyRecoverAvatar, recovery[:9]), false},
		{"host_avatar_recovery_trailing_byte", 1, msg(game.NotifyRecoverAvatar, append(append([]byte(nil), recovery...), 0)), false},
		{"host_relive_large_map", 1, msg(game.NotifyPlayerRelive, relive(2)), true},
		{"secondary_forged_relive", 2, msg(game.NotifyPlayerRelive, relive(2)), false},
		{"host_relive_unknown_target", 1, msg(game.NotifyPlayerRelive, relive(65535)), false},
		{"host_relive_truncated", 1, msg(game.NotifyPlayerRelive, relive(2)[:7]), false},
		{"host_prop_teammate_target", 1, msg(game.NotifyPropTrigger, prop(2)), true},
		{"secondary_forged_prop", 2, msg(game.NotifyPropTrigger, prop(2)), false},
		{"host_prop_unknown_target", 1, msg(game.NotifyPropTrigger, prop(65535)), false},
		{"host_prop_oversized_array", 1, msg(game.NotifyPropTrigger, invalidProp), false},
		{"host_empty_generated_boxes", 1, msg(game.NotifyGenerateBox, []byte{0}), true},
		{"secondary_forged_generated_boxes", 2, msg(game.NotifyGenerateBox, []byte{0}), false},
		{"host_oversized_boxes", 1, msg(game.NotifyGenerateBox, []byte{255}), false},
		{"secondary_box_stop_observation", 2, msg(game.NotifyMapElementStop, []byte{0, 0, 0, 1, 0}), true},
		{"host_box_stop_truncated_array", 1, msg(game.NotifyMapElementStop, []byte{1, 0, 0, 0, 1}), false},
		{"secondary_self_death", 2, msg(game.NotifyPlayerDieEvent, death), true},
		{"host_death_oversized_array", 1, msg(game.NotifyPlayerDieEvent, invalidDeath), false},
		{"host_npc_drop", 1, msg(game.NotifyNPCDropItem, drop), true},
		{"host_npc_drop_truncated_array", 1, msg(game.NotifyNPCDropItem, append(drop[:6:6], 1)), false},
		{"host_item_dispatch", 1, msg(game.NotifyDispatchItem, dispatch), true},
		{"host_item_dispatch_truncated", 1, msg(game.NotifyDispatchItem, dispatch[:5]), false},
		{"host_bomb_explosion_truncated", 1, msg(game.NotifyBombExplode, []byte{0, 1}), false},
		{"host_bomb_distribution_truncated", 1, msg(game.NotifyDispatchBomb, []byte{0, 1}), false},
		{"host_machine_array_truncated", 1, msg(game.NotifyMachineFree, []byte{0, 1, 0, 0, 0, 0, 1}), false},
		{"legal_death_64_items", 2, msg(game.NotifyPlayerDieEvent, maxDeath), true},
		{"legal_npc_drop_64_items", 1, msg(game.NotifyNPCDropItem, maxDrop), true},
		{"legal_explosion_60_bombs_same_style", 2, msg(game.NotifyBombExplode, maxExplosion), true},
		{"legal_generated_20_boxes", 1, msg(game.NotifyGenerateBox, maxBoxes), true},
		{"unknown_schema_compatibility", 2, msg(0x1001168, []byte{255}), true},
	}
	for _, schema := range []uint32{game.NotifyPlayerEatBomb, game.NotifyCancelUseProp, game.NotifyWrestleSkill, game.PlayerKnocked, game.BoxStopped} {
		for _, sender := range []uint16{1, 2} {
			cases = append(cases, qqt2SafetyCase{fmt.Sprintf("peer_cannot_inject_%x_sender_%d", schema, sender), sender, msg(schema, []byte{0, 1}), false})
		}
	}
	interaction, err := (game.PlayerInteractionEvent{PlayerID: 2, ClientTime: 1000, DestinationPlayerID: 1, PosX: 65535, PosY: 65535}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	proxyInteraction := bytes.Clone(interaction)
	binary.BigEndian.PutUint16(proxyInteraction, 30001)
	zeroSource, zeroDestination, selfInteraction := bytes.Clone(interaction), bytes.Clone(interaction), bytes.Clone(interaction)
	binary.BigEndian.PutUint16(zeroSource, 0)
	binary.BigEndian.PutUint16(zeroDestination[6:], 0)
	binary.BigEndian.PutUint16(selfInteraction[6:], 2)
	for _, schema := range []uint32{game.RequestKillPlayer, game.RequestSavePlayer, game.NotifyPlayerSaved} {
		for _, sample := range []struct {
			name   string
			sender uint16
			body   []byte
			allow  bool
		}{
			{"full_position", 2, interaction, true},
			{"host_native_object_shape", 1, proxyInteraction, true},
			{"empty", 2, nil, false},
			{"truncated", 1, interaction[:11], false},
			{"trailing_byte", 2, append(bytes.Clone(interaction), 0), false},
			{"zero_source", 1, zeroSource, false},
			{"zero_destination", 2, zeroDestination, false},
			{"self_interaction", 1, selfInteraction, false},
		} {
			cases = append(cases, qqt2SafetyCase{fmt.Sprintf("interaction_%x_%s", schema, sample.name), sample.sender, msg(schema, sample.body), sample.allow})
		}
		cases = append(cases, qqt2SafetyCase{fmt.Sprintf("interaction_%x_high_dword_compatibility", schema), 2, msg(schema|0x1000000, []byte{255}), true})
	}
	return append(cases, qqt1MovementShapeNativeCases()...)
}

func TestQQT2NativeEventSafetyFastBoundary(t *testing.T) {
	adventure, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	competitive := newRoomFastBossBattle(t)
	for _, tc := range qqt2SafetyCases(t) {
		for _, mode := range []string{"adventure", "competitive"} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				packet := game.GameplayDataPackage{PlayerID: tc.sender, GameID: 77, Messages: []game.BattleMessageData{tc.message}}
				var err error
				if mode == "adventure" {
					err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 77, nil, adventure)
				} else {
					err = validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, tc.sender, 77, competitive, nil)
				}
				if (err == nil) != tc.allow {
					t.Fatalf("allow=%t err=%v", tc.allow, err)
				}
			})
		}
	}
}

// Invoke the real UDP dispatcher and read from a separate UDP socket. The
// malformed/forged payloads are synthetic fixtures, never sent to a game client.
func TestQQT2NativeEventSafetyUDPBeforeRelay(t *testing.T) {
	for _, tc := range qqt2SafetyCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			server, host, secondary := newRoomPeerUDPTestServer(t)
			state, _ := server.worldState().Room(7)
			if _, err := state.StartMatch(77); err != nil {
				t.Fatal(err)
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
				wire, err := presence.Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "safety-presence", listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
				expectLegacyUDPPresenceObserved(t, setup.socket, listener, presence)
			}
			sender, target, source, destination := secondary, host, second, first
			if tc.sender == 1 {
				sender, target, source, destination = host, secondary, first, second
			}
			encode := func(messages ...game.BattleMessageData) []byte {
				indexes := make([]uint32, len(messages))
				for i := range indexes {
					indexes[i] = uint32(i + 5)
				}
				payload, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 88, Entries: []game.GameplayBatchEntry{{Index: 5, Package: game.GameplayDataPackage{PlayerID: sender.routingPlayerID(), GameID: 88, Messages: messages, MessageIndexes: indexes}}}})
				if err != nil {
					t.Fatal(err)
				}
				return payload
			}
			send := func(payload []byte, sequence uint32) {
				wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: sender.UIN, PlayerID: sender.routingPlayerID(), PacketNumber: sequence}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: target.UIN, PlayerID: target.routingPlayerID()}}, Data: payload}}).Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "safety-data", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
			}
			read := func(payload []byte, allow bool) {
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
						t.Fatal("unsafe event reached real UDP peer")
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
			valid := encode(qqt2AuthorityBomb(t, sender.routingPlayerID(), game.PlayerUseBomb))
			send(valid, 10)
			read(valid, true)
			server.roomPeerUDPMu.Lock()
			before := server.roomPeerUDPSequences[sender.UIN].OutputHighWater
			server.roomPeerUDPMu.Unlock()
			// A good record mixed with a bad record must not escape as a partial batch.
			payload := encode(qqt2AuthorityBomb(t, sender.routingPlayerID(), game.PlayerUseBomb), tc.message)
			send(payload, 11)
			read(payload, tc.allow)
			if !tc.allow {
				server.roomPeerUDPMu.Lock()
				after := server.roomPeerUDPSequences[sender.UIN].OutputHighWater
				server.roomPeerUDPMu.Unlock()
				if before != after {
					t.Fatalf("rejection advanced sequence: %d -> %d", before, after)
				}
				// A subsequent good packet with that unused sequence still arrives.
				payload = valid
			}
			send(payload, 11)
			read(payload, true)
			send(payload, 11)
			read(payload, true)
		})
	}
}

func TestQQT2NativeEventSafetyArbitratorDeparture(t *testing.T) {
	battle, err := match.NewAdventureBattle(77, 1601, 1, []match.AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}, {PlayerID: 3, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RemoveParticipant(1, match.AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	body, err := (game.PlayerReliveEvent{PlayerID: 3}).MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	for _, sender := range []uint16{1, 2, 3} {
		packet := game.GameplayDataPackage{PlayerID: sender, GameID: 77, Messages: []game.BattleMessageData{{DataID: game.NotifyPlayerRelive, Data: body}}}
		err := validateGameplayFastPackagesForMatch([]game.GameplayDataPackage{packet}, sender, 77, nil, battle)
		if (err == nil) != (sender == 2) {
			t.Fatalf("sender %d err %v", sender, err)
		}
	}
}
