package mapdata

import (
	"reflect"
	"testing"
)

func TestNPCMaterialBonusRescuesEmptyRollAndPreservesOtherLoot(t *testing.T) {
	stage := AdventureStageRule{MapID: 1601}
	group := AdventureNPCDropGroup{BossID: 30033, DropCount: 1, DropChance: 38,
		NormalItems: []AdventureNPCDropItem{
			{ItemID: 30001, Quantity: 1, Kind: "material", Weight: 40, MaterialRarityWeight: 3},
			{ItemID: 30006, Quantity: 1, Kind: "material", Weight: 40, MaterialRarityWeight: 1},
			{ItemID: 30092, Quantity: 1, Kind: "material", Weight: 20},
			{ItemID: 28001, Quantity: 1, Kind: "pet-card", Weight: 10},
			{ItemID: 27001, Quantity: 1, Kind: "pet-skill", Weight: 10},
			{ItemID: 26001, Quantity: 1, Kind: "pet-food", Weight: 10},
		},
	}
	originalItems := append([]AdventureNPCDropItem(nil), group.NormalItems...)
	const seeds = 20000
	var originalMaterials, totalMaterials, rescued int
	for seed := uint32(1); seed <= seeds; seed++ {
		original := stage.SelectNPCDropInventory(group, seed)
		boosted := group
		boosted.ExtraMaterialChance = 40
		got := stage.SelectNPCDropInventory(boosted, seed)
		if !reflect.DeepEqual(got, stage.SelectNPCDropInventory(boosted, seed)) {
			t.Fatalf("seed %d differs between peers", seed)
		}
		var originalOther, gotOther []AdventureNPCDropItem
		for _, item := range original {
			if item.Kind == "material" {
				originalMaterials += int(item.Quantity)
			} else {
				originalOther = append(originalOther, item)
			}
		}
		seen := make(map[uint32]bool)
		for _, item := range got {
			if seen[item.ItemID] {
				t.Fatalf("duplicate native item %d at seed %d", item.ItemID, seed)
			}
			seen[item.ItemID] = true
			if item.Kind == "material" {
				totalMaterials += int(item.Quantity)
			} else {
				gotOther = append(gotOther, item)
			}
		}
		if !reflect.DeepEqual(originalOther, gotOther) {
			t.Fatalf("seed %d altered pet loot: %v / %v", seed, originalOther, gotOther)
		}
		if len(original) == 0 && len(got) > 0 {
			rescued++
		}
	}
	// Original material mean is ~0.292; the independent roll adds ~0.4,
	// and rescues ~0.62*0.4 of the originally empty inventories.
	if extra := totalMaterials - originalMaterials; extra < 7600 || extra > 8400 || rescued < 4550 || rescued > 5350 {
		t.Fatalf("bonus is missing or correlated: original=%d total=%d rescued=%d", originalMaterials, totalMaterials, rescued)
	}
	if !reflect.DeepEqual(group.NormalItems, originalItems) {
		t.Fatal("selection changed the configured pool")
	}
}

func TestNPCMaterialBonusMergesQuantityAndKeepsRarity(t *testing.T) {
	stage := AdventureStageRule{MapID: 1601}
	group := AdventureNPCDropGroup{BossID: 30033, DropCount: 1, DropChance: 100, ExtraMaterialChance: 100,
		NormalItems: []AdventureNPCDropItem{{ItemID: 30001, Quantity: 1, Kind: "material", Weight: 1}},
	}
	if got := stage.SelectNPCDropInventory(group, 1); len(got) != 1 || got[0].Quantity != 2 {
		t.Fatalf("double material roll = %+v", got)
	}
	// An empty original roll still has the material-only fallback, including
	// materials outside the explicit rarity list.
	group.DropChance = 0
	group.NormalItems = []AdventureNPCDropItem{
		{ItemID: 30001, Quantity: 1, Kind: "material", Weight: 10, MaterialRarityWeight: 3},
		{ItemID: 30003, Quantity: 1, Kind: "material", Weight: 10, MaterialRarityWeight: 2},
		{ItemID: 30006, Quantity: 1, Kind: "material", Weight: 10, MaterialRarityWeight: 1},
		{ItemID: 30092, Quantity: 1, Kind: "material", Weight: 10},
	}
	counts := make(map[uint32]int)
	for seed := uint32(1); seed <= 24000; seed++ {
		got := stage.SelectNPCDropInventory(group, seed)
		if len(got) != 1 || got[0].Kind != "material" {
			t.Fatalf("empty roll not rescued: %+v", got)
		}
		counts[got[0].ItemID]++
	}
	for id, expected := range map[uint32]int{30001: 9000, 30003: 6000, 30006: 3000, 30092: 6000} {
		if counts[id] < expected-400 || counts[id] > expected+400 {
			t.Fatalf("material %d has %d selections, want near %d", id, counts[id], expected)
		}
	}
}

