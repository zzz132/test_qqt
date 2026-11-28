package probe

import (
	"bytes"
	"fmt"
	"net"
	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func petrificationNativePacket(t *testing.T, target uint16, inheritedCount ...int) (game.GameplayDataPackage, []byte) {
	t.Helper()
	event := game.NPCUseSkillEvent{ObjectID: target, Time: 1000, SkillID: 2}
	if len(inheritedCount) != 0 {
		for i := 0; i < inheritedCount[0]; i++ {
			event.Items = append(event.Items, game.NPCSkillItem{SceneID: 43, Row: byte(i + 1), Col: byte(i + 2)})
		}
	}
	body, err := event.MarshalNetworkBinary()
	if err != nil {
		t.Fatal(err)
	}
	return game.GameplayDataPackage{PlayerID: 30001, GameID: 1, Time: 1000, MessageIndexes: []uint32{5}, Messages: []game.BattleMessageData{{DataID: game.NotifyNPCUseSkill, Sequence: 5, Time: 1000, GameTime: 1000, Data: body}}}, body
}
func assertOnePetrification(t *testing.T, b *match.CompetitiveBattle) {
	t.Helper()
	_, p := b.Petrifications(time.Now())
	if len(p) != 1 || p[0].Sequence != 1 || p[0].StartAt-p[0].WarnAt != 3000 || p[0].EndAt-p[0].StartAt != 5000 {
		t.Fatalf("casts %+v", p)
	}
}
func TestPetrificationActualNativeIngressAndReliableDedup(t *testing.T) {
	for _, boss := range []string{"ghost_griffin", "great_nian"} {
		for _, route := range []string{"udp", "room_fast_tcp"} {
			for _, inheritedCount := range []int{0, 5} {
				t.Run(fmt.Sprintf("%s/%s/items_%d", boss, route, inheritedCount), func(t *testing.T) {
					s, a, p, b := petrificationProbeFixture(t)
					if boss == "great_nian" {
						err := s.replaceCompetitiveBattle(1, 212, 1, []match.CompetitiveParticipant{{UIN: a.UIN, PlayerID: 1, RoleID: 7, TeamID: 1}, {UIN: p.UIN, PlayerID: 2, RoleID: 8, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerPermanentElimination, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: boss, BossSkills: map[uint16][]uint16{30001: {1, 2, 3}}})
						if err != nil {
							t.Fatal(err)
						}
						b, _ = s.competitiveBattle(1)
						b.ConfigurePetrification(map[uint16][2]uint16{1: {60, 100}, 2: {100, 100}})
					}
					packet, _ := petrificationNativePacket(t, 2, inheritedCount)
					// The reliable report normalizes the reused slow-glue header;
					// the peer broadcast retains the original native item records.
					_, body := petrificationNativePacket(t, 2)
					if route == "room_fast_tcp" {
						wire := encodeAdventurePickupFastTest(t, a.UIN, p.Profile.PlayerID, packet)
						if !s.handleRoomFastPacket(a, "petrify-fast", wire) {
							t.Fatal("fast connection closed")
						}
						// Same native batch twice must never reset the timeline or sequence.
						if !s.handleRoomFastPacket(a, "petrify-fast", wire) {
							t.Fatal("duplicate fast closed")
						}
					} else {
						server, host, other := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
						defer server.Close()
						defer host.Close()
						defer other.Close()
						for _, v := range []struct {
							session *connectionSession
							socket  *net.UDPConn
						}{{a, host}, {p, other}} {
							presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: v.session.UIN, PlayerID: v.session.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(v.socket.LocalAddr().(*net.UDPAddr).Port)}}
							wire, e := presence.Encode()
							if e != nil {
								t.Fatal(e)
							}
							s.handleLegacyUDPControl(server, "petrify-udp", "presence", server.LocalAddr().String(), v.socket.LocalAddr().(*net.UDPAddr), wire)
							expectLegacyUDPPresenceObserved(t, v.socket, server, presence)
						}
						payload, e := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 1, Entries: []game.GameplayBatchEntry{{Index: 5, Package: packet}}})
						if e != nil {
							t.Fatal(e)
						}
						wire, e := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: a.UIN, PlayerID: a.routingPlayerID(), PacketNumber: 10}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: p.UIN, PlayerID: p.routingPlayerID()}}, Data: payload}}).Encode()
						if e != nil {
							t.Fatal(e)
						}
						s.handleLegacyUDPControl(server, "petrify-udp", "cast", server.LocalAddr().String(), host.LocalAddr().(*net.UDPAddr), wire)
						other.SetReadDeadline(time.Now().Add(time.Second))
						got := make([]byte, game.LegacyUDPMaxDatagramSize)
						n, _, e := other.ReadFromUDP(got)
						if e != nil {
							t.Fatal(e)
						}
						forwarded, e := game.DecodeLegacyUDPControlPacket(got[:n])
						if e != nil || forwarded.Multicast == nil || !bytes.Equal(forwarded.Multicast.Data, payload) {
							t.Fatal("native scene payload changed", e)
						}
					}
					assertOnePetrification(t, b)
					mirror := sendReliableBossRuleEvent(t, s, a, 2, game.NotifyNPCUseSkill, body)
					if mirror.afterResponse != nil {
						t.Fatal("reliable duplicate created another watcher")
					}
					assertOnePetrification(t, b)
					// A peer may not create the owner's NPC state through the fast path.
					packet.Messages[0].Time = 2000
					wire := encodeAdventurePickupFastTest(t, p.UIN, a.Profile.PlayerID, packet)
					s.handleRoomFastPacket(p, "petrify-forged", wire)
					assertOnePetrification(t, b)
				})
			}
		}
	}
}
func TestPetrificationDiagnosticIsScopedBoundedAndObservational(t *testing.T) {
	s, a, _, b := petrificationProbeFixture(t)
	var log bytes.Buffer
	s.logWriter = &log
	wire, mapID, nonce := b.PetrificationIdentity()
	args := []string{"petrify", "diag", nonce, fmt.Sprint(wire), fmt.Sprint(mapID), "1", "1", "8", "1", "0", "1", "0"}
	r := s.handlePetrificationCommand(a, nil, args)
	if r.postResponse == nil {
		t.Fatal(r)
	}
	r.postResponse()
	if !strings.Contains(log.String(), "petrification_client_diagnostic") || !strings.Contains(log.String(), "snapshots_received=8") {
		t.Fatal(log.String())
	}
	_, casts := b.Petrifications(time.Now())
	if len(casts) != 0 {
		t.Fatal("diagnostic changed gameplay")
	}
	if s.handlePetrificationCommand(a, nil, args).postResponse != nil {
		t.Fatal("diagnostic rate limit bypassed")
	}
	a.petrificationDiagnosticNext = time.Time{}
	args[2] = strings.Repeat("f", 32)
	if s.handlePetrificationCommand(a, nil, args).postResponse != nil {
		t.Fatal("foreign scope diagnostic accepted")
	}
}

