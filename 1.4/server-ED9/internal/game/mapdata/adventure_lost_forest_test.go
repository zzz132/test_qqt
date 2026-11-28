package mapdata

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func loadLostForestRules(t *testing.T) *AdventureRules {
	t.Helper()
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestLostForestMaterialPoolsAndPetTargets(t *testing.T) {
	rules := loadLostForestRules(t)
	targets := map[uint32]map[uint16]AdventurePetDrop{
		1802: {31020: {ItemID: 28049, ChancePercent: 2}},
		1803: {31031: {ItemID: 28026, ChancePercent: 2}},
		1804: {31036: {ItemID: 28051, ChancePercent: 2}, 31039: {ItemID: 28052, ChancePercent: 10}},
	}
	checkMaterials := func(items []AdventureNPCDropItem) {
		t.Helper()
		if len(items) != 21 {
			t.Fatalf("material candidates = %d, want all 21 approved materials", len(items))
		}
		seen := make(map[uint32]bool)
		for _, item := range items {
			weight := rules.MaterialRarityWeights[item.ItemID]
			if item.Kind != "material" || weight == 0 || item.Weight != weight ||
				item.MaterialRarityWeight != weight || item.Quantity != 1 || seen[item.ItemID] {
				t.Fatalf("invalid Lost Forest material: %+v", item)
			}
			seen[item.ItemID] = true
		}
	}
	petCount := 0
	for _, stage := range rules.Maps {
		lostForest := stage.MapID >= 1800 && stage.MapID <= 1804
		if lostForest {
			if stage.DropRateMultiplier != 3 || stage.WallDropChance != 100 || stage.WallDropRolls != 5 {
				t.Fatalf("map %d triple-drop policy = %+v", stage.MapID, stage)
			}
			checkMaterials(stage.WallItems)
		} else if stage.DropRateMultiplier != 0 {
			t.Fatalf("unrelated map %d was multiplied", stage.MapID)
		}
		for _, group := range stage.NPCDropGroups {
			if lostForest {
				checkMaterials(group.NormalItems)
				if group.DropChance != 100 {
					t.Fatalf("map %d NPC %d did not receive the capped triple chance", stage.MapID, group.BossID)
				}
				boss := group.CombatProfiles[0].IsBoss
				if boss && (group.DropPoolID != "route-13-boss" || group.DropCount != 3 || group.ExtraMaterialChance != 0) {
					t.Fatalf("Boss material policy: %+v", group)
				}
				if !boss {
					checkMaterials(group.ExtraMaterialItems)
					if group.DropPoolID != "route-13-normal" || group.DropCount != 1 ||
						(group.ExtraMaterialChance != 75 && group.ExtraMaterialChance != 100) {
						t.Fatalf("ordinary NPC material policy: %+v", group)
					}
				}
			}
			want, hasPet := targets[stage.MapID][group.BossID]
			if !hasPet {
				if group.PetDrop != nil && lostForest {
					t.Fatalf("unrequested pet policy on map %d NPC %d", stage.MapID, group.BossID)
				}
				continue
			}
			if group.PetDrop == nil || group.PetDrop.ItemID != want.ItemID || group.PetDrop.ChancePercent != want.ChancePercent {
				t.Fatalf("map %d NPC %d pet policy = %+v, want %+v", stage.MapID, group.BossID, group.PetDrop, want)
			}
			petCount++
		}
	}
	if petCount != 4 {
		t.Fatalf("pet targets = %d, want 4", petCount)
	}
	var reference struct {
		NPCDropPools  []AdventureNPCDropPool  `json:"npc_drop_pools"`
		WallDropPools []AdventureWallDropPool `json:"wall_drop_pools"`
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-drop-pools.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	for _, pool := range reference.NPCDropPools {
		if !strings.HasPrefix(pool.ID, "route-13-") {
			continue
		}
		applyAdventureMaterialRarity(pool.NormalItems, rules.MaterialRarityWeights)
		for _, actual := range rules.NPCDropPools {
			if actual.ID == pool.ID && !reflect.DeepEqual(actual, pool) {
				t.Fatalf("reference and executable NPC pool %q differ", pool.ID)
			}
		}
	}
	for _, pool := range reference.WallDropPools {
		if pool.ID != "route-13-wall" {
			continue
		}
		applyAdventureMaterialRarity(pool.Items, rules.MaterialRarityWeights)
		for _, actual := range rules.WallDropPools {
			if actual.ID == pool.ID && !reflect.DeepEqual(actual, pool) {
				t.Fatal("reference and executable Lost Forest wall pools differ")
			}
		}
	}
}

func TestLostForestAbsolutePetRatesAndBoundedInventories(t *testing.T) {
	rules := loadLostForestRules(t)
	const samples = uint32(100000)
	for _, stage := range rules.Maps {
		if stage.MapID < 1800 || stage.MapID > 1804 {
			continue
		}
		for _, group := range stage.NPCDropGroups {
			if group.PetDrop == nil {
				continue
			}
			t.Run(fmt.Sprintf("map%d-NPC%d", stage.MapID, group.BossID), func(t *testing.T) {
				before := append([]AdventureNPCDropItem(nil), group.NormalItems...)
				var cards uint32
				for seed := uint32(0); seed < samples; seed++ {
					items := stage.SelectNPCDropInventory(group, seed)
					if len(items) == 0 || len(items) > 3 {
						t.Fatalf("seed %d native inventory size = %d", seed, len(items))
					}
					if items[0].ItemID == group.PetDrop.ItemID {
						if len(items) != 1 || items[0].Quantity != 1 || items[0].DropTime != 0 {
							t.Fatalf("seed %d pet card could be diluted or duplicated: %+v", seed, items)
						}
						cards++
					} else {
						if len(items) != 3 {
							t.Fatalf("failed pet roll lost the Boss material inventory: %+v", items)
						}
						for _, item := range items {
							if item.Kind != "material" || rules.MaterialRarityWeights[item.ItemID] == 0 {
								t.Fatalf("seed %d produced an unapproved material: %+v", seed, item)
							}
						}
					}
					if seed%997 == 0 && !reflect.DeepEqual(items, stage.SelectNPCDropInventory(group, seed)) {
						t.Fatalf("peer inventory differs at seed %d", seed)
					}
				}
				rate := 100 * float64(cards) / float64(samples)
				if math.Abs(rate-float64(group.PetDrop.ChancePercent)) > 0.3 {
					t.Fatalf("pet rate %.3f%%, want %d%% (not tripled)", rate, group.PetDrop.ChancePercent)
				}
				t.Logf("%d seeds: %d cards, %.3f%%", samples, cards, rate)
				if !reflect.DeepEqual(before, group.NormalItems) {
					t.Fatal("shared pool mutated during selection")
				}
			})
		}
	}
}

func adventureDropPolicyFixture() AdventureRules {
	return AdventureRules{
		SchemaVersion: 7, ReferencePolicy: "test", SourceFiles: []string{"testdata"},
		NPCDropPools: []AdventureNPCDropPool{{ID: "materials", Enabled: true, DropCount: 1, DropChance: 38, Confidence: "test",
			NormalItems: []AdventureNPCDropItem{{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"}}}},
		WallDropPools: []AdventureWallDropPool{{ID: "walls", Rolls: 5, DropChance: 35, Confidence: "test",
			Items: []AdventureNPCDropItem{{ItemID: 30001, Quantity: 1, Weight: 1, Kind: "material"}}}},
		Maps: []AdventureStageRule{{MapID: 1802, ExpectedNPCDeaths: 1, DropRateMultiplier: 3, WallDropPoolID: "walls",
			NPCDropGroups: []AdventureNPCDropGroup{{BossID: 31020, BossCount: 1, DropPoolID: "materials",
				PetDrop:        &AdventurePetDrop{ItemID: 28049, ChancePercent: 3},
				CombatProfiles: []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 20000, Damage: 500, Speed: 3, IsBoss: true}}}}}}},
	}
}

func TestAdventureDropPolicyValidationAndLegacyCompatibility(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*AdventureRules)
		want   string
	}{
		{"schema 7", func(r *AdventureRules) {}, ""},
		{"legacy 5", func(r *AdventureRules) {
			r.SchemaVersion = 5
			r.Maps[0].DropRateMultiplier = 0
			r.Maps[0].NPCDropGroups[0].PetDrop = nil
		}, ""},
		{"legacy 6", func(r *AdventureRules) {
			r.SchemaVersion = 6
			r.Maps[0].DropRateMultiplier = 0
			r.Maps[0].NPCDropGroups[0].PetDrop = nil
		}, ""},
		{"legacy multiplier", func(r *AdventureRules) { r.SchemaVersion = 6 }, "drop_rate_multiplier requires schema 7"},
		{"legacy pet", func(r *AdventureRules) { r.SchemaVersion = 6; r.Maps[0].DropRateMultiplier = 0 }, "pet_drop requires schema 7"},
		{"non-card", func(r *AdventureRules) { r.Maps[0].NPCDropGroups[0].PetDrop.ItemID = 2284 }, "known card"},
		{"zero chance", func(r *AdventureRules) { r.Maps[0].NPCDropGroups[0].PetDrop.ChancePercent = 0 }, "within 1..100"},
		{"excess chance", func(r *AdventureRules) { r.Maps[0].NPCDropGroups[0].PetDrop.ChancePercent = 101 }, "within 1..100"},
		{"ordinary NPC", func(r *AdventureRules) { r.Maps[0].NPCDropGroups[0].CombatProfiles[0].IsBoss = false }, "requires a Boss"},
		{"21 candidates", func(r *AdventureRules) {
			for i := uint32(2); i <= 21; i++ {
				r.NPCDropPools[0].NormalItems = append(r.NPCDropPools[0].NormalItems, AdventureNPCDropItem{ItemID: 30000 + i, Quantity: 1, Weight: 1, Kind: "material"})
			}
			r.NPCDropPools[0].DropCount = 10
		}, ""},
		{"11 native items", func(r *AdventureRules) {
			for i := uint32(2); i <= 21; i++ {
				r.NPCDropPools[0].NormalItems = append(r.NPCDropPools[0].NormalItems, AdventureNPCDropItem{ItemID: 30000 + i, Quantity: 1, Weight: 1, Kind: "material"})
			}
			r.NPCDropPools[0].DropCount = 11
		}, "outside 1..10"},
		{"bonus eleventh slot", func(r *AdventureRules) {
			for i := uint32(2); i <= 21; i++ {
				r.NPCDropPools[0].NormalItems = append(r.NPCDropPools[0].NormalItems, AdventureNPCDropItem{ItemID: 30000 + i, Quantity: 1, Weight: 1, Kind: "material"})
			}
			r.NPCDropPools[0].DropCount = 10
			r.Maps[0].NPCDropGroups[0].PetDrop = nil
			r.Maps[0].NPCDropGroups[0].CombatProfiles[0].IsBoss = false
			r.NormalNPCMaterialBonus = &AdventureMaterialBonusPolicy{MediumStrengthMin: 100, HighStrengthMin: 200, LowChance: 25, MediumChance: 40, HighChance: 55}
		}, "native item limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw := adventureDropPolicyFixture()
			test.mutate(&raw)
			data, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rules.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			rules, err := LoadAdventureRules(path)
			if test.want != "" {
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf("load error = %v, want %q", err, test.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			stage, _ := rules.Stage(1802)
			group := stage.NPCDropGroups[0]
			wantNPCChance, wantWallChance := byte(100), byte(100)
			if raw.Maps[0].DropRateMultiplier == 0 {
				wantNPCChance, wantWallChance = 38, 35
			}
			if group.DropChance != wantNPCChance || stage.WallDropChance != wantWallChance {
				t.Fatalf("resolved chance = %d/%d, want %d/%d", group.DropChance, stage.WallDropChance, wantNPCChance, wantWallChance)
			}
			for seed := uint32(0); seed < 1000; seed++ {
				if items := stage.SelectNPCDropInventory(group, seed); len(items) > 10 {
					t.Fatalf("native overflow: %d items", len(items))
				}
			}
		})
	}
}
