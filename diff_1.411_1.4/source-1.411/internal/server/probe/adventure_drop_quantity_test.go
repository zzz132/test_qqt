package probe

import (
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petegg"
)

func TestDailyModePetQuantityMatchesOrdinaryCompetitive(t *testing.T) {
	catalog := bossLimitClientCatalog(t)
	selected, ok := catalog.CompetitiveMap(11)
	if !ok || selected.NativeRule == 0 {
		t.Fatal("missing water 11 rule")
	}
	today, _ := adventurereward.DayAt(time.Now())
	server := &Server{mapCatalog: catalog, petCardsByItem: map[uint16]petcatalog.CardLink{}}
	server.dailyAdventure.competitiveDay = today
	var seeds [2]uint32
	for seed := uint32(1); seed < 10000 && (seeds[0] == 0 || seeds[1] == 0); seed++ {
		pet, hit := competitiveBossPetCardReward(11, "sailor", seed)
		if hit {
			seeds[0] = seed
			server.petCardsByItem[pet.CardItemID] = petcatalog.CardLink{ItemID: uint32(pet.CardItemID), PetTypeID: pet.PetTypeID}
		} else {
			seeds[1] = seed
		}
	}
	for index, seed := range seeds {
		if seed == 0 {
			t.Fatal("missing hit/miss fixture")
		}
		server.dailyAdventure.competitiveMode = 0
		ordinary, err := server.competitiveBossRewardItems(11, "sailor", seed, 2)
		if err != nil {
			t.Fatal(err)
		}
		server.dailyAdventure.competitiveMode = selected.NativeRule
		featured, err := server.competitiveBossRewardItems(11, "sailor", seed, 2)
		if err != nil || !reflect.DeepEqual(ordinary, featured) {
			t.Fatalf("seed %d daily inventory = %+v, ordinary = %+v, err=%v", seed, featured, ordinary, err)
		}
		count := 0
		for _, item := range featured.OutfitItems {
			if petegg.IsCard(item.ItemID) {
				count += int(item.ItemCount)
			}
		}
		if count != 1-index {
			t.Fatalf("seed %d: %d cards", seed, count)
		}
	}
}
