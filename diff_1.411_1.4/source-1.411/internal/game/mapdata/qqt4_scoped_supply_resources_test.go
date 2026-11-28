package mapdata_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"qqtang/internal/game/battleengine"
	"qqtang/internal/game/itemdelivery"
	"qqtang/internal/game/mapdata"
)

func TestQQT4RealMapSupplyPlansAndPhysicalDelivery(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("explicit installed resource input required")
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
	allowed := map[uint32]bool{109: true, 104: true, 108: true, 110: true, 101: true, 114: true, 107: true}
	type reportRow struct {
		ID                                         uint32
		Family                                     string
		File                                       string
		SHA256                                     string
		Capacity, Plans, BossPlans, MaximumPending int
	}
	var rows []reportRow
	families := map[string]int{}
	plans, placements, bosses := 0, 0, 0
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMap(id)
		if entry.Family != "snow" && entry.Family != "field" && id != 411 {
			continue
		}
		if len(entry.HiddenItemCells) < 6 {
			t.Fatalf("map %d real capacity %d cannot fit maximum fixed supply", id, len(entry.HiddenItemCells))
		}
		originalCells := append([]mapdata.CompetitiveCell(nil), entry.HiddenItemCells...)
		data, err := os.ReadFile(filepath.Join(root, "map", entry.FileName))
		if err != nil {
			t.Fatal(err)
		}
		row := reportRow{ID: id, Family: entry.Family, File: entry.FileName, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Capacity: len(entry.HiddenItemCells)}
		seenCells := map[mapdata.CompetitiveCell]bool{}
		for _, cell := range originalCells {
			if seenCells[cell] {
				t.Fatalf("duplicate native cell in map %d", id)
			}
			seenCells[cell] = true
		}
		for seed := uint32(1); seed <= 64; seed++ {
			for _, players := range []int{2, 4, 8} {
				if players > int(entry.PlayerLimit) {
					continue
				}
				for _, boss := range []bool{false, true} {
					if boss && (len(entry.BossCandidates) == 0 || players >= 6) {
						continue
					}
					options := mapdata.CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players / 2, BossActive: boss}
					roll, err := entry.RollCompetitiveWallItems(options)
					if err != nil {
						t.Fatalf("map %d seed %d players %d boss%v: %v", id, seed, players, boss, err)
					}
					full := roll.FinalItems
					if roll.WorkbookPlan != nil {
						if err := roll.WorkbookPlan.Validate(); err != nil {
							t.Fatal(err)
						}
						full = nil
						for _, count := range roll.WorkbookPlan.Quota {
							full = append(full, mapdata.CompetitiveWallItem{SceneID: count.SceneID, Quantity: int16(count.Quantity)})
						}
						row.MaximumPending = max(row.MaximumPending, len(roll.WorkbookPlan.Pending))
					}
					transforms, forks := 0, 0
					for _, item := range full {
						if item.SceneID >= 101 && item.SceneID <= 115 {
							if !allowed[item.SceneID] {
								t.Fatalf("map %d invalid transformation %d", id, item.SceneID)
							}
							transforms += int(item.Quantity)
						}
						if item.SceneID == 24 {
							forks += int(item.Quantity)
						}
					}
					minimum, maximum := 3, 6
					if id == 411 || boss && entry.NativeRule == 1 && len(itemdelivery.BossTransformationPool(id)) != 0 {
						minimum, maximum = 2, 3
					}
					if transforms < minimum || transforms > maximum || id == 411 && (forks < 2 || forks > 3) {
						t.Fatalf("map%d seed%d boss%v transformations=%d forks=%d", id, seed, boss, transforms, forks)
					}
					if entry.NativeRule == 1 && entry.Rule == mapdata.CompetitiveRuleOrdinary {
						pickups, err := battleengine.HiddenPickupsFromCompetitiveWallItems(entry, seed, roll.FinalItems)
						if err != nil {
							t.Fatalf("real physical delivery map%d: %v", id, err)
						}
						used := map[battleengine.Cell]bool{}
						actual := map[uint32]int{}
						wanted := map[uint32]int{}
						for _, pickup := range pickups {
							if pickup.Cell.Row < 0 || pickup.Cell.Row >= 13 || pickup.Cell.Col < 0 || pickup.Cell.Col >= 15 || used[pickup.Cell] || !seenCells[mapdata.CompetitiveCell{Row: byte(pickup.Cell.Row), Col: byte(pickup.Cell.Col)}] {
								t.Fatalf("map%d repeated/non-native drop cell %+v", id, pickup.Cell)
							}
							used[pickup.Cell] = true
							actual[pickup.SceneID]++
						}
						for _, item := range roll.FinalItems {
							wanted[item.SceneID] += int(item.Quantity)
						}
						if !reflect.DeepEqual(actual, wanted) || len(used) > len(originalCells) {
							t.Fatalf("map%d physical conservation failed %v -> %v", id, wanted, actual)
						}
						placements++
					}
					if boss {
						row.BossPlans++
						bosses++
					}
					row.Plans++
					plans++
				}
			}
		}
		if !reflect.DeepEqual(originalCells, entry.HiddenItemCells) {
			t.Fatal("map geometry changed")
		}
		families[entry.Family]++
		rows = append(rows, row)
	}
	if families["snow"] == 0 || families["field"] == 0 || plans == 0 || placements == 0 || bosses == 0 {
		t.Fatalf("empty actual-resource coverage: %v plans%d delivery%d boss%d", families, plans, placements, bosses)
	}
	mine := false
	for _, row := range rows {
		if row.ID == 411 {
			mine = true
		}
	}
	if !mine {
		t.Fatal("mine411 not exercised")
	}
	if name := os.Getenv("QQT4_SUPPLY_REPORT"); name != "" {
		data, err := json.MarshalIndent(struct {
			Maps                                 []reportRow
			Plans, PhysicalDeliveries, BossPlans int
		}{rows, plans, placements, bosses}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(name, append(data, '\n'), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("actual maps=%d, families=%v, plans=%d, physical deliveries=%d, Boss plans=%d", len(rows), families, plans, placements, bosses)
}