func TestSelectNPCDropInventoryUsesWeightsWithoutReplacement(t *testing.T) {
	stage := AdventureStageRule{MapID: 1601}
	group := AdventureNPCDropGroup{
		BossID: 30001, DropCount: 3, DropChance: 100,
		NormalItems: []AdventureNPCDropItem{
			{ItemID: 30001, Quantity: 1, Weight: 100},
			{ItemID: 30002, Quantity: 1, Weight: 10},
			{ItemID: 28001, Quantity: 1, Weight: 1},
			{ItemID: 28002, Quantity: 1, Weight: 1},
		},
	}
	first := stage.SelectNPCDropInventory(group, 0x12345678)
	second := stage.SelectNPCDropInventory(group, 0x12345678)
	if len(first) != 3 || len(second) != 3 {
		t.Fatalf("weighted selection lengths = %d/%d, want 3/3", len(first), len(second))
	}
	seen := make(map[uint32]struct{}, len(first))
	for index := range first {
		if first[index].ItemID != second[index].ItemID {
			t.Fatalf("weighted selection is not deterministic: %+v versus %+v", first, second)
		}
		if _, duplicate := seen[first[index].ItemID]; duplicate {
			t.Fatalf("weighted selection repeated item %d", first[index].ItemID)
		}
		seen[first[index].ItemID] = struct{}{}
	}
}

func TestAdventureMaterialRarityPreservesOtherItemShares(t *testing.T) {
	candidates := []AdventureNPCDropItem{
		{ItemID: 30001, Kind: "material", Weight: 40, MaterialRarityWeight: 3},
		{ItemID: 30006, Kind: "material", Weight: 40, MaterialRarityWeight: 1},
		{ItemID: 30092, Kind: "material", Weight: 20},
		{ItemID: 26002, Kind: "pet-food", Weight: 20},
		{ItemID: 28001, Kind: "pet-card", Weight: 10},
	}
	stage := AdventureStageRule{MapID: 1601}
	group := AdventureNPCDropGroup{BossID: 30001, DropCount: 3, DropChance: 100, NormalItems: candidates}
	for seed := uint32(1); seed <= 1000; seed++ {
		got := stage.SelectNPCDropInventory(group, seed)
		original := selectOriginalAdventureNPCInventory(stage, group, seed)
		var gotOther, originalOther []uint32
		for _, item := range got {
			if item.MaterialRarityWeight == 0 {
				gotOther = append(gotOther, item.ItemID)
			}
		}
		for _, item := range original {
			if item.MaterialRarityWeight == 0 {
				originalOther = append(originalOther, item.ItemID)
			}
		}
		if len(gotOther) != len(originalOther) {
			t.Fatalf("seed %d nonmaterial/unlisted count changed: %v vs %v", seed, gotOther, originalOther)
		}
		for index := range gotOther {
			if gotOther[index] != originalOther[index] {
				t.Fatalf("seed %d nonmaterial/unlisted drop changed: %v vs %v", seed, gotOther, originalOther)
			}
		}
	}
	counts := make(map[uint32]int)
	for draw := uint32(0); draw < 4; draw++ {
		counts[candidates[selectAdventureListedMaterial(candidates, draw)].ItemID]++
	}
	if counts[30001] != 3 || counts[30006] != 1 {
		t.Fatalf("listed materials did not follow the 3:1 rarity ratio: %+v", counts)
	}
}

