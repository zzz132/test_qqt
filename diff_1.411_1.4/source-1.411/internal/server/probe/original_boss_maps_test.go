package probe

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestFixedKungFuBossMapsUseAllPlayerMaterialsAndMatchingSkills(t *testing.T) {
	for _, tc := range []struct {
		mapID    uint32
		boss     string
		material uint16
		role     byte
		skills   []uint32
	}{{905, "thief_griffin", 402, 24, []uint32{1}},
		{906, "christmas_griffin", 403, 28, []uint32{1}},
		{910, "ghost_griffin", 435, 30, []uint32{1, 2}}} {
		for _, count := range []int{1, 2, 5} {
			t.Run(fmt.Sprintf("map_%d/players_%d", tc.mapID, count), func(t *testing.T) {
				participants := make([]match.CompetitiveParticipant, count)
				inventories := make(map[uint16][]game.ItemInfo)
				for i := range participants {
					id := uint16(i + 1)
					participants[i] = match.CompetitiveParticipant{PlayerID: id}
					inventories[id] = []game.ItemInfo{game.NewPermanentItemInfo(402, 1), game.NewPermanentItemInfo(403, 1), game.NewPermanentItemInfo(435, 1)}
				}
				pool, err := satisfiedCompetitiveBossCandidates(tc.mapID, mapdata.LookupCompetitiveBossCandidates(tc.mapID), participants, inventories, 1)
				if err != nil || len(pool) != 1 || pool[0].Candidate.ID != tc.boss {
					t.Fatalf("map %d pool=%+v err=%v", tc.mapID, pool, err)
				}
				chosen, err := chooseCompetitiveBossCandidate(pool, bytes.NewReader([]byte{255}))
				if err != nil || chosen.Candidate.ID != tc.boss || len(chosen.Plan) != count {
					t.Fatalf("selection=%+v err=%v", chosen, err)
				}
				for _, p := range participants {
					if !slices.Equal(chosen.Plan[p.PlayerID], []mapdata.CompetitiveBossItemRequirement{{ItemID: tc.material, Count: 1}}) {
						t.Fatal("wrong summon debit", chosen.Plan)
					}
				}
				server := &Server{config: Config{CompetitiveBossRewards: map[string][]CompetitiveBossRewardConfig{}}}
				activation := competitiveMatchActivation{MapID: tc.mapID, Candidate: chosen.Candidate, Active: true}
				data, enabled, err := server.competitiveBossStartData(activation, 1, count)
				if err != nil || !enabled || len(data.Bosses) != 1 || data.Bosses[0].RoleID != tc.role || !slices.Equal(data.Bosses[0].Skills, tc.skills) {
					t.Fatalf("Boss data=%+v enabled=%v err=%v", data, enabled, err)
				}
				if _, _, err := server.competitiveBossStartData(activation, 1, 6); err == nil {
					t.Fatal("accepted six Boss participants")
				}
				for _, p := range participants {
					// Other Boss materials cannot substitute for the fixed one,
					// whether the missing participant is the host or a peer.
					saved := inventories[p.PlayerID]
					inventories[p.PlayerID] = nil
					for _, item := range saved {
						if item.ItemID != tc.material {
							inventories[p.PlayerID] = append(inventories[p.PlayerID], item)
						}
					}
					pool, err = satisfiedCompetitiveBossCandidates(tc.mapID, mapdata.LookupCompetitiveBossCandidates(tc.mapID), participants, inventories, 1)
					if err != nil || len(pool) != 0 {
						t.Fatalf("missing material player=%d pool=%+v err=%v", p.PlayerID, pool, err)
					}
					inventories[p.PlayerID] = saved
				}
			})
		}
	}
}

func TestSailorActivationCarriesActualMapID(t *testing.T) {
	for _, mapID := range []uint32{11, 124} {
		server, owner, peer := newRoomPeerUDPTestServer(t)
		selected := mapdata.CompetitiveMap{ID: mapID, BossCandidates: mapdata.LookupCompetitiveBossCandidates(mapID)}
		participants := []match.CompetitiveParticipant{{PlayerID: owner.Profile.PlayerID}, {PlayerID: peer.Profile.PlayerID}}
		activation, err := server.resolveCompetitiveMatchActivation(owner, selected, participants)
		if err != nil || !activation.Active || activation.MapID != mapID || activation.Candidate.ID != "sailor" {
			t.Fatalf("map %d activation=%+v, %v", mapID, activation, err)
		}
	}
}
