package mapdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWinterMaterialBonusCoversRequestedMaterialsWithoutChangingOriginalLoot(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	knownIDs := make(map[uint32]bool)
	for _, id := range rules.DropItemIDs() {
		knownIDs[id] = true
	}
	for _, mapID := range []uint32{1649, 1650} {
		stage, exists := rules.Stage(mapID)
		if !exists {
			t.Fatalf("Winter map %d missing", mapID)
		}
		for _, group := range stage.NPCDropGroups {
			original := group
			original.ExtraMaterialItems = stage.WallItems
			if group.DropPoolID == "route-12-boss" {
				if group.ExtraMaterialChance != 0 || len(group.ExtraMaterialItems) != 0 {
					t.Fatal("Winter Boss gained an ordinary material roll")
				}
				for seed := uint32(1); seed <= 20000; seed++ {
					if !reflect.DeepEqual(stage.SelectNPCDropInventory(group, seed), stage.SelectNPCDropInventory(original, seed)) {
						t.Fatalf("Boss card/food inventory changed for seed %d", seed)
					}
				}
				continue
			}
			if len(group.ExtraMaterialItems) != len(rules.MaterialRarityWeights) {
				t.Fatalf("map %d NPC %d material coverage = %d", mapID, group.BossID, len(group.ExtraMaterialItems))
			}
			counts := make(map[uint32]int)
			for seed := uint32(1); seed <= 20000; seed++ {
				got := stage.SelectNPCDropInventory(group, seed)
				if len(got) > 2 || !reflect.DeepEqual(nonMaterialBonusTestItems(got), nonMaterialBonusTestItems(stage.SelectNPCDropInventory(original, seed))) {
					t.Fatalf("map %d NPC %d seed %d changed original food/book selection or exceeded two slots: %+v", mapID, group.BossID, seed, got)
				}
				for _, item := range got {
					if item.Kind == "material" {
						counts[item.ItemID]++
					}
				}
			}
			for id := range rules.MaterialRarityWeights {
				if counts[id] == 0 || !knownIDs[id] {
					t.Fatalf("map %d NPC %d requested material %d absent from generated inventories or native validation", mapID, group.BossID, id)
				}
			}
			var tierCounts [4]int
			var tierItems [4]int
			for id, weight := range rules.MaterialRarityWeights {
				tierCounts[weight] += counts[id]
				tierItems[weight]++
			}
			unit := float64(tierCounts[1]) / float64(tierItems[1])
			for weight := 2; weight <= 3; weight++ {
				ratio := float64(tierCounts[weight]) / float64(tierItems[weight]) / unit
				if ratio < float64(weight)*0.85 || ratio > float64(weight)*1.15 {
					t.Fatalf("map %d NPC %d tier %d ratio = %.3f, want 3/2/1: %v", mapID, group.BossID, weight, ratio, counts)
				}
			}
		}
	}
	// The reference copy must describe the same bonus table as the executable
	// config; otherwise another team member could reintroduce the old pool.
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-drop-pools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reference struct {
		Pools []AdventureNPCDropPool `json:"npc_drop_pools"`
	}
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	var referenceItems, executionItems []AdventureNPCDropItem
	for _, pool := range reference.Pools {
		if pool.ID == "route-12-normal" {
			applyAdventureMaterialRarity(pool.MaterialBonusItems, rules.MaterialRarityWeights)
			referenceItems = pool.MaterialBonusItems
		}
	}
	for _, pool := range rules.NPCDropPools {
		if pool.ID == "route-12-normal" {
			executionItems = pool.MaterialBonusItems
		}
	}
	if len(referenceItems) == 0 || !reflect.DeepEqual(referenceItems, executionItems) {
		t.Fatal("Winter execution/reference material bonus tables differ")
	}
}

func TestAdventureMaterialBonusOverrideRejectsInvalidCandidatesAndNativeOverflow(t *testing.T) {
	encoded, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*AdventureRules, *AdventureNPCDropPool)
	}{
		{"legacy_schema", func(r *AdventureRules, _ *AdventureNPCDropPool) { r.SchemaVersion = 5 }},
		{"no_bonus_policy", func(r *AdventureRules, _ *AdventureNPCDropPool) { r.NormalNPCMaterialBonus = nil }},
		{"unlisted_material", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].ItemID = 30043 }},
		{"pet_in_bonus", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].Kind = "pet-card" }},
		{"zero_weight", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].Weight = 0 }},
		{"zero_item", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].ItemID = 0 }},
		{"zero_quantity", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].Quantity = 0 }},
		{"duplicate_item", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[1] = p.MaterialBonusItems[0] }},
		{"quantity_overflow", func(_ *AdventureRules, p *AdventureNPCDropPool) { p.MaterialBonusItems[0].Quantity = 40000 }},
		{"disabled_pool", func(_ *AdventureRules, p *AdventureNPCDropPool) {
			p.Enabled, p.DropCount, p.DropChance, p.NormalItems = false, 0, 0, nil
		}},
		{"eleven_native_slots", func(_ *AdventureRules, p *AdventureNPCDropPool) {
			for len(p.NormalItems) < 10 {
				p.NormalItems = append(p.NormalItems, AdventureNPCDropItem{ItemID: 26010 + uint32(len(p.NormalItems)), Quantity: 1, Weight: 1, Kind: "pet-food"})
			}
			p.DropCount = 10
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var config AdventureRules
			if err := json.Unmarshal(encoded, &config); err != nil {
				t.Fatal(err)
			}
			for index := range config.NPCDropPools {
				if config.NPCDropPools[index].ID == "route-12-normal" {
					test.mutate(&config, &config.NPCDropPools[index])
					break
				}
			}
			data, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rules.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadAdventureRules(path); err == nil {
				t.Fatal("invalid material bonus override was accepted")
			}
		})
	}
}

