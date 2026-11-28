package mapdata

import "testing"

func TestRandomAnyCompetitiveIncludesEveryEligibleMode(t *testing.T) {
	for _, spec := range CompetitiveRuleSpecs() {
		eligibleID := uint32(1)
		if spec.NativeID == 7 {
			eligibleID = 1304
		}
		catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
			eligibleID: {ID: eligibleID, NativeRule: spec.NativeID, Rule: spec.Kind, Selectable: true, PlayerLimit: 4},
			2:          {ID: 2, NativeRule: 1, Selectable: true, PlayerLimit: 8, RequiredItemField: 1},
			3:          {ID: 3, NativeRule: 1, Selectable: true, PlayerLimit: 2},
			4:          {ID: 4, NativeRule: 1, Selectable: true, PlayerLimit: 8, RequiredPoints: 100},
			5:          {ID: 5, NativeRule: 1, Selectable: false, PlayerLimit: 8},
		}}
		got, err := catalog.RandomEligibleAnyCompetitive(4, 0, 0, false)
		if err != nil || got.ID != eligibleID {
			t.Fatalf("mode %d: %+v, %v", spec.NativeID, got, err)
		}
	}
}

func TestAllConfiguredQuestionItemRanges(t *testing.T) {
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, distribution := range rules.Distributions {
		for _, item := range distribution.Items {
			if item.SceneID != 5 {
				continue
			}
			if item.Minimum != 1 || item.Maximum != 3 {
				t.Fatalf("question count = %+v", item)
			}
			found++
		}
	}
	if found == 0 {
		t.Fatal("question items missing")
	}
}

func TestBossDoesNotDoubleQuestionItems(t *testing.T) {
	for count := int16(1); count <= 3; count++ {
		got := doubleCompetitiveWallItems([]CompetitiveWallItem{{SceneID: 5, Quantity: count}}, 100, 1)
		if len(got) != 1 || got[0].Quantity != count {
			t.Fatalf("question %d doubled: %+v", count, got)
		}
	}
}
