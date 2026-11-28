package mapdata

import (
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDesertCamelOnlyDropsFromDesertKnightInStageFive(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "..", "configs", "adventure-rules.json"),
		filepath.Join("..", "..", "..", "deployment", "9yue15", "configs", "adventure-rules.json"),
	} {
		rules, err := LoadAdventureRules(path)
		if err != nil {
			t.Fatal(err)
		}
		seen := make(map[uint16]bool)
		for _, stage := range rules.Maps {
			for _, group := range stage.NPCDropGroups {
				if group.PetDrop == nil || group.PetDrop.ItemID != 28080 {
					continue
				}
				if stage.MapID != 1632 || group.BossID != 30092 || group.PetDrop.ChancePercent != 1 || group.BossCount != 1 || seen[group.BossID] {
					t.Fatalf("unrequested camel drop: map %d NPC %d, %+v", stage.MapID, group.BossID, group.PetDrop)
				}
				seen[group.BossID] = true
			}
		}
		if len(seen) != 1 {
			t.Fatalf("%s: found %d camel targets, want 1", path, len(seen))
		}
	}
}

func TestDesertCamelRatesAreIndependentAndPreserveFailedRollLoot(t *testing.T) {
	rules := loadLostForestRules(t)
	stage, ok := rules.Stage(1632)
	if !ok {
		t.Fatal("desert stage five missing")
	}
	const samples = uint32(100000)
	hits := make(map[uint16]map[uint32]bool)
	for _, group := range stage.NPCDropGroups {
		if group.PetDrop == nil || group.PetDrop.ItemID != 28080 {
			continue
		}
		t.Run(fmt.Sprintf("Boss%d", group.BossID), func(t *testing.T) {
			original := group
			original.PetDrop = nil
			hits[group.BossID] = make(map[uint32]bool)
			for seed := uint32(0); seed < samples; seed++ {
				got := stage.SelectNPCDropInventory(group, seed)
				if len(got) > 0 && got[0].ItemID == 28080 {
					if len(got) != 1 || got[0].Quantity != 1 || got[0].DropTime != 0 {
						t.Fatalf("invalid card inventory at seed %d: %+v", seed, got)
					}
					hits[group.BossID][seed] = true
				} else if !reflect.DeepEqual(got, stage.SelectNPCDropInventory(original, seed)) {
					t.Fatalf("failed pet roll changed old loot at seed %d", seed)
				}
				if seed%997 == 0 && !reflect.DeepEqual(got, stage.SelectNPCDropInventory(group, seed)) {
					t.Fatal("peers produce different inventories")
				}
			}
			rate := 100 * float64(len(hits[group.BossID])) / float64(samples)
			if math.Abs(rate-1) > 0.15 {
				t.Fatalf("drop rate %.3f%%, want 1%%", rate)
			}
			t.Logf("%d seeds: %d cards, %.3f%%", samples, len(hits[group.BossID]), rate)
		})
	}
	if len(hits) != 1 || len(hits[30092]) == 0 {
		t.Fatal("only desert knight should drop the camel")
	}
}
