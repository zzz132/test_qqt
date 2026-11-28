package mapdata

import "testing"

func TestTeamMapPoolIncludesOnlyTheFourRequestedModes(t *testing.T) {
	for _, mode := range []uint32{3, 6, 7, 13} {
		eligibleID := uint32(1)
		if mode == 7 {
			eligibleID = 1304
		}
		catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
			eligibleID: {ID: eligibleID, NativeRule: mode, Selectable: true, PlayerLimit: 8},
			2:          {ID: 2, NativeRule: 1, Selectable: true, PlayerLimit: 8},
			3:          {ID: 3, NativeRule: 8, Selectable: true, PlayerLimit: 8},
			4:          {ID: 4, NativeRule: mode, Selectable: true, PlayerLimit: 2},
			5:          {ID: 5, NativeRule: mode, Selectable: false, PlayerLimit: 8},
			6:          {ID: 6, NativeRule: mode, Selectable: true, PlayerLimit: 8, RequiredItemField: 1},
			7:          {ID: 7, NativeRule: mode, Selectable: true, PlayerLimit: 8, RequiredPoints: 100},
		}}
		for i := 0; i < 20; i++ {
			got, err := catalog.RandomEligibleTeamMap(4, 0, 0, false)
			if err != nil || got.ID != eligibleID {
				t.Fatalf("mode %d got %+v %v", mode, got, err)
			}
		}
	}
}
