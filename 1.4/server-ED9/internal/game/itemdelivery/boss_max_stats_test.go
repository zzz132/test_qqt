package itemdelivery

import (
	"reflect"
	"testing"
)

func TestBossMaxStatSupplyFinalTotalsAndExistingItems(t *testing.T) {
	for _, m := range []Map{
		{ID: 11, Family: "water"}, {ID: 104, Family: "field"},
		{ID: 411, Family: "mine"}, {ID: 510, Family: "snow"},
	} {
		m.NativeRule, m.BossAvailable, m.HiddenCapacity = 1, true, 195
		m.BaseQuota = []Count{{1, 8}, {2, 8}, {3, 8}, {4, 1}, {6, 1}, {7, 4}, {8, 8}, {24, 1}}
		input := append([]Count(nil), m.BaseQuota...)
		seen := map[uint32]map[int]bool{6: {}, 7: {}, 8: {}}
		for seed := uint32(1); seed <= 128; seed++ {
			var first Plan
			for _, multiplier := range []int{1, 2} {
				m.QuantityMultiplier = multiplier
				for _, players := range []int{1, 2, 5} {
					p, err := Build(m, Options{seed, players, true})
					if err != nil || p.Validate() != nil {
						t.Fatalf("map %d seed %d: %v", m.ID, seed, err)
					}
					counts := countMap(p.Quota)
					for _, id := range []uint32{6, 7, 8} {
						if counts[id] < 3 || counts[id] > 7 {
							t.Fatalf("map %d seed %d scene %d = %d, want 3..7", m.ID, seed, id, counts[id])
						}
						seen[id][counts[id]] = true
						if first.Quota != nil && counts[id] != countMap(first.Quota)[id] {
							t.Fatal("player count or field multiplier changed final full-stat supply")
						}
					}
					for _, id := range []uint32{1, 2, 3} {
						if counts[id] != 16*multiplier {
							t.Fatal("restoring maximum stats consumed basic-stat supply")
						}
					}
					if counts[4] != multiplier {
						t.Fatal("unrelated pickup quantity changed")
					}
					if first.Quota == nil {
						first = p
					}
				}
			}
		}
		for id, quantities := range seen {
			if len(quantities) != 5 {
				t.Fatalf("scene %d did not cover the whole 3..7 range: %v", id, quantities)
			}
		}
		if !reflect.DeepEqual(input, m.BaseQuota) {
			t.Fatal("mutated shared map input")
		}
	}
}

func TestBossMaxStatSupplyPreservedAtFieldCapacityLimit(t *testing.T) {
	m := Map{ID: 104, Family: "field", NativeRule: 1, BossAvailable: true,
		QuantityMultiplier: 2, BaseQuota: []Count{{1, 40}, {2, 40}, {3, 40}, {4, 8}, {115, 6}}}
	for _, capacity := range []int{3, 8, 42, 195} {
		m.HiddenCapacity = capacity
		for seed := uint32(1); seed <= 128; seed++ {
			p, err := Build(m, Options{seed, 5, true})
			if err != nil || p.Validate() != nil {
				t.Fatalf("capacity %d seed %d: %v", capacity, seed, err)
			}
			if sumCounts(p.Hidden) > capacity || len(p.Pending) > MaxDelayedItems || sumCounts(p.Quota) != capacity+MaxDelayedItems {
				t.Fatalf("capacity not conserved: %+v", p)
			}
			counts := countMap(p.Quota)
			for _, id := range []uint32{6, 7, 8} {
				if counts[id] < 3 || counts[id] > 7 {
					t.Fatalf("capacity allocation removed maximum-stat supply: %+v", p)
				}
			}
		}
	}
}

func TestBossMaxStatSupplyDoesNotAffectOtherMatches(t *testing.T) {
	input := []Count{{1, 8}, {6, 12}, {7, 1}, {8, 2}, {24, 2}}
	base := Map{ID: 11, Family: "water", NativeRule: 1, BossAvailable: true}
	for _, tc := range []struct {
		name string
		m    Map
		o    Options
	}{
		{"ordinary", base, Options{1, 2, false}},
		{"unqualified", Map{ID: 11, Family: "water", NativeRule: 1}, Options{1, 2, true}},
		{"other-rule", Map{ID: 701, Family: "water", NativeRule: 2, BossAvailable: true}, Options{1, 2, true}},
		{"other-family", Map{ID: 211, Family: "town", NativeRule: 1, BossAvailable: true}, Options{1, 2, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := applyBossMaxStatSupply(tc.m, tc.o, input); !reflect.DeepEqual(input, got) {
				t.Fatalf("unrequested match changed: %v", got)
			}
		})
	}
}
