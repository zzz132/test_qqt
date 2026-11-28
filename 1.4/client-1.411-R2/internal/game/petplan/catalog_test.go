package petplan

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestPlanCatalogRanksMappingsAndFixedSugarReplacement(t *testing.T) {
	wantRanks := map[Rank]int{RankS: 13, RankA: 14, RankB: 15, RankC: 14, RankD: 14}
	seenCards := make(map[uint16]struct{})
	seenTypes := make(map[uint32]struct{})
	sugarTalents, sugarShines := 0, 0
	for _, pet := range All() {
		wantRanks[pet.Rank]--
		if _, duplicate := seenCards[pet.CardItemID]; duplicate {
			t.Fatalf("duplicate card item %d", pet.CardItemID)
		}
		if _, duplicate := seenTypes[pet.PetTypeID]; duplicate {
			t.Fatalf("duplicate pet type %d", pet.PetTypeID)
		}
		seenCards[pet.CardItemID] = struct{}{}
		seenTypes[pet.PetTypeID] = struct{}{}
		for _, talent := range pet.Talents {
			// Preserve the one-time replacement in the historical spreadsheet;
			// the new authored pets are not part of that random selection.
			if talent.Target == "糖币" && pet.CardItemID < 28079 {
				sugarTalents++
				if talent.Kind == TalentShine {
					sugarShines++
				}
			}
		}
	}
	if len(seenCards) != 70 || len(seenTypes) != 70 {
		t.Fatalf("plan identities = cards:%d types:%d, want 70/70", len(seenCards), len(seenTypes))
	}
	for rank, remaining := range wantRanks {
		if remaining != 0 {
			t.Fatalf("rank %s count differs by %d", rank, -remaining)
		}
	}
	if sugarTalents != 12 || sugarShines != 6 {
		t.Fatalf("sugar talents = %d with %d shines, want 12/6", sugarTalents, sugarShines)
	}
}

func TestSRankAssignmentsAreLimitedToLargeBossMaps(t *testing.T) {
	wantS := map[string]bool{
		"圣诞老人": true, "独角兽": true, "九尾狐": true,
		"至尊火麒麟": true, "熊猫大宝": true, "雪人": true,
		"白光虎": true, "神龙": true, "海豚": true, "地狱火龙": true,
		"沙漠乔驼": true, "霜月猫爵": true, "缀夜星": true,
	}
	for _, pet := range ByRank(RankS) {
		if !wantS[pet.Name] {
			t.Fatalf("unexpected S pet %q", pet.Name)
		}
		delete(wantS, pet.Name)
	}
	if len(wantS) != 0 {
		t.Fatalf("missing S pets: %v", wantS)
	}
	want := map[string]int{
		"first_mate": 1, "hook": 2, "great_nian": 2,
		"christmas_griffin": 1, "ghost_griffin": 1, "rooney": 2,
		"golden_prince": 1,
	}
	for bossID, count := range want {
		pets := SRankForBoss(bossID)
		if len(pets) != count {
			t.Fatalf("Boss %s S pool = %+v, want %d", bossID, pets, count)
		}
		for _, pet := range pets {
			if pet.Rank != RankS {
				t.Fatalf("Boss %s S pool contains %+v", bossID, pet)
			}
			if (pet.CardItemID == StarfleeceCardItemID) != (bossID == "golden_prince") {
				t.Fatalf("Starfleece assigned to the wrong S pool: %s %+v", bossID, pet)
			}
		}
	}
	if horse, _ := ByCardItem(28048); horse.Rank != RankA {
		t.Fatalf("寒光马 rank = %s, want A", horse.Rank)
	}
	if unicorn, _ := ByCardItem(28057); unicorn.Rank != RankS {
		t.Fatalf("独角兽 rank = %s, want S", unicorn.Rank)
	}
	for _, bossID := range []string{"sailor", "little_nian", "thief_griffin", "cristiano", "jie_prince"} {
		if pets := SRankForBoss(bossID); len(pets) != 0 {
			t.Fatalf("small Boss %s has S pool %+v", bossID, pets)
		}
	}
}

func TestClientCardPlanSnapshotMatchesServerPlan(t *testing.T) {
	type clientTalent struct {
		Target  string     `json:"target"`
		Kind    TalentKind `json:"kind"`
		Percent uint16     `json:"percent"`
	}
	type clientPet struct {
		CardItemID uint16         `json:"card_item_id"`
		PetTypeID  uint32         `json:"pet_type_id"`
		Name       string         `json:"name"`
		Rank       Rank           `json:"rank"`
		Talents    []clientTalent `json:"talents"`
	}
	var document struct {
		SchemaVersion uint32      `json:"schema_version"`
		Pets          []clientPet `json:"pets"`
	}
	data, err := os.ReadFile("client_card_plan.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if document.SchemaVersion != 1 {
		t.Fatalf("client card plan schema = %d, want 1", document.SchemaVersion)
	}
	want := All()
	if len(document.Pets) != len(want) {
		t.Fatalf("client card plan pets = %d, want %d", len(document.Pets), len(want))
	}
	for index, actual := range document.Pets {
		expected := want[index]
		if actual.CardItemID != expected.CardItemID || actual.PetTypeID != expected.PetTypeID || actual.Name != expected.Name || actual.Rank != expected.Rank {
			t.Fatalf("client card plan pet %d = %+v, want %+v", index, actual, expected)
		}
		talents := make([]Talent, len(actual.Talents))
		for talentIndex, value := range actual.Talents {
			talents[talentIndex] = Talent{Target: value.Target, Kind: value.Kind, Percent: value.Percent}
		}
		if len(talents) != len(expected.Talents) || (len(talents) > 0 && !reflect.DeepEqual(talents, expected.Talents)) {
			t.Fatalf("client card plan pet %d talents = %+v, want %+v", actual.CardItemID, talents, expected.Talents)
		}
	}
}
