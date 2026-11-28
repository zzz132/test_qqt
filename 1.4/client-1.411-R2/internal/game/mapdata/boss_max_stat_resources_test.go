package mapdata_test

import (
	"fmt"
	"os"
	"reflect"
	"testing"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/mapdata"
)

// Use the selected editable package, not a fabricated map, to exercise the
// production planner and the actual wall geometry it feeds to the client.
func TestBossMaxStatsActualMaps(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT is required for actual BOSS map resources")
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mapdata.LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	families := map[string]int{"field": 0, "mine": 0, "snow": 0, "water": 0}
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMap(id)
		if _, wanted := families[entry.Family]; !wanted || len(entry.BossCandidates) == 0 {
			continue
		}
		families[entry.Family]++
		t.Run(fmt.Sprintf("%s_%d", entry.Family, id), func(t *testing.T) {
			originalCells := append([]mapdata.CompetitiveCell(nil), entry.HiddenItemCells...)
			minimum := map[uint32]int{6: 100, 7: 100, 8: 100}
			maximum := map[uint32]int{}
			for _, players := range []int{1, 2, 5} {
				for seed := uint32(1); seed <= 128; seed++ {
					roll, err := entry.RollCompetitiveWallItems(mapdata.CompetitiveWallItemRollOptions{
						ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players, BossActive: true,
					})
					if err != nil || roll.WorkbookPlan == nil {
						t.Fatalf("seed %d players %d: %v", seed, players, err)
					}
					if err = roll.WorkbookPlan.Validate(); err != nil {
						t.Fatal(err)
					}
					counts := map[uint32]int{}
					for _, group := range [][]mapdata.CompetitiveWallItem{roll.FinalItems, roll.PendingItems} {
						for _, item := range group {
							counts[item.SceneID] += int(item.Quantity)
						}
					}
					for _, scene := range []uint32{6, 7, 8} {
						count := counts[scene]
						if count < 3 || count > 7 {
							t.Fatalf("seed %d players %d: max-stat scene %d has %d, want 3..7; hidden=%v pending=%v", seed, players, scene, count, roll.FinalItems, roll.PendingItems)
						}
						minimum[scene] = min(minimum[scene], count)
						maximum[scene] = max(maximum[scene], count)
					}
					pickups, err := battleengine.HiddenPickupsFromCompetitiveWallItems(entry, seed, roll.FinalItems)
					if err != nil {
						t.Fatal(err)
					}
					actual := map[uint32]int{}
					seen := map[battleengine.Cell]bool{}
					for _, pickup := range pickups {
						if seen[pickup.Cell] {
							t.Fatalf("overlapping wall pickups at %+v", pickup.Cell)
						}
						seen[pickup.Cell] = true
						actual[pickup.SceneID]++
					}
					for _, item := range roll.PendingItems {
						actual[item.SceneID] += int(item.Quantity)
					}
					if !reflect.DeepEqual(actual, counts) {
						t.Fatalf("physical hidden + delayed pool differs: %v != %v", actual, counts)
					}
				}
			}
			if !reflect.DeepEqual(originalCells, entry.HiddenItemCells) {
				t.Fatal("map geometry changed")
			}
			t.Logf("%d seeds x 3 participant counts; min=%v max=%v", 128, minimum, maximum)
		})
	}
	for family, count := range families {
		if count == 0 {
			t.Fatalf("no actual BOSS maps tested for %s", family)
		}
	}
	t.Logf("actual BOSS maps by family: %v", families)
}
