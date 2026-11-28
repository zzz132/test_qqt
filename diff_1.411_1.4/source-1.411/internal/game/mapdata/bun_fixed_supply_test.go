package mapdata

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Exercise actual map overrides and wall capacities, including Bun14's
// 50-cell limit, the item-field variant, and the tournament map.
func TestShippedBunFixedSupply(t *testing.T) {
	root := shippedResourceTestRoot(t, filepath.Join("..", "..", "..", "runtime", "client-patched"))
	if _, err := os.Stat(filepath.Join(root, "map", "mapDesc.py")); os.IsNotExist(err) {
		t.Skip("verified runtime client is not present")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	fixed := map[uint32]int16{1: 10, 2: 10, 3: 10, 6: 5, 7: 5, 8: 5, 25: 2, 23: 2}
	checked := map[uint32]bool{}
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, ok := catalog.CompetitiveMap(id)
		if !ok || entry.NativeRule != 3 {
			continue
		}
		checked[id] = true
		if entry.WallItemPipelineProfile != CompetitiveWallItemPipelineBoundedUniform || entry.WallItemTotalMinimum != 50 || entry.WallItemTotalMaximum != 51 {
			t.Fatalf("map %d did not inherit the fixed bun distribution", id)
		}
		capacity := len(entry.HiddenItemCells)
		if id == 814 && capacity != 50 || id != 814 && capacity < 51 {
			t.Fatalf("map %d hidden capacity changed to %d; review the fork allocation", id, capacity)
		}
		seenForks := map[int16]bool{}
		for seed := uint32(1); seed <= 128; seed++ {
			var first []CompetitiveWallItem
			for _, players := range []int{2, 4, 6, 8} {
				roll, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players / 2})
				if err != nil {
					t.Fatalf("map %d seed %d players %d: %v", id, seed, players, err)
				}
				if roll.WorkbookPlan != nil || len(roll.PendingItems) != 0 || !reflect.DeepEqual(roll.ProcessedWallItems, roll.FinalItems) {
					t.Fatalf("map %d added staged or non-wall supply: %+v", id, roll)
				}
				if first == nil {
					first = roll.FinalItems
				} else if !reflect.DeepEqual(first, roll.FinalItems) {
					t.Fatalf("map %d seed %d population changed quantities", id, seed)
				}
				counts := map[uint32]int16{}
				total := 0
				for _, item := range roll.FinalItems {
					counts[item.SceneID] += item.Quantity
					total += int(item.Quantity)
				}
				if len(counts) != len(fixed)+1 {
					t.Fatalf("map %d has unexpected item types: %v", id, counts)
				}
				for scene, quantity := range fixed {
					if counts[scene] != quantity {
						t.Fatalf("map %d seed %d scene %d = %d, want %d", id, seed, scene, counts[scene], quantity)
					}
				}
				forks := counts[24]
				if forks < 1 || forks > 2 || id == 814 && forks != 1 || total != 49+int(forks) || total > capacity {
					t.Fatalf("map %d seed %d forks=%d total=%d capacity=%d", id, seed, forks, total, capacity)
				}
				seenForks[forks] = true
			}
		}
		if !seenForks[1] || id != 814 && !seenForks[2] {
			t.Fatalf("map %d lost its expected fork range: %v", id, seenForks)
		}
	}
	if len(checked) != 32 || !checked[814] || !checked[820] || !checked[4003] {
		t.Fatalf("unexpected bun map coverage: %v", checked)
	}
	t.Log("32 bun maps x 128 seeds x 4 population values: fixed supply, Bun14 capacity, and empty bird reserve verified")
}