func TestAdventureMaterialRestrictionKeepsOnlyRequestedIDsAndOriginalNonMaterialRolls(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !rules.RestrictMaterialsToRarityList || len(rules.MaterialRarityWeights) != 21 {
		t.Fatal("the 21-item material restriction is disabled or changed")
	}
	for _, pool := range rules.NPCDropPools {
		for _, items := range [][]AdventureNPCDropItem{pool.NormalItems, pool.MaterialBonusItems} {
			for _, item := range items {
				if item.Kind == "material" && rules.MaterialRarityWeights[item.ItemID] == 0 {
					t.Fatalf("NPC pool %s still drops unlisted material %d", pool.ID, item.ItemID)
				}
			}
		}
	}
	for _, pool := range rules.WallDropPools {
		for _, item := range pool.Items {
			if rules.MaterialRarityWeights[item.ItemID] == 0 {
				t.Fatalf("wall pool %s still drops unlisted material %d", pool.ID, item.ItemID)
			}
		}
	}
	// Restore the replaced material identities from the audited pre-change
	// configuration while keeping their original weighted slots. Compare the
	// actual seeded food/book/card/consumable output, including Boss rounds.
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "qa", "adventure-material-replacements-20261002.json"))
	if err != nil {
		t.Fatal(err)
	}
	var audit struct {
		Replacements []struct {
			PoolID         string `json:"pool_id"`
			Table          string `json:"table"`
			OriginalID     uint32 `json:"original_id"`
			OriginalName   string `json:"original_name"`
			ReplacementID  uint32 `json:"replacement_id"`
			OriginalWeight uint16 `json:"original_weight"`
		} `json:"replacements"`
	}
	if err := json.Unmarshal(data, &audit); err != nil {
		t.Fatal(err)
	}
	var checked int
	for _, stage := range rules.Maps {
		for _, group := range stage.NPCDropGroups {
			original := group
			original.NormalItems = append([]AdventureNPCDropItem(nil), group.NormalItems...)
			changed := false
			for index, item := range original.NormalItems {
				for _, entry := range audit.Replacements {
					if entry.Table == "normal_items" && entry.PoolID == group.DropPoolID && entry.ReplacementID == item.ItemID {
						if item.Weight != entry.OriginalWeight {
							t.Fatalf("pool %s material slot weight changed", group.DropPoolID)
						}
						item.ItemID, item.Name = entry.OriginalID, entry.OriginalName
						item.MaterialRarityWeight = rules.MaterialRarityWeights[item.ItemID]
						original.NormalItems[index] = item
						changed = true
						break
					}
				}
			}
			if !changed {
				continue
			}
			checked++
			for seed := uint32(1); seed <= 10000; seed++ {
				before := nonMaterialBonusTestItems(stage.SelectNPCDropInventory(original, seed))
				after := nonMaterialBonusTestItems(stage.SelectNPCDropInventory(group, seed))
				if !reflect.DeepEqual(before, after) {
					t.Fatalf("map %d NPC %d seed %d changed non-material/pet output: %+v -> %+v", stage.MapID, group.BossID, seed, before, after)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("material substitutions were not compared with the pre-change pools")
	}
	// All three entry points reject an off-list material, so a later config
	// regeneration cannot silently restore unwanted materials.
	for _, poolKind := range []string{"normal", "bonus", "wall"} {
		t.Run(poolKind, func(t *testing.T) {
			encoded, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
			if err != nil {
				t.Fatal(err)
			}
			var config AdventureRules
			if err := json.Unmarshal(encoded, &config); err != nil {
				t.Fatal(err)
			}
			switch poolKind {
			case "normal":
				config.NPCDropPools[0].NormalItems[0].ItemID = 30043
			case "wall":
				config.WallDropPools[0].Items[0].ItemID = 30043
			case "bonus":
				for index := range config.NPCDropPools {
					if config.NPCDropPools[index].ID == "route-12-normal" {
						config.NPCDropPools[index].MaterialBonusItems[0].ItemID = 30043
					}
				}
			}
			encoded, err = json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rules.json")
			if err := os.WriteFile(path, encoded, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadAdventureRules(path); err == nil {
				t.Fatal("unlisted material was accepted")
			}
		})
	}
}

func nonMaterialBonusTestItems(items []AdventureNPCDropItem) []AdventureNPCDropItem {
	var result []AdventureNPCDropItem
	for _, item := range items {
		if item.Kind != "material" {
			result = append(result, item)
		}
	}
	return result
}