func TestPetrificationRejectedMixedFastBatchDoesNotCommitCast(t *testing.T) {
	s, a, p, b := petrificationProbeFixture(t)
	packet, _ := petrificationNativePacket(t, 2)
	packet.MessageIndexes = append(packet.MessageIndexes, 6)
	packet.Messages = append(packet.Messages, game.BattleMessageData{DataID: 0x0fb2, Sequence: 6, Time: 1000, Data: make([]byte, 16)})
	wire := encodeAdventurePickupFastTest(t, a.UIN, p.Profile.PlayerID, packet)
	s.handleRoomFastPacket(a, "petrify-invalid-tail", wire)
	_, casts := b.Petrifications(time.Now())
	if len(casts) != 0 {
		t.Fatal("rejected batch committed its valid prefix", casts)
	}
}
func TestPetrificationSoloReliableReportHasNoPeerDependency(t *testing.T) {
	s, a, p, _ := petrificationProbeFixture(t)
	state, err := s.sessionRoom(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.Leave(p.Profile.PlayerID, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	p.setRoomID(0)
	if len(state.Snapshot().Members) != 1 {
		t.Fatal("not a solo room")
	}
	err = s.replaceCompetitiveBattle(1, 511, 1, []match.CompetitiveParticipant{{UIN: a.UIN, PlayerID: 1, RoleID: 7, TeamID: 1}}, match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerPermanentElimination, Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative, BossEntityIDs: []uint16{30001}, BossID: "ghost_griffin", BossSkills: map[uint16][]uint16{30001: {1, 2}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.competitiveBattle(1)
	b.ConfigurePetrification(map[uint16][2]uint16{1: {60, 100}})
	_, body := petrificationNativePacket(t, 1)
	result := sendReliableBossRuleEvent(t, s, a, 1, game.NotifyNPCUseSkill, body)
	if result.afterResponse == nil {
		t.Fatal("solo cast not committed", result)
	}
	result.afterResponse()
	assertOnePetrification(t, b)
}
