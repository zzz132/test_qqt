package mapdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/petplan"
)

func TestAdventureRulesResolveSharedDropPool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules.json")
	data := []byte(`{
  "schema_version": 5,
  "reference_policy": "test",
  "source_files": ["testdata"],
  "material_rarity_weights": {"30044": 2},
  "npc_drop_pools": [{"id":"materials","enabled":true,"max_drop_count":1,"drop_chance_percent":38,"confidence":"test","normal_items":[{"item_id":30044,"quantity":1,"drop_time":0,"weight":1,"kind":"material"}]}],
  "wall_drop_pools": [{"id":"walls","rolls":5,"drop_chance_percent":35,"confidence":"test","items":[{"item_id":30044,"quantity":1,"drop_time":0,"weight":1,"kind":"material"}]}],
  "maps": [{"map_id":1649,"expected_npc_deaths":2,"wall_drop_pool":"walls","npc_drop_groups":[{"boss_id":30101,"boss_count":2,"combat_profiles":[{"count":2,"health":300,"damage":10,"defense":50,"speed":3,"is_boss":false}],"drop_pool":"materials"}]}]
}`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	rules, err := LoadAdventureRules(path)
	if err != nil {
		t.Fatal(err)
	}
	stage, ok := rules.Stage(1649)
	if !ok || len(stage.NPCDropGroups) != 1 || len(stage.NPCDropGroups[0].NormalItems) != 1 {
		t.Fatalf("resolved stage = %+v, found=%v", stage, ok)
	}
	if stage.NPCDropGroups[0].NormalItems[0].ItemID != 30044 {
		t.Fatalf("resolved drop items = %+v", stage.NPCDropGroups[0].NormalItems)
	}
	if stage.NPCDropGroups[0].NormalItems[0].MaterialRarityWeight != 2 || stage.WallItems[0].MaterialRarityWeight != 2 {
		t.Fatalf("material rarity did not reach both NPC and wall drops: %+v / %+v", stage.NPCDropGroups[0].NormalItems, stage.WallItems)
	}
	if stage.WallDropRolls != 5 || stage.WallDropChance != 35 || len(stage.WallItems) != 1 || stage.WallItems[0].ItemID != 30044 {
		t.Fatalf("resolved wall drop pool = %d/%d/%+v", stage.WallDropRolls, stage.WallDropChance, stage.WallItems)
	}
}

func TestAdventureNPCGroupCourageUsesWeightedMeanForSharedID(t *testing.T) {
	group := AdventureNPCDropGroup{BossCount: 3, CombatProfiles: []AdventureNPCCombatProfile{
		{Count: 2, AdventureNPCCombat: AdventureNPCCombat{Health: 300, Damage: 10, Defense: 50, Speed: 3}},
		{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 300, Damage: 10, Defense: 100, Speed: 3}},
	}}
	if got := group.Courage(); got != 13 {
		t.Fatalf("weighted group courage = %d, want round((12*2+16)/3) = 13", got)
	}
}

func TestAdventureNPCCombatCourageFormula(t *testing.T) {
	ordinary := AdventureNPCCombat{Health: 300, Damage: 10, Defense: 50, Speed: 3}
	if got := ordinary.Courage(); got != 12 {
		t.Fatalf("ordinary courage = %d, want round(log2(300)*log2(10)*1.5*0.3) = 12", got)
	}
	boss := ordinary
	boss.IsBoss = true
	if got := boss.Courage(); got != 37 {
		t.Fatalf("Boss courage = %d, want round(12.302*3) = 37", got)
	}
	for _, harmless := range []AdventureNPCCombat{
		{Health: 300, Damage: 0, Speed: 3},
		{Health: 300, Damage: 1, Speed: 3},
		{Health: 300, Damage: 10, Speed: 0},
	} {
		if got := harmless.Courage(); got != 0 {
			t.Fatalf("boundary combat %+v courage = %d, want 0", harmless, got)
		}
	}
}

