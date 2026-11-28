package mapdata

import (
	"fmt"
	"os"
	"slices"
	"testing"
)

var machineRandomExpected = []uint32{1304, 1305, 1307, 1308, 1309, 1310}

func TestMachineRandomPoolAcrossSelectors(t *testing.T) {
	selectors := map[string]func(*Catalog) (CompetitiveMap, error){
		"machine": func(c *Catalog) (CompetitiveMap, error) { return c.RandomEligibleCompetitive(7, 4, 0, 0, false) },
		"mixed":   func(c *Catalog) (CompetitiveMap, error) { return c.RandomEligibleAnyCompetitive(4, 0, 0, false) },
		"team":    func(c *Catalog) (CompetitiveMap, error) { return c.RandomEligibleTeamMap(4, 0, 0, false) },
	}
	for name, selectMap := range selectors {
		for id := uint32(1301); id <= 1311; id++ {
			t.Run(fmt.Sprintf("%s/%d", name, id), func(t *testing.T) {
				catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{id: {ID: id, NativeRule: 7, Rule: CompetitiveRuleMachine, Selectable: true, PlayerLimit: 8}}}
				selected, err := selectMap(catalog)
				if slices.Contains(machineRandomExpected, id) {
					if err != nil || selected.ID != id {
						t.Fatalf("allowed map %d unavailable: %+v/%v", id, selected, err)
					}
				} else if err == nil {
					t.Fatalf("excluded map %d entered %s random pool", id, name)
				}
				if fixed, ok := catalog.CompetitiveMap(id); !ok || fixed.ID != id || !fixed.Selectable {
					t.Fatal("random filter removed fixed map selection")
				}
			})
		}
	}
}

func TestMachineRandomPoolPreservesEligibility(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entry   CompetitiveMap
		players int
		field   byte
		points  uint32
		vip     bool
		allowed bool
	}{
		{"allowed", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 8}, 4, 0, 0, false, true},
		{"hidden", CompetitiveMap{ID: 1304, NativeRule: 7, PlayerLimit: 8}, 4, 0, 0, false, false},
		{"capacity", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 2}, 4, 0, 0, false, false},
		{"odd", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 8}, 3, 0, 0, false, false},
		{"field", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 8, RequiredItemField: 1}, 4, 0, 0, false, false},
		{"points", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 8, RequiredPoints: 100}, 4, 0, 99, false, false},
		{"vip_allowed", CompetitiveMap{ID: 1304, NativeRule: 7, Selectable: true, PlayerLimit: 8, RequiredPoints: 100}, 4, 0, 0, true, true},
		{"vip_excluded", CompetitiveMap{ID: 1306, NativeRule: 7, Selectable: true, PlayerLimit: 8}, 4, 0, 0, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{tc.entry.ID: tc.entry}}
			got, err := c.RandomEligibleCompetitive(7, tc.players, tc.field, tc.points, tc.vip)
			if (err == nil) != tc.allowed {
				t.Fatalf("selection %+v/%v, allowed=%v", got, err, tc.allowed)
			}
		})
	}
}

func TestMachineRandomPoolShippedCatalog(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("set QQT_TEST_CLIENT_ROOT to validate shipped map IDs")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	var actual []uint32
	for _, id := range catalog.CompetitiveIDs() {
		entry, _ := catalog.CompetitiveMap(id)
		if entry.NativeRule != 7 {
			continue
		}
		single := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{id: entry}}
		if _, err := single.RandomEligibleCompetitive(7, 4, 0, 0, false); err == nil {
			actual = append(actual, id)
		}
	}
	slices.Sort(actual)
	if !slices.Equal(actual, machineRandomExpected) {
		t.Fatalf("shipped machine random pool=%v, want %v", actual, machineRandomExpected)
	}
	for _, players := range []int{2, 4, 6, 8} {
		for range 24 {
			selected, err := catalog.RandomEligibleCompetitive(7, players, 0, 0, false)
			if err != nil || !slices.Contains(machineRandomExpected, selected.ID) {
				t.Fatalf("%d players selected %+v/%v", players, selected, err)
			}
		}
	}
}
