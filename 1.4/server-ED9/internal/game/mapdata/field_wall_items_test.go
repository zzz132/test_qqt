package mapdata

import (
	"os"
	"reflect"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
)

func TestFieldItemsDoubleCompletedPoolWithUnchangedLayout(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT required for installed field maps")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	checked, limited, bosses := 0, 0, 0
	withoutTransforms := func(items []CompetitiveWallItem) int {
		total := 0
		for _, item := range items {
			if !sceneelement.IsTransformationPickup(sceneelement.ID(item.SceneID)) {
				total += int(item.Quantity)
			}
		}
		return total
	}
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, ok := catalog.CompetitiveMap(id)
		if !ok || entry.Family != "field" {
			continue
		}
		before := entry // Same rules, seeds and cells; disable only the new family overlay.
		before.Family = "field-before-double"
		originalCells := append([]CompetitiveCell(nil), entry.HiddenItemCells...)
		if checked == 0 {
			// Exercise capacity pressure explicitly even if this resource tree's
			// installed field maps all have room for the enlarged pool.
			for _, capacity := range []int{0, 1, 9, 34} {
				small, smallBefore := entry, before
				small.HiddenItemCells = competitiveTestCells(capacity)
				smallBefore.HiddenItemCells = competitiveTestCells(capacity)
				o := CompetitiveWallItemRollOptions{ItemSeed: 7, ParticipantCount: 4, LargestTeamSize: 2}
				old, oldErr := smallBefore.RollCompetitiveWallItems(o)
				got, gotErr := small.RollCompetitiveWallItems(o)
				if capacity < 3 {
					if oldErr != nil || gotErr == nil {
						t.Fatalf("impossible fixed-supply capacity %d was admitted", capacity)
					}
					limited++
					continue
				}
				transformations, _ := qqt4SupplyCount(t, got.FinalItems, 3, 6, false)
				want := transformations + min(2*withoutTransforms(old.FinalItems), capacity-transformations)
				if oldErr != nil || gotErr != nil || competitiveWallItemTotal(got.FinalItems) != want {
					t.Fatalf("capacity %d: old=%+v got=%+v errors=%v / %v", capacity, old.FinalItems, got.FinalItems, oldErr, gotErr)
				}
				limited++
			}
		}
		for _, players := range []int{2, 4, 8} {
			if players > int(entry.PlayerLimit) {
				continue
			}
			for seed := uint32(1); seed <= 64; seed++ {
				options := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players / 2}
				old, err := before.RollCompetitiveWallItems(options)
				if err != nil {
					t.Fatal(err)
				}
				now, err := entry.RollCompetitiveWallItems(options)
				if err != nil {
					t.Fatal(err)
				}
				capacity := len(entry.HiddenItemCells)
				transformations, _ := qqt4SupplyCount(t, now.FinalItems, 3, 6, false)
				wantTotal := transformations + min(2*withoutTransforms(old.FinalItems), capacity-transformations)
				if competitiveWallItemTotal(now.FinalItems) != wantTotal || len(now.PendingItems) != 0 {
					t.Fatalf("field %d seed %d players %d: got %+v, old %+v, capacity %d", id, seed, players, now, old.FinalItems, capacity)
				}
				oldCounts, newCounts := competitiveWallItemQuantities(old.FinalItems), competitiveWallItemQuantities(now.FinalItems)
				for scene, count := range newCounts {
					if sceneelement.IsTransformationPickup(sceneelement.ID(scene)) {
						continue
					}
					if count > 2*oldCounts[scene] || oldCounts[scene] == 0 {
						t.Fatalf("field %d introduced an unrolled item %d: %v -> %v", id, scene, oldCounts, newCounts)
					}
				}
				if wantTotal < transformations+2*withoutTransforms(old.FinalItems) {
					limited++
				} else {
					for scene, count := range oldCounts {
						if sceneelement.IsTransformationPickup(sceneelement.ID(scene)) {
							continue
						}
						if newCounts[scene] != 2*count {
							t.Fatalf("field %d item %d not doubled: %v -> %v", id, scene, oldCounts, newCounts)
						}
					}
				}
				legacy := entry.RollFinalCompetitiveOrdinaryWallItems(seed, players, capacity, capacity/2)
				if !reflect.DeepEqual(legacy, now.FinalItems) {
					t.Fatalf("legacy field path differs: %v / %v", legacy, now.FinalItems)
				}
				if len(entry.BossCandidates) > 0 && players < 6 {
					options.BossActive = true
					oldBoss, err := before.PlanWorkbookItems(options)
					if err != nil {
						t.Fatal(err)
					}
					boss, err := entry.RollCompetitiveWallItems(options)
					if err != nil || boss.WorkbookPlan == nil {
						t.Fatalf("field Boss %d cannot start: %v", id, err)
					}
					want := 0
					for _, c := range oldBoss.Quota {
						if !sceneelement.IsTransformationPickup(sceneelement.ID(c.SceneID)) && (c.SceneID < 6 || c.SceneID > 8) {
							want += c.Quantity * 2
						}
					}
					got, fixed, fullStats := 0, 0, 0
					for _, c := range boss.WorkbookPlan.Quota {
						got += c.Quantity
						if sceneelement.IsTransformationPickup(sceneelement.ID(c.SceneID)) {
							fixed += c.Quantity
						}
						if c.SceneID >= 6 && c.SceneID <= 8 {
							if c.Quantity < 3 || c.Quantity > 7 {
								t.Fatalf("field BOSS max-stat supply escaped final range: %+v", c)
							}
							fullStats += c.Quantity
						}
					}
					protected := fixed + fullStats
					minimum, maximum := 3, 6
					if entry.NativeRule == 1 && len(itemdelivery.BossTransformationPool(id)) != 0 {
						minimum, maximum = 2, 3 // The Boss-specific total overrides field supply.
					}
					if fixed < minimum || fixed > maximum || fullStats < 9 || fullStats > 21 || got != protected+min(want, capacity+itemdelivery.MaxDelayedItems-protected) || len(boss.WorkbookPlan.Pending) > itemdelivery.MaxDelayedItems {
						t.Fatalf("field Boss %d quota/delivery = %+v", id, boss.WorkbookPlan)
					}
					bosses++
				}
				checked++
			}
		}
		if !reflect.DeepEqual(originalCells, entry.HiddenItemCells) {
			t.Fatalf("field %d layout changed", id)
		}
	}
	if checked == 0 || limited == 0 || bosses == 0 {
		t.Fatalf("missing field coverage: %d ordinary, %d capacity-limited, %d Boss", checked, limited, bosses)
	}
	t.Logf("%d ordinary rolls, %d capacity-limited rolls, %d Boss rolls", checked, limited, bosses)
}