func TestAdventureMaterialBonusUsesCombatStrengthAndExcludesBosses(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[byte]bool)
	var materialFallbacks int
	bonusOverrides := make(map[string][]AdventureNPCDropItem)
	for _, pool := range rules.NPCDropPools {
		bonusOverrides[pool.ID] = pool.MaterialBonusItems
	}
	for _, stage := range rules.Maps {
		for _, group := range stage.NPCDropGroups {
			boss := false
			for _, profile := range group.CombatProfiles {
				boss = boss || profile.IsBoss
			}
			want := byte(25)
			if group.Courage() >= 300 {
				want = 55
			} else if group.Courage() >= 100 {
				want = 40
			}
			if boss {
				want = 0
			}
			want = scaleAdventureDropChance(want, stage.DropRateMultiplier)
			if group.ExtraMaterialChance != want {
				t.Fatalf("map %d NPC %d strength %d bonus %d, want %d", stage.MapID, group.BossID, group.Courage(), group.ExtraMaterialChance, want)
			}
			seen[want] = true
			if want != 0 {
				var originalMaterials int
				for _, item := range group.NormalItems {
					if item.Kind == "material" {
						originalMaterials++
					}
				}
				if len(group.ExtraMaterialItems) == 0 {
					t.Fatalf("map %d NPC %d still has no materials", stage.MapID, group.BossID)
				}
				for _, item := range group.ExtraMaterialItems {
					if item.Kind != "material" {
						t.Fatalf("pet loot entered the bonus roll: %+v", item)
					}
				}
				if originalMaterials == 0 {
					expected := bonusOverrides[group.DropPoolID]
					if len(expected) == 0 {
						materialFallbacks++
						expected = stage.WallItems
					}
					if !reflect.DeepEqual(group.ExtraMaterialItems, expected) {
						t.Fatalf("map %d NPC %d gained unrelated materials", stage.MapID, group.BossID)
					}
				}
			}
		}
	}
	for _, chance := range []byte{0, 25, 40, 55} {
		if !seen[chance] {
			t.Fatalf("no coverage for bonus chance %d", chance)
		}
	}
	if materialFallbacks == 0 {
		t.Fatal("ordinary monsters without original materials were not covered")
	}
	policy := rules.NormalNPCMaterialBonus
	// Each attribute can change the tier; a shared NPC type uses its
	// count-weighted combat profile rather than treating it as one weak NPC.
	weak := AdventureNPCDropGroup{BossCount: 1, CombatProfiles: []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 1024, Damage: 1024, Speed: 1}}}}
	strong := weak
	strong.CombatProfiles = []AdventureNPCCombatProfile{{Count: 1, AdventureNPCCombat: AdventureNPCCombat{Health: 1024, Damage: 1024, Defense: 300, Speed: 10}}}
	if weak.materialBonusChance(policy) != 25 || strong.materialBonusChance(policy) != 55 {
		t.Fatal("combat attributes did not affect the tier")
	}
	if weak.materialBonusChance(nil) != 0 {
		t.Fatal("legacy config enabled the bonus")
	}
}

func TestAdventureMaterialBonusRejectsInvalidPolicyAndQuantityOverflow(t *testing.T) {
	encoded, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*AdventureRules)
	}{
		{"reversed strength", func(r *AdventureRules) { r.NormalNPCMaterialBonus.HighStrengthMin = 100 }},
		{"chance above 100", func(r *AdventureRules) { r.NormalNPCMaterialBonus.HighChance = 101 }},
		{"reversed chance", func(r *AdventureRules) { r.NormalNPCMaterialBonus.LowChance = 90 }},
		{"material overflow", func(r *AdventureRules) { r.NPCDropPools[0].NormalItems[0].Quantity = 40000 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			var rules AdventureRules
			if err := json.Unmarshal(encoded, &rules); err != nil {
				t.Fatal(err)
			}
			test.mutate(&rules)
			data, err := json.Marshal(rules)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "rules.json")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = LoadAdventureRules(path); err == nil {
				t.Fatal("invalid material bonus accepted")
			}
		})
	}
}

