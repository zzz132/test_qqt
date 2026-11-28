package probe

import (
	"testing"

	"qqtang/internal/game/mapdata"
	"qqtang/internal/game/petplan"
	"qqtang/internal/protocol/game"
)

func TestWater11DesertQiaotuoDeathDrop(t *testing.T) {
	candidates := mapdata.LookupCompetitiveBossCandidates(11)
	if len(candidates) != 1 || candidates[0].ID != "sailor" {
		t.Fatal("exclusive reward must stay bound to water 11")
	}
	pet, ok := petplan.ByCardItem(28080)
	if !ok || pet.Name != "沙漠乔驼" || pet.Rank != petplan.RankS {
		t.Fatalf("exclusive card = %+v, found %v", pet, ok)
	}
	server := &Server{config: Config{CompetitiveBossRewards: map[string][]CompetitiveBossRewardConfig{}}}
	countCard := func(items []game.BossItemInfo) uint32 {
		var count uint32
		for _, item := range items {
			if item.ItemID == 28080 {
				count += uint32(item.ItemCount)
			}
		}
		return count
	}
	hits := 0
	var hitSeed uint32
	for seed := uint32(1); seed <= 100_000; seed++ {
		inventory, err := server.competitiveBossRewardItems(11, "sailor", seed, 1)
		if err != nil {
			t.Fatal(err)
		}
		if countCard(inventory.NormalItems) != 0 {
			t.Fatal("exclusive card entered nonlethal hit pool")
		}
		count := countCard(inventory.OutfitItems)
		if count > 1 {
			t.Fatal("more than one exclusive card per Boss")
		}
		if count == 1 {
			hits++
			hitSeed = seed
		}
		// The old grades and species keep the same seeds. Only previously
		// empty seeds can produce the exclusive card.
		original, dropped := competitiveBossPetCardReward(124, "sailor", seed)
		otherCards := 0
		for _, item := range inventory.OutfitItems {
			if item.ItemID != 28080 && petplan.IsPlanCard(item.ItemID) {
				otherCards++
				if !dropped || item.ItemID != uint32(original.CardItemID) || item.ItemCount != 1 {
					t.Fatalf("seed %d changed original card: %+v", seed, item)
				}
			}
		}
		if (dropped && otherCards != 1) || (!dropped && otherCards != 0) {
			t.Fatalf("seed %d lost/added an original card", seed)
		}
		wantExclusive := competitiveBossPetRoll(seed, "sailor", "grade", 10_000) >= 3_250 &&
			competitiveBossPetRoll(seed, "sailor", "grade", 10_000) < 3_260
		if (count == 1) != wantExclusive || dropped && count != 0 {
			t.Fatalf("seed %d: original=%t, exclusive=%d, expected exclusive=%t", seed, dropped, count, wantExclusive)
		}
	}
	if hits < 70 || hits > 130 {
		t.Fatalf("100,000 seeds: %d exclusive hits", hits)
	}
	t.Logf("100,000 seeds: %d exclusive cards and no simultaneous drops", hits)
	sailor, _ := mapdata.LookupCompetitiveBossCandidate("sailor")
	for _, mapID := range []uint32{0, 11, 124} {
		data, enabled, err := server.competitiveBossStartData(competitiveMatchActivation{MapID: mapID, Candidate: sailor, Active: true}, hitSeed, 1)
		if err != nil || !enabled || len(data.Bosses) != 1 {
			t.Fatalf("map %d start data=%+v, %v", mapID, data, err)
		}
		want := uint32(0)
		if mapID == 11 {
			want = 1
		}
		if got := countCard(data.Bosses[0].OutfitItems); got != want {
			t.Fatalf("map %d exclusive count=%d, want %d", mapID, got, want)
		}
	}
	for players := 1; players <= 8; players++ {
		inventory, err := server.competitiveBossRewardItems(11, "sailor", hitSeed, players)
		if err != nil || countCard(inventory.OutfitItems) != 1 {
			t.Fatalf("players=%d exclusive count changed: %+v, %v", players, inventory, err)
		}
	}
	for _, mapID := range []uint32{12, 102, 104, 124, 211, 212, 411, 510, 511, 512, 513, 701, 702, 905, 906, 910} {
		for _, candidate := range mapdata.LookupCompetitiveBossCandidates(mapID) {
			for seed := uint32(1); seed <= 10_000; seed++ {
				inventory, err := server.competitiveBossRewardItems(mapID, candidate.ID, seed, 8)
				if err != nil || countCard(inventory.OutfitItems) != 0 || countCard(inventory.NormalItems) != 0 {
					t.Fatalf("exclusive card leaked to map %d seed %d: %v", mapID, seed, err)
				}
			}
		}
	}
}
