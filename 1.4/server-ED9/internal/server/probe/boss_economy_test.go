package probe

import (
	"fmt"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
)

func TestBossEconomyOnlyWater11HalfCoinCount(t *testing.T) {
	// Include both sailor maps: Water 11 has one shared pool, whereas map 124
	// scales with the actual roster and retains its original coin quantity.
	for _, mapID := range []uint32{11, 124, 12, 102, 411, 510, 511, 512, 513, 701, 702} {
		for _, candidate := range mapdata.LookupCompetitiveBossCandidates(mapID) {
			for players := 1; players <= competitiveBossMaxParticipants; players++ {
				t.Run(fmt.Sprintf("%d/%s/%d", mapID, candidate.ID, players), func(t *testing.T) {
					server := &Server{config: Config{CompetitiveBossRewards: map[string][]CompetitiveBossRewardConfig{
						candidate.ID: {{ItemID: uint32(sceneelement.SugarCoin50), ItemCount: 18}},
					}}}
					data, enabled, err := server.competitiveBossStartData(competitiveMatchActivation{
						MapID: mapID, Candidate: candidate, Active: true,
					}, 1, players)
					if err != nil || !enabled {
						t.Fatalf("start data: enabled=%t err=%v", enabled, err)
					}
					wire, err := data.MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					decoded, err := game.ParseCreateNPCBossNetwork(wire)
					if err != nil || len(decoded.Bosses) != 1 {
						t.Fatalf("wire Boss inventory: %+v err=%v", decoded, err)
					}
					boss := decoded.Bosses[0]
					poolPlayers := players
					if mapID == 11 {
						poolPlayers = 1
					}
					countCoins := func(items []game.BossItemInfo) int {
						count := 0
						for _, item := range items {
							if reward, ok := sceneelement.NativeReward(sceneelement.ID(item.ItemID)); ok && reward.Kind == sceneelement.RewardMatchSugar {
								if item.ItemID != uint32(sceneelement.SugarCoin100) {
									t.Fatalf("configured money reintroduced: %+v", item)
								}
								count += int(item.ItemCount)
							}
						}
						return count
					}
					wantCoins := 6 * poolPlayers
					if mapID == 11 {
						wantCoins /= 2
					}
					if got := countCoins(boss.NormalItems) + countCoins(boss.OutfitItems); got != wantCoins {
						t.Fatalf("coin count=%d, want %d for map %d", got, wantCoins, mapID)
					}
					deathXP := 0
					for _, item := range boss.OutfitItems {
						if reward, ok := sceneelement.NativeReward(sceneelement.ID(item.ItemID)); ok && reward.Kind == sceneelement.RewardCompetitiveExperience {
							deathXP += int(reward.Value) * int(item.ItemCount)
						}
					}
					wantXP := 300 * poolPlayers
					if candidate.Entity.HP > 5 {
						wantXP = 200 * poolPlayers
						if countCoins(boss.OutfitItems) != 0 {
							t.Fatal("large Boss money moved from hit pool to death pool")
						}
					} else if countCoins(boss.NormalItems) != 0 {
						t.Fatal("small Boss money moved from death pool to hit pool")
					}
					if deathXP != wantXP {
						t.Fatalf("death XP=%d, want unchanged %d", deathXP, wantXP)
					}
				})
			}
		}
	}
}

func TestBossEconomyLegacyHostOnlyCannotBypassPeer(t *testing.T) {
	candidate, _ := mapdata.LookupCompetitiveBossCandidate("first_mate")
	candidate.Activation = mapdata.CompetitiveBossActivationHostOnly
	participants := []match.CompetitiveParticipant{{PlayerID: 1}, {PlayerID: 2}}
	inventories := map[uint16][]game.ItemInfo{1: {game.NewPermanentItemInfo(460, 2)}}
	plan, satisfied, err := competitiveBossCandidateConsumptionPlan(candidate, participants, inventories, 1)
	if err != nil || satisfied || len(plan) != 0 {
		t.Fatalf("legacy host-only bypass: plan=%v satisfied=%t err=%v", plan, satisfied, err)
	}
	inventories[2] = []game.ItemInfo{game.NewPermanentItemInfo(450, 30)}
	plan, satisfied, err = competitiveBossCandidateConsumptionPlan(candidate, participants, inventories, 1)
	if err != nil || !satisfied || len(plan[1]) != 1 || len(plan[2]) != 1 ||
		plan[1][0].ItemID != 460 || plan[1][0].Count != 1 || plan[2][0].ItemID != 450 || plan[2][0].Count != 30 {
		t.Fatalf("per-player alternative debit: plan=%v satisfied=%t err=%v", plan, satisfied, err)
	}
	if inventories[1][0].NumOfItem != 2 || inventories[2][0].NumOfItem != 30 {
		t.Fatal("qualification debited inventory")
	}
}