func TestProjectAdventureRulesCoverInstalledBattlefields(t *testing.T) {
	path := filepath.Join("..", "..", "..", "configs", "adventure-rules.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("project adventure rules are not present")
	}
	rules, err := LoadAdventureRules(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.Maps) != 54 {
		t.Fatalf("generated adventure stage count = %d, want 49 original + 5 Lost Forest", len(rules.Maps))
	}
	if len(rules.NPCDropPools) != 26 || len(rules.WallDropPools) != 13 {
		t.Fatalf("generated adventure pool counts = %d/%d, want 26/13", len(rules.NPCDropPools), len(rules.WallDropPools))
	}
	for _, pool := range rules.NPCDropPools {
		if !pool.Enabled {
			t.Fatalf("project drop pool %q must provide an explicit or local-fallback policy", pool.ID)
		}
		if pool.DropCount == 0 || pool.DropCount > 3 || pool.DropChance == 0 || len(pool.NormalItems) == 0 {
			t.Fatalf("enabled drop pool %q candidates/count/chance = %d/%d/%d", pool.ID, len(pool.NormalItems), pool.DropCount, pool.DropChance)
		}
		for _, item := range pool.NormalItems {
			if item.Weight == 0 {
				t.Fatalf("drop pool %q has zero-weight item %+v", pool.ID, item)
			}
		}
	}
	for _, pool := range rules.WallDropPools {
		wantItems := 3
		if pool.ID == "route-1-wall" {
			wantItems = 6
		}
		if pool.ID == "route-13-wall" {
			wantItems = 21
		}
		if pool.Rolls != 5 || pool.DropChance != 35 || len(pool.Items) != wantItems {
			t.Fatalf("wall pool %q rolls/chance/items = %d/%d/%d, want 5/35/%d", pool.ID, pool.Rolls, pool.DropChance, len(pool.Items), wantItems)
		}
	}
	var instances uint32
	for _, stage := range rules.Maps {
		instances += stage.ExpectedNPCDeaths
		wantItems := 3
		if stage.WallDropPoolID == "route-1-wall" {
			wantItems = 6
		}
		if stage.WallDropPoolID == "route-13-wall" {
			wantItems = 21
		}
		wantChance := scaleAdventureDropChance(35, stage.DropRateMultiplier)
		if stage.WallDropRolls != 5 || stage.WallDropChance != wantChance || len(stage.WallItems) != wantItems {
			t.Fatalf("map %d wall pool = %d/%d/%d, want 5/%d/%d", stage.MapID, stage.WallDropRolls, stage.WallDropChance, len(stage.WallItems), wantChance, wantItems)
		}
		for _, group := range stage.NPCDropGroups {
			if len(group.NormalItems) == 0 || group.DropCount == 0 || group.DropCount > 3 || group.DropChance == 0 {
				t.Fatalf("map %d NPC %d resolved candidates/count/chance = %d/%d/%d", stage.MapID, group.BossID, len(group.NormalItems), group.DropCount, group.DropChance)
			}
		}
	}
	if instances != 518 {
		t.Fatalf("generated adventure NPC instance count = %d, want 467 original + 51 Lost Forest", instances)
	}
	forestIDs := make(map[uint16]bool)
	for index, count := range []uint32{12, 9, 11, 11, 8} {
		stage, ok := rules.Stage(uint32(1800 + index))
		if !ok || stage.ExpectedNPCDeaths != count || stage.WallDropPoolID != "route-13-wall" {
			t.Fatalf("Lost Forest stage %d count/pool mismatch", 1800+index)
		}
		for _, group := range stage.NPCDropGroups {
			if group.BossID < 31001 || group.BossID > 31051 || group.BossCount != 1 || forestIDs[group.BossID] {
				t.Fatalf("Lost Forest NPC identity collides: %+v", group)
			}
			forestIDs[group.BossID] = true
		}
	}
	if len(forestIDs) != 51 {
		t.Fatalf("Lost Forest has %d unique NPCs", len(forestIDs))
	}
}

func TestProjectAdventureMaterialRarityCoverage(t *testing.T) {
	path := filepath.Join("..", "..", "..", "configs", "adventure-rules.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("project adventure rules are not present")
	}
	rules, err := LoadAdventureRules(path)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint32]uint16{
		30001: 3, 30002: 3, 30003: 2, 30004: 2, 30006: 1,
		30007: 2, 30008: 3, 30009: 3, 30013: 3, 30014: 3,
		30031: 3, 30045: 1, 30051: 3, 30056: 3, 30057: 2,
		30058: 1, 30071: 2, 30082: 1, 30091: 3, 30093: 3, 30094: 3,
	}
	if len(rules.MaterialRarityWeights) != len(want) {
		t.Fatalf("material rarity item count = %d, want %d", len(rules.MaterialRarityWeights), len(want))
	}
	seen := make(map[uint32]bool)
	check := func(item AdventureNPCDropItem) {
		expected := uint16(0)
		if item.Kind == "material" {
			expected = want[item.ItemID]
			if expected != 0 {
				seen[item.ItemID] = true
			}
		}
		if item.MaterialRarityWeight != expected {
			t.Errorf("item %d rarity = %d, want %d", item.ItemID, item.MaterialRarityWeight, expected)
		}
	}
	for _, pool := range rules.NPCDropPools {
		for _, item := range pool.NormalItems {
			check(item)
		}
		for _, item := range pool.MaterialBonusItems {
			check(item)
		}
	}
	for _, pool := range rules.WallDropPools {
		for _, item := range pool.Items {
			check(item)
		}
	}
	for itemID, weight := range want {
		if rules.MaterialRarityWeights[itemID] != weight || !seen[itemID] {
			t.Errorf("material %d weight=%d present=%v, want weight=%d and present", itemID, rules.MaterialRarityWeights[itemID], seen[itemID], weight)
		}
	}
}