func selectOriginalAdventureNPCInventory(stage AdventureStageRule, group AdventureNPCDropGroup, itemSeed uint32) []AdventureNPCDropItem {
	candidates := append([]AdventureNPCDropItem(nil), group.NormalItems...)
	state := itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(group.BossID)*adventureDropNPCMix
	if state == 0 {
		state = adventureDropFallbackSeed
	}
	state = mixAdventureDropState(state)
	if state%100 >= uint32(group.DropChance) {
		return nil
	}
	selected := make([]AdventureNPCDropItem, 0, group.DropCount)
	for len(selected) < int(group.DropCount) && len(candidates) > 0 {
		var total uint32
		for _, candidate := range candidates {
			total += uint32(candidate.Weight)
		}
		state = mixAdventureDropState(state + uint32(len(selected)+1)*adventureDropNPCMix)
		draw := state % total
		index := 0
		for candidateIndex, candidate := range candidates {
			if draw < uint32(candidate.Weight) {
				index = candidateIndex
				break
			}
			draw -= uint32(candidate.Weight)
		}
		selected = append(selected, candidates[index])
		candidates = append(candidates[:index], candidates[index+1:]...)
	}
	return selected
}

func TestAdventureWallMaterialRarityKeepsUnlistedShare(t *testing.T) {
	candidates := []AdventureNPCDropItem{
		{ItemID: 30003, Kind: "material", MaterialRarityWeight: 2},
		{ItemID: 30006, Kind: "material", MaterialRarityWeight: 1},
		{ItemID: 30067, Kind: "material"},
	}
	if got := selectAdventureWallMaterial(candidates, 2, 0).ItemID; got != 30067 {
		t.Fatalf("unlisted wall material = %d, want 30067", got)
	}
	counts := make(map[uint32]int)
	for draw := uint32(0); draw < 3; draw++ {
		counts[selectAdventureWallMaterial(candidates, 0, draw).ItemID]++
	}
	if counts[30003] != 2 || counts[30006] != 1 {
		t.Fatalf("wall materials did not follow the 2:1 rarity ratio: %+v", counts)
	}
}

func TestSelectWallItemInventoryUsesOnlyConfiguredMaterials(t *testing.T) {
	stage := AdventureStageRule{
		MapID: 1649, WallDropRolls: 5, WallDropChance: 35,
		WallItems: []AdventureNPCDropItem{
			{ItemID: 30043, Quantity: 1, Kind: "material"},
			{ItemID: 30044, Quantity: 1, Kind: "material"},
			{ItemID: 30094, Quantity: 1, Kind: "material"},
			{ItemID: 20043, Quantity: 1, Kind: "consumable"},
		},
	}
	items, err := stage.SelectWallItemInventory(0x12345678)
	if err != nil {
		t.Fatal(err)
	}
	var total uint32
	for _, item := range items {
		if item.ItemID != 30043 && item.ItemID != 30044 && item.ItemID != 30094 {
			t.Fatalf("unexpected wall item %+v", item)
		}
		total += item.Quantity
	}
	if total > 5 {
		t.Fatalf("expanded wall item count = %d, want 0..5", total)
	}
}

func TestSelectWallItemInventoryReturnsIndependentCopy(t *testing.T) {
	stage := AdventureStageRule{
		MapID: 1, WallDropRolls: 1, WallDropChance: 100,
		WallItems: []AdventureNPCDropItem{{ItemID: 30043, Quantity: 1, Kind: "material"}},
	}
	first, err := stage.SelectWallItemInventory(1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := stage.SelectWallItemInventory(1)
	if err != nil {
		t.Fatal(err)
	}
	first[0].Quantity = 99
	if second[0].Quantity != 1 {
		t.Fatalf("second selection was mutated: %+v", second)
	}
}
