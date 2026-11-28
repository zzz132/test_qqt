package mapdata

import (
	"math"
	"path/filepath"
	"reflect"
	"testing"
)

func TestHellfireDragonOnlyDropsFromBlackDragonFinalFireDragon(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "..", "configs", "adventure-rules.json"),
		filepath.Join("..", "..", "..", "deployment", "9yue15", "configs", "adventure-rules.json"),
	} {
		rules, err := LoadAdventureRules(path)
		if err != nil {
			t.Fatal(err)
		}
		targets := 0
		for _, stage := range rules.Maps {
			for _, group := range stage.NPCDropGroups {
				if group.PetDrop == nil || group.PetDrop.ItemID != 28079 {
					continue
				}
				if stage.MapID != 1622 || group.BossID != 30077 || group.BossCount != 1 || group.PetDrop.ChancePercent != 1 {
					t.Fatalf("unrequested Hellfire drop: map %d NPC %d, %+v", stage.MapID, group.BossID, group.PetDrop)
				}
				targets++
			}
		}
		if targets != 1 {
			t.Fatalf("%s: found %d Hellfire targets, want final fire dragon only", path, targets)
		}
	}
}

func TestHellfireDragonOnePercentDropPreservesFailedRollLoot(t *testing.T) {
	rules, err := LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	stage, ok := rules.Stage(1622)
	if !ok {
		t.Fatal("Black Dragon Kingdom final stage missing")
	}
	var group AdventureNPCDropGroup
	for _, candidate := range stage.NPCDropGroups {
		if candidate.BossID == 30077 {
			group = candidate
		}
	}
	if group.PetDrop == nil || group.PetDrop.ItemID != 28079 {
		t.Fatal("final fire dragon has no Hellfire card roll")
	}
	original := group
	original.PetDrop = nil
	const samples = uint32(100000)
	hits := 0
	for seed := uint32(0); seed < samples; seed++ {
		got := stage.SelectNPCDropInventory(group, seed)
		if len(got) > 0 && got[0].ItemID == 28079 {
			if len(got) != 1 || got[0].Quantity != 1 || got[0].DropTime != 0 {
				t.Fatalf("invalid card inventory at seed %d: %+v", seed, got)
			}
			hits++
		} else if !reflect.DeepEqual(got, stage.SelectNPCDropInventory(original, seed)) {
			t.Fatalf("failed pet roll changed old loot at seed %d", seed)
		}
		if seed%997 == 0 && !reflect.DeepEqual(got, stage.SelectNPCDropInventory(group, seed)) {
			t.Fatal("peers produce different fire-dragon inventories")
		}
	}
	rate := 100 * float64(hits) / float64(samples)
	if math.Abs(rate-1) > 0.15 {
		t.Fatalf("drop rate %.3f%%, want 1%%", rate)
	}
	t.Logf("%d seeds: %d cards, %.3f%%", samples, hits, rate)
}
