package mapdata

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/itemcatalog"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/game/petplan"
)

func TestAdventureDropQuantityBoundariesAndIsolation(t *testing.T) {
	stage := AdventureStageRule{MapID: 1601}
	group := AdventureNPCDropGroup{BossID: 30001, DropCount: 3, DropChance: 100, ExtraMaterialChance: 100,
		NormalItems: []AdventureNPCDropItem{
			{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"},
			{ItemID: 28001, Quantity: 1, Weight: 1, Kind: "pet-card"},
			{ItemID: 26001, Quantity: 1, Weight: 1, Kind: "pet-food"},
		}}
	before := stage.SelectNPCDropInventory(group, 1)
	for _, fixture := range []struct {
		level byte
		extra uint16
	}{{0, 0}, {4, 0}, {5, 0}, {8, 0}, {9, 0}, {10, 0}, {255, 0}} {
		t.Run(fmt.Sprint(fixture.level), func(t *testing.T) {
			boosted := stage.WithDropQuantityBonuses(fixture.level, true)
			got := boosted.SelectNPCDropInventory(group, 1)
			if len(got) != len(before) {
				t.Fatalf("item identities changed: %+v", got)
			}
			for i, item := range got {
				want := before[i]
				if item.Kind == "material" {
					want.Quantity += fixture.extra
				}
				if item != want {
					t.Fatalf("item=%+v want=%+v", item, want)
				}
			}
			if again := boosted.WithDropQuantityBonuses(fixture.level, true).SelectNPCDropInventory(group, 1); !reflect.DeepEqual(again, got) {
				t.Fatal("reapplying stage policy accumulated quantities")
			}
			if disabled := boosted.WithDropQuantityBonuses(fixture.level, false).SelectNPCDropInventory(group, 1); !reflect.DeepEqual(disabled, before) {
				t.Fatal("contest policy retained ordinary bonuses")
			}
		})
	}
	if after := stage.SelectNPCDropInventory(group, 1); !reflect.DeepEqual(after, before) {
		t.Fatal("shared stage or pool mutated")
	}
	if got := saturatingAdventureDropQuantity(math.MaxUint16, 2); got != math.MaxUint16 {
		t.Fatalf("quantity wrapped: %d", got)
	}
}

func TestCandidateAdventureLootAllDifficultiesAndCatalogIsolation(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit candidate resource root required")
	}
	rulesPath := os.Getenv("QQT_TEST_ADVENTURE_RULES")
	if rulesPath == "" {
		rulesPath = filepath.Join("..", "..", "..", "configs", "adventure-rules.json")
	}
	rules, err := LoadAdventureRules(rulesPath)
	if err != nil {
		t.Fatal(err)
	}
	pets, err := petcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	_, registry, err := itemcatalog.LoadItemRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	known := map[uint32]bool{}
	for _, item := range registry {
		known[item.ItemID] = true
	}
	// Historical crafting materials are registered in the client's XML/BLC
	// item tables rather than itemCFG's shop/account dictionary. Use the same
	// complete resource catalog as the production bootstrap for those IDs.
	resourceItems, err := itemcatalog.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range resourceItems {
		known[item.ID] = true
	}
	cards, books := map[uint32]bool{}, map[uint32]bool{}
	for _, card := range pets.CardLinks {
		cards[card.ItemID] = true
	}
	for _, book := range pets.SkillBooks {
		books[book.ItemID] = true
	}
	if len(cards) != 86 || len(books) != 80 {
		t.Fatalf("actual candidate card/book counts=%d/%d", len(cards), len(books))
	}
	for _, id := range []uint32{uint32(petplan.LittleLoliCardItemID), uint32(petplan.StarfleeceCardItemID)} {
		if !cards[id] {
			t.Fatalf("current pet card %d missing from candidate", id)
		}
	}
	for _, id := range rules.DropItemIDs() {
		if !known[id] || id <= math.MaxUint16 && petplan.IsPreviewCard(uint16(id)) {
			t.Fatalf("normal drop item %d is unregistered or GM preview-only", id)
		}
	}
	for id := uint32(27001); id <= 27080; id++ {
		if !known[id] || !books[id] {
			t.Fatalf("level book %d missing from actual registry/pet skill mapping", id)
		}
	}
	// Fixed quantity increases are additive per successfully selected NPC item
	// and per successful wall roll, independent of the random item identity.
	materialExtra := [...]uint16{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	seenBooks := map[uint32]bool{}
	npcCases, wallCases, petSelections, materialSelections := 0, 0, 0, 0
	for _, stage := range rules.Maps {
		t.Run(fmt.Sprint(stage.MapID), func(t *testing.T) {
			original := stage.WithDropQuantityBonuses(0, false)
			seenStageBook := false
			unitWallQuantity := map[uint32]uint32{}
			for _, item := range stage.WallItems {
				unitWallQuantity[item.ItemID] = uint32(item.Quantity)
			}
			for seed := uint32(1); seed <= 512; seed++ {
				wallBefore, err := original.SelectWallItemInventory(seed)
				if err != nil {
					t.Fatal(err)
				}
				for level, extra := range materialExtra {
					boosted := stage.WithDropQuantityBonuses(byte(level), true)
					wallAfter, err := boosted.SelectWallItemInventory(seed)
					if err != nil || len(wallBefore) != len(wallAfter) {
						t.Fatalf("seed%d difficulty%d changed successful wall identities: %+v error=%v", seed, level, wallAfter, err)
					}
					for i, item := range wallAfter {
						unit := unitWallQuantity[item.ItemID]
						if unit == 0 || wallBefore[i].Quantity%unit != 0 || item.ItemID != wallBefore[i].ItemID || item.Quantity != wallBefore[i].Quantity+wallBefore[i].Quantity/unit*uint32(extra) {
							t.Fatalf("seed%d difficulty%d wall=%+v before=%+v fixed-extra=%d", seed, level, item, wallBefore[i], extra)
						}
					}
					wallCases++
					for _, group := range stage.NPCDropGroups {
						before := original.SelectNPCDropInventory(group, seed)
						after := boosted.SelectNPCDropInventory(group, seed)
						if len(after) < len(before) || len(after) > len(before)+1 || len(after) > 10 {
							t.Fatalf("seed%d difficulty%d NPC%d original slot count %d after %d", seed, level, group.BossID, len(before), len(after))
						}
						hasPet := false
						for i, item := range before {
							got := after[i]
							if item.Kind == "pet-skill-book" {
								if !books[got.ItemID] || got.Kind != item.Kind || got.Quantity != item.Quantity {
									t.Fatalf("ordinary book slot does not resolve to valid unchanged-quantity book: %+v", got)
								}
								continue
							}
							want := item
							switch item.Kind {
							case "pet-card":
								hasPet = true
								petSelections++
							case "material":
								want.Quantity += extra
								materialSelections++
							}
							if got != want {
								t.Fatalf("seed%d difficulty%d NPC%d original nonbook identity/chance changed: %+v want %+v", seed, level, group.BossID, got, want)
							}
						}
						if hasPet && len(after) != len(before) {
							t.Fatal("independent new-book roll diluted a successful pet inventory")
						}
						for _, item := range after {
							if !known[item.ItemID] || item.ItemID <= math.MaxUint16 && petplan.IsPreviewCard(uint16(item.ItemID)) {
								t.Fatalf("unregistered/preview item reached native inventory: %+v", item)
							}
							if item.Kind == "pet-skill-book" {
								seenBooks[item.ItemID], seenStageBook = true, true
							}
							if item.Kind == "pet-card" && !cards[item.ItemID] {
								t.Fatal("unknown card entered NPC drop", item)
							}
						}
						npcCases++
					}
					if disabled := boosted.WithDropQuantityBonuses(byte(level), false); !reflect.DeepEqual(disabled.SelectNPCDropInventory(stage.NPCDropGroups[0], seed), original.SelectNPCDropInventory(stage.NPCDropGroups[0], seed)) {
						t.Fatal("disabling ordinary policy left material/pet/book bonuses enabled")
					}
				}
			}
			if !seenStageBook {
				t.Fatal("ordinary map has no successful skill-book sample")
			}
		})
	}
	if len(seenBooks) != 80 || petSelections == 0 || materialSelections == 0 {
		t.Fatalf("empty coverage books=%d pet=%d materials=%d", len(seenBooks), petSelections, materialSelections)
	}
	t.Logf("candidate84-card/80-book metadata: %d ordinary maps, all difficulties0..9, %d NPC and %d wall seeded cases, %d unchanged pet successes, %d fixed material quantities; all80 books observed, no GM preview drops", len(rules.Maps), npcCases, wallCases, petSelections, materialSelections)
}

func TestAdventureAllEightySkillBooksPreserveOriginalOtherLoot(t *testing.T) {
	stage := AdventureStageRule{MapID: 1601, AllPetSkillBookLevels: true, MissingSkillBookChancePercent: 5}
	group := AdventureNPCDropGroup{BossID: 30001, DropCount: 3, DropChance: 78, NormalItems: []AdventureNPCDropItem{
		{ItemID: 30001, Quantity: 1, Weight: 40, Kind: "material"},
		{ItemID: 28001, Quantity: 1, Weight: 3, Kind: "pet-card"},
		{ItemID: 26001, Quantity: 1, Weight: 20, Kind: "pet-food"},
		{ItemID: 27001, Quantity: 1, Weight: 8, Kind: "pet-skill-book"},
		{ItemID: 27031, Quantity: 1, Weight: 8, Kind: "pet-skill-book"},
	}}
	boosted := stage.WithDropQuantityBonuses(0, true)
	seen := map[uint32]int{}
	for seed := uint32(1); seed <= 20000; seed++ {
		before, after := stage.SelectNPCDropInventory(group, seed), boosted.SelectNPCDropInventory(group, seed)
		if len(after) != len(before) {
			t.Fatalf("seed %d changed skill-slot or original selection count", seed)
		}
		unique := map[uint32]bool{}
		for i, item := range after {
			if unique[item.ItemID] {
				t.Fatalf("seed %d repeated book/item %d", seed, item.ItemID)
			}
			unique[item.ItemID] = true
			if before[i].Kind == "pet-skill-book" {
				if item.Kind != "pet-skill-book" || item.ItemID < 27001 || item.ItemID > 27080 || item.Quantity != before[i].Quantity {
					t.Fatalf("invalid book %+v", item)
				}
				seen[item.ItemID]++
			} else {
				want := before[i]
				if item != want {
					t.Fatalf("seed %d changed existing nonbook chance/identity: %+v vs %+v", seed, item, want)
				}
			}
		}
	}
	if len(seen) != 80 {
		t.Fatalf("obtainable books=%d, want80", len(seen))
	}
}

func TestAdventureMissingSkillSlotsUseIndependentFivePercent(t *testing.T) {
	stage := AdventureStageRule{MapID: 1600, AllPetSkillBookLevels: true, MissingSkillBookChancePercent: 5}
	group := AdventureNPCDropGroup{BossID: 30001, DropCount: 1, DropChance: 38, NormalItems: []AdventureNPCDropItem{
		{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"},
	}}
	boosted := stage.WithDropQuantityBonuses(0, true)
	books, rescued := 0, 0
	seen := map[uint32]bool{}
	for seed := uint32(1); seed <= 40000; seed++ {
		before, after := stage.SelectNPCDropInventory(group, seed), boosted.SelectNPCDropInventory(group, seed)
		if len(after) < len(before) || len(after) > len(before)+1 {
			t.Fatalf("seed %d replaced original inventory", seed)
		}
		for i := range before {
			if before[i] != after[i] {
				t.Fatalf("seed %d changed base inventory", seed)
			}
		}
		if len(after) > len(before) {
			book := after[len(after)-1]
			if book.Kind != "pet-skill-book" || book.ItemID < 27001 || book.ItemID > 27080 || book.Quantity != 1 {
				t.Fatalf("bad bonus book %+v", book)
			}
			books++
			seen[book.ItemID] = true
			if len(before) == 0 {
				rescued++
			}
		}
	}
	if books < 1850 || books > 2150 || rescued < 1050 || rescued > 1400 || len(seen) != 80 {
		t.Fatalf("independent5%% books=%d rescued=%d distinct=%d", books, rescued, len(seen))
	}
}

func TestAdventurePetSuccessKeepsOriginalSingleCard(t *testing.T) {
	stage := AdventureStageRule{MapID: 1802, AllPetSkillBookLevels: true, MissingSkillBookChancePercent: 100}
	group := AdventureNPCDropGroup{BossID: 31020, DropCount: 1, DropChance: 100,
		PetDrop:     &AdventurePetDrop{ItemID: 28049, ChancePercent: 3},
		NormalItems: []AdventureNPCDropItem{{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"}}}
	boosted := stage.WithDropQuantityBonuses(9, true)
	successes := 0
	for seed := uint32(1); seed <= 30000; seed++ {
		before := stage.SelectNPCDropInventory(group, seed)
		if len(before) != 1 || before[0].Kind != "pet-card" {
			continue
		}
		successes++
		after := boosted.SelectNPCDropInventory(group, seed)
		if len(after) != 1 || after[0].ItemID != 28049 || after[0].Quantity != 1 {
			t.Fatalf("pet roll diluted by another item: %+v", after)
		}
	}
	if successes < 800 || successes > 1000 {
		t.Fatalf("original pet probability changed: %d", successes)
	}
}

func TestAdventureWeightedPetSlotsAreNotDilutedByNewBookRoll(t *testing.T) {
	stage := AdventureStageRule{MapID: 1600, AllPetSkillBookLevels: true, MissingSkillBookChancePercent: 100}
	group := AdventureNPCDropGroup{BossID: 30001, DropCount: 2, DropChance: 100, NormalItems: []AdventureNPCDropItem{
		{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"},
		{ItemID: 28001, Quantity: 1, Weight: 1, Kind: "pet-card"},
	}}
	before := stage.SelectNPCDropInventory(group, 1)
	after := stage.WithDropQuantityBonuses(0, true).SelectNPCDropInventory(group, 1)
	if len(before) != len(after) {
		t.Fatal("weighted-pet native subset grew")
	}
	for i, item := range after {
		want := before[i]
		if item != want {
			t.Fatalf("weighted-pet drop changed %+v vs %+v", item, want)
		}
	}
}

func TestAdventureWallFixedBonusDoesNotChangeRolls(t *testing.T) {
	stage := AdventureStageRule{MapID: 1600, WallDropRolls: 5, WallDropChance: 35, WallItems: []AdventureNPCDropItem{
		{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"},
		{ItemID: 30002, Quantity: 1, Weight: 1, Kind: "material"},
	}}
	for seed := uint32(1); seed <= 1000; seed++ {
		before, err := stage.SelectWallItemInventory(seed)
		if err != nil {
			t.Fatal(err)
		}
		for _, level := range []byte{4, 5, 8, 9} {
			after, err := stage.WithDropQuantityBonuses(level, true).SelectWallItemInventory(seed)
			if err != nil || len(before) != len(after) {
				t.Fatalf("seed %d level%d changed wall roll identity: %+v err=%v", seed, level, after, err)
			}
			for i, item := range after {
				if item.ItemID != before[i].ItemID || item.Quantity != before[i].Quantity {
					t.Fatalf("wall quantity %+v vs %+v", item, before[i])
				}
			}
		}
	}
}

func TestProjectEveryOrdinaryAdventureStageCanDropEveryBookLevel(t *testing.T) {
	rules := loadLostForestRules(t)
	if !rules.AllPetSkillBookLevels || rules.MissingSkillBookChancePercent != 5 {
		t.Fatal("project all-level book policy not enabled")
	}
	for _, stage := range rules.Maps {
		boosted := stage.WithDropQuantityBonuses(5, true)
		seenBook := false
		for seed := uint32(1); seed <= 1024 && !seenBook; seed++ {
			for _, group := range stage.NPCDropGroups {
				selected := boosted.SelectNPCDropInventory(group, seed)
				if len(selected) > 10 {
					t.Fatalf("map%d group%d exceeds native slots", stage.MapID, group.BossID)
				}
				for _, item := range selected {
					if item.Kind == "pet-skill-book" {
						seenBook = true
					}
				}
			}
		}
		if !seenBook {
			t.Errorf("map%d has no obtainable book", stage.MapID)
		}
	}
	ids := map[uint32]bool{}
	for _, id := range rules.DropItemIDs() {
		ids[id] = true
	}
	for id := uint32(27001); id <= 27080; id++ {
		if !ids[id] {
			t.Errorf("book%d absent from startup resource validation", id)
		}
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-drop-pools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var source struct {
		All    bool                     `json:"all_pet_skill_book_levels"`
		Chance byte                     `json:"missing_skill_book_chance_percent"`
		Tiers  []AdventureSkillBookTier `json:"skill_book_tiers"`
	}
	if err = json.Unmarshal(data, &source); err != nil || !source.All || source.Chance != 5 {
		t.Fatalf("source/derived book policy drift: %+v err=%v", source, err)
	}
	if !reflect.DeepEqual(source.Tiers, rules.SkillBookTiers) {
		t.Fatal("source/derived skill-book level bands differ")
	}
}
