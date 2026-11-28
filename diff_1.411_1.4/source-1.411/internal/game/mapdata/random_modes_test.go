package mapdata

import "testing"

func TestRandomModeMaintainsEligibility(t *testing.T) {
	for _, spec := range CompetitiveRuleSpecs() {
		eligibleID := uint32(1)
		if spec.NativeID == 7 {
			eligibleID = 1304
		}
		catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
			eligibleID: {ID: eligibleID, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: true, PlayerLimit: 4},
			2:          {ID: 2, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: false, PlayerLimit: 8},
			3:          {ID: 3, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: true, PlayerLimit: 2},
			4:          {ID: 4, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: true, PlayerLimit: 8, RequiredItemField: 1},
			5:          {ID: 5, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: true, PlayerLimit: 8, RequiredPoints: 100},
		}}
		for i := 0; i < 12; i++ {
			got, err := catalog.RandomEligibleCompetitive(spec.NativeID, 4, 0, 0, false)
			if err != nil || got.ID != eligibleID {
				t.Fatalf("mode %d escaped eligible pool: %+v %v", spec.NativeID, got, err)
			}
		}
		if _, err := catalog.RandomEligibleCompetitive(spec.NativeID, 5, 0, 0, false); err == nil {
			t.Fatal("accepted ineligible pool")
		}
	}
}
