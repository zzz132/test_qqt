package mapdata

import (
	"fmt"
	"os"
	"reflect"
	"testing"
)

func TestTreasureConservedSupply(t *testing.T) {
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{1112, 1114} {
		subset := *rules
		subset.FamilyRules = nil
		for _, rule := range rules.FamilyRules {
			if rule.Family == "treasure" {
				subset.FamilyRules = append(subset.FamilyRules, rule)
			}
		}
		subset.ModeRules = nil
		for _, rule := range rules.ModeRules {
			if rule.NativeRuleID == 5 {
				subset.ModeRules = append(subset.ModeRules, rule)
			}
		}
		subset.MapRules = nil
		for _, rule := range rules.MapRules {
			if rule.MapID == id {
				subset.MapRules = append(subset.MapRules, rule)
			}
		}
		for _, capacity := range []int{0, 4, 18, 44, 76} {
			t.Run(fmt.Sprintf("%d/%d", id, capacity), func(t *testing.T) {
				catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{id: {
					ID: id, Family: "treasure", NativeRule: 5, Rule: CompetitiveRuleTreasure,
					HiddenItemCells: make([]CompetitiveCell, capacity+41), GemHiddenItemCells: make([]CompetitiveCell, 41),
				}}}
				if err := catalog.ApplyCompetitiveMapRules(&subset); err != nil {
					t.Fatal(err)
				}
				entry, _ := catalog.CompetitiveMapMetadata(id)
				transforms := map[int]bool{}
				for seed := uint32(1); seed <= 128; seed++ {
					o := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1}
					roll, err := entry.RollCompetitiveWallItems(o)
					if err != nil {
						t.Fatal(err)
					}
					q := map[uint32]int{}
					hidden := map[uint32]int{}
					total := 0
					for _, c := range roll.WorkbookPlan.Quota {
						q[c.SceneID] = c.Quantity
						total += c.Quantity
					}
					for _, c := range roll.ProcessedWallItems {
						hidden[c.SceneID] = int(c.Quantity)
					}
					for _, id := range []uint32{1, 2, 3} {
						if q[id] != 13 {
							t.Fatalf("seed %d base %d=%d", seed, id, q[id])
						}
					}
					for _, id := range []uint32{6, 7, 8} {
						if q[id] < 1 || q[id] > 4 {
							t.Fatalf("max %d=%d", id, q[id])
						}
					}
					for _, id := range []uint32{23, 25} {
						if q[id] < 1 || q[id] > 3 {
							t.Fatalf("action %d=%d", id, q[id])
						}
					}
					if q[101] != 0 && q[101] != 6 {
						t.Fatalf("changed transformation rule: %v", q)
					}
					transforms[q[101]] = true
					if capacity >= len(q) {
						for id := range q {
							if hidden[id] < 1 {
								t.Fatalf("missing hidden kind %d", id)
							}
						}
					}
					if len(roll.WorkbookPlan.Pending) != max(0, total-capacity) {
						t.Fatal("lost overflow")
					}
					if err := roll.WorkbookPlan.Validate(); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(roll.ObjectiveItems, entry.CompetitiveObjectiveSceneItems(1, seed)) {
						t.Fatal("changed gems")
					}
					o.ParticipantCount = 8
					repeated, err := entry.RollCompetitiveWallItems(o)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(roll.FinalItems, repeated.FinalItems) || !reflect.DeepEqual(roll.PendingItems, repeated.PendingItems) {
						t.Fatal("loot depends on participants")
					}
				}
				if len(transforms) != 2 {
					t.Fatal("transformation chance not exercised")
				}
			})
		}
	}
}

func TestTreasureInstalledCapacity(t *testing.T) {
	root := os.Getenv("QQT_TREASURE_TEST_ROOT")
	if root == "" {
		t.Skip("QQT_TREASURE_TEST_ROOT not set")
	}
	c, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[uint32][2]int{1101: {52, 44}, 1103: {38, 60}, 1112: {44, 41}, 1125: {40, 45}} {
		m, ok := c.CompetitiveMapMetadata(id)
		if !ok {
			t.Fatal(id)
		}
		if got := [2]int{len(m.HiddenItemCells) - len(m.GemHiddenItemCells), len(m.GemHiddenItemCells)}; got != want {
			t.Fatalf("%d: %v want %v", id, got, want)
		}
	}
}