func TestProjectAdventureBossPetCardPlan(t *testing.T) {
	for cardItemID, petTypeID := range map[uint16]uint32{28032: 25021, 28052: 25904, 28054: 25044, 28057: 25057} {
		pet, exists := petplan.ByCardItem(cardItemID)
		if !exists || pet.PetTypeID != petTypeID {
			t.Fatalf("planned card %d maps to pet type %d, want %d", cardItemID, pet.PetTypeID, petTypeID)
		}
	}
	want := map[string]map[uint32]uint16{
		"route-1-boss":  {28002: 6, 28014: 3},
		"route-2-boss":  {28004: 6, 28015: 3, 28009: 3},
		"route-3-boss":  {28005: 4, 28006: 3, 28015: 3, 28032: 2},
		"route-4-boss":  {28019: 2, 28023: 1},
		"route-6-boss":  {28008: 5, 28013: 4, 28054: 1},
		"route-7-boss":  {28031: 10, 28052: 3},
		"route-9-boss":  {28001: 4, 28004: 4, 28009: 3, 28013: 2, 28057: 1},
		"route-10-boss": {28001: 4, 28004: 4, 28009: 3, 28013: 2, 28057: 1},
		"route-11-boss": {28001: 4, 28004: 4, 28009: 3, 28013: 2, 28057: 1},
		"route-12-boss": {28001: 4, 28004: 4, 28009: 3, 28013: 2, 28057: 1},
	}
	root := filepath.Join("..", "..", "..", "configs")
	for _, name := range []string{"adventure-rules.json", "adventure-drop-pools.json"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(root, name))
			if os.IsNotExist(err) {
				t.Skip("project adventure rules are not present")
			}
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				NPCDropPools []AdventureNPCDropPool `json:"npc_drop_pools"`
			}
			if err := json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}
			seen := make(map[string]bool, len(want))
			for _, pool := range config.NPCDropPools {
				expected, included := want[pool.ID]
				if !included {
					continue
				}
				seen[pool.ID] = true
				got := make(map[uint32]uint16)
				for _, item := range pool.NormalItems {
					if item.Kind == "pet-card" {
						got[item.ItemID] = item.Weight
					}
				}
				if !reflect.DeepEqual(got, expected) {
					t.Errorf("pool %s pet weights = %v, want %v", pool.ID, got, expected)
				}
				wantChance := byte(95)
				if pool.ID == "route-7-boss" {
					wantChance = 90
				}
				if pool.DropCount != 3 || pool.DropChance != wantChance {
					t.Errorf("pool %s chance/count = %d/%d", pool.ID, pool.DropChance, pool.DropCount)
				}
				if pool.ID == "route-4-boss" {
					// The original 1:0.5 dragon plan becomes 2:1. Scale all
					// other candidates too, or the total pet chance doubles.
					nonPet := map[uint32]uint16{30071: 100, 30045: 100, 30057: 60, 30058: 50, 24052: 10, 24042: 10, 24056: 8, 24057: 8}
					for _, item := range pool.NormalItems {
						if item.Kind != "pet-card" && nonPet[item.ItemID] != item.Weight {
							t.Errorf("black-dragon item %d weight = %d, want %d", item.ItemID, item.Weight, nonPet[item.ItemID])
						}
					}
				}
				if pool.ID == "route-7-boss" {
					// The requested 1:0.3 deer/dolphin ratio is 10:3 in the
					// integer-only config. Scale the rest of the pool as well.
					nonPet := map[uint32]uint16{26002: 500, 26003: 400, 26004: 200, 27001: 80, 27011: 80}
					for _, item := range pool.NormalItems {
						if item.Kind != "pet-card" && nonPet[item.ItemID] != item.Weight {
							t.Errorf("mystery-floor item %d weight = %d, want %d", item.ItemID, item.Weight, nonPet[item.ItemID])
						}
					}
				}
			}
			if len(seen) != len(want) {
				t.Errorf("found %d planned Boss pools, want %d", len(seen), len(want))
			}
		})
	}
}
