package mapdata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The two files are independently loaded by the production rules loader.
// No replacement PRNG or drop implementation is used by this regression.
func TestFormalForestPetReductionKeepsUnrelatedDrops(t *testing.T) {
	beforePath := os.Getenv("QQT_PET_ADJUSTMENT_BASE_RULES")
	if beforePath == "" {
		// Normal repository tests need no external audit directory. Reconstruct
		// only the three reviewed old coefficients and use the same loader.
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatal(err)
		}
		originalRates := map[uint32]float64{28049: 3, 28026: 3, 28051: 5}
		for _, stageValue := range raw["maps"].([]any) {
			stage := stageValue.(map[string]any)
			if id := stage["map_id"].(float64); id < 1800 || id > 1804 {
				continue
			}
			for _, groupValue := range stage["npc_drop_groups"].([]any) {
				group := groupValue.(map[string]any)
				if pet, ok := group["pet_drop"].(map[string]any); ok {
					if chance, ok := originalRates[uint32(pet["item_id"].(float64))]; ok {
						pet["chance_percent"] = chance
					}
				}
			}
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		beforePath = filepath.Join(t.TempDir(), "original-forest-rates.json")
		if err := os.WriteFile(beforePath, encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, err := LoadAdventureRules(beforePath)
	if err != nil {
		t.Fatal(err)
	}
	after := loadLostForestRules(t)
	targets := map[uint16]byte{31020: 2, 31031: 2, 31036: 2, 31039: 10}
	for _, stage := range after.Maps {
		oldStage, ok := before.Stage(stage.MapID)
		if !ok {
			t.Fatalf("missing baseline stage %d", stage.MapID)
		}
		if stage.MapID < 1800 || stage.MapID > 1804 {
			if !reflect.DeepEqual(stage, oldStage) {
				t.Fatalf("unrelated stage %d changed", stage.MapID)
			}
			continue
		}
		for index, group := range stage.NPCDropGroups {
			old := oldStage.NPCDropGroups[index]
			want, targeted := targets[group.BossID]
			if !targeted {
				if !reflect.DeepEqual(group, old) {
					t.Fatalf("unrelated NPC %d changed", group.BossID)
				}
				continue
			}
			t.Run(fmt.Sprintf("map%d-NPC%d", stage.MapID, group.BossID), func(t *testing.T) {
				if group.PetDrop == nil || old.PetDrop == nil || group.PetDrop.ChancePercent != want {
					t.Fatalf("wrong exact target %+v", group.PetDrop)
				}
				fallback := group
				fallback.PetDrop = nil
				var hits, removed uint32
				for seed := uint32(0); seed < 20000; seed++ {
					got := stage.SelectNPCDropInventory(group, seed)
					previous := oldStage.SelectNPCDropInventory(old, seed)
					hit := len(got) == 1 && got[0].ItemID == group.PetDrop.ItemID
					oldHit := len(previous) == 1 && previous[0].ItemID == old.PetDrop.ItemID
					if group.BossID == 31039 && !reflect.DeepEqual(previous, got) {
						t.Fatalf("Dolphin changed at seed %d", seed)
					}
					if hit {
						hits++
						if !oldHit || got[0].Quantity != 1 {
							t.Fatalf("new or inflated pet roll at %d: %+v", seed, got)
						}
					} else {
						if !reflect.DeepEqual(got, stage.SelectNPCDropInventory(fallback, seed)) {
							t.Fatalf("failed pet roll changed material fallback at %d", seed)
						}
						if oldHit {
							removed++
						} else if !reflect.DeepEqual(previous, got) {
							t.Fatalf("unchanged pet decision changed items at %d", seed)
						}
					}
					boosted := stage.WithDropQuantityBonuses(0, true)
					ordinary := boosted.SelectNPCDropInventory(group, seed)
					if hit && (len(ordinary) != 1 || ordinary[0].Quantity != 1 || ordinary[0].ItemID != group.PetDrop.ItemID) {
						t.Fatalf("ordinary successful pet quantity differs from its original roll: %+v", ordinary)
					}
				}
				if hits == 0 || (group.BossID != 31039 && removed == 0) {
					t.Fatalf("fixture did not exercise both transitions: hits %d removed %d", hits, removed)
				}
				t.Logf("20000 actual shared seeds: hits=%d, reduced previous hits=%d", hits, removed)
			})
		}
	}
}
