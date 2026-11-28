package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestPetrificationNormalizedReportSoloAndMultiplayer(t *testing.T) {
	for _, boss := range []string{"ghost_griffin", "great_nian"} {
		for _, players := range []int{1, 2} {
			for target := uint16(1); target <= uint16(players); target++ {
				for _, first := range []string{"reliable", "native"} {
					if players == 1 && first == "native" {
						continue // A solo cast must succeed without a peer packet.
					}
					t.Run(fmt.Sprintf("%s/players_%d/target_%d/%s_first", boss, players, target, first), func(t *testing.T) {
						s, owner, peer, _ := petrificationProbeFixture(t)
						participants := []match.CompetitiveParticipant{{UIN: owner.UIN, PlayerID: 1, RoleID: 7, TeamID: 1}}
						sessions := []*connectionSession{owner}
						positions := map[uint16][2]uint16{1: {60, 100}}
						if players == 1 {
							room, err := s.sessionRoom(owner)
							if err != nil {
								t.Fatal(err)
							}
							if _, err := room.Leave(peer.Profile.PlayerID, roomstate.LeaveVoluntary); err != nil {
								t.Fatal(err)
							}
							peer.setRoomID(0)
						} else {
							participants = append(participants, match.CompetitiveParticipant{UIN: peer.UIN, PlayerID: 2, RoleID: 8, TeamID: 1})
							sessions = append(sessions, peer)
							positions[2] = [2]uint16{100, 100}
						}
						mapID := uint32(511)
						if boss == "great_nian" {
							mapID = 212
						}
						if err := s.replaceCompetitiveBattle(1, mapID, 1, participants, match.CompetitiveRuleConfig{
							ConclusionPolicy: match.CompetitiveConclusionClientRule, PlayerLifecycle: match.CompetitivePlayerPermanentElimination,
							Objective: match.CompetitiveObjectiveBoss, TeamTopology: match.CompetitiveTeamsCooperative,
							BossEntityIDs: []uint16{30001}, BossID: boss, BossSkills: map[uint16][]uint16{30001: {1, 2, 3}},
						}); err != nil {
							t.Fatal(err)
						}
						battle, _ := s.competitiveBattle(1)
						battle.ConfigurePetrification(positions)
						wires := retryTimerRecordWires(s, sessions)
						_, normalized := petrificationNativePacket(t, target)
						packet, _ := petrificationNativePacket(t, target, 5)
						reliable := func(sequence uint32) {
							r := sendReliableBossRuleEvent(t, s, owner, sequence, game.NotifyNPCUseSkill, normalized)
							if len(r.response) == 0 {
								t.Fatal("normalized reliable report was rejected")
							}
							if r.afterResponse != nil {
								r.afterResponse()
							}
						}
						native := func() {
							wire := encodeAdventurePickupFastTest(t, owner.UIN, peer.Profile.PlayerID, packet)
							if !s.handleRoomFastPacket(owner, "normalized-petrification", wire) {
								t.Fatal("native broadcast closed the connection")
							}
						}
						if first == "native" {
							native()
						} else {
							reliable(1)
						}
						assertOnePetrification(t, battle)
						_, before := battle.Petrifications(time.Now())
						for i, session := range sessions {
							records := petrificationRecords(t, s, session, wires[i])
							if len(records) != 1 || !strings.Contains(records[0], fmt.Sprintf("|1,%d,30001,", target)) {
								t.Fatalf("player %d missing authoritative cast: %v", session.Profile.PlayerID, records)
							}
						}
						reliable(2)
						if players == 2 {
							native()
						}
						reliable(3)
						_, after := battle.Petrifications(time.Now())
						if len(after) != 1 || after[0] != before[0] {
							t.Fatalf("cross-channel duplicate changed cast: before=%+v after=%+v", before, after)
						}
					})
				}
			}
		}
	}
}
