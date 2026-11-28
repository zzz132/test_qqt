package itemdelivery

import (
	"reflect"
	"testing"
)

func TestBossForkSupplyTotalsAndConservation(t *testing.T) {
	for _, id := range []uint32{11, 12, 411} {
		family := "water"
		if id == 411 {
			family = "mine"
		}
		for _, existing := range []int{0, 9} {
			base := []Count{{1, 8}, {2, 8}, {3, 8}, {4, 1}}
			if existing > 0 {
				base = append(base, Count{24, existing})
			}
			original := append([]Count(nil), base...)
			seen := map[int]bool{}
			for seed := uint32(1); seed <= 128; seed++ {
				want := 0
				for _, multiplier := range []int{1, 2} {
					for players := 1; players <= 5; players++ {
						for _, capacity := range []int{64, 195} {
							m := Map{ID: id, Family: family, NativeRule: 1, BossAvailable: true, HiddenCapacity: capacity, BaseQuota: base, QuantityMultiplier: multiplier}
							p, err := Build(m, Options{seed, players, true})
							if err != nil {
								t.Fatal(id, seed, err)
							}
							if err = p.Validate(); err != nil {
								t.Fatal(err)
							}
							count := countMap(p.Quota)[24]
							if count < 2 || count > 3 || (want != 0 && count != want) {
								t.Fatalf("map%d seed%d players%d multiplier%d forks%d want%d", id, seed, players, multiplier, count, want)
							}
							want = count
							seen[count] = true
							delivered := countMap(p.Hidden)[24]
							for _, pending := range p.Pending {
								if pending.SceneID == 24 {
									delivered++
								}
							}
							if delivered != count {
								t.Fatal("fork missing or duplicated across hidden and pending")
							}
							if countMap(p.Quota)[4] != multiplier {
								t.Fatal("unrelated item quantity changed")
							}
						}
					}
				}
			}
			if len(seen) != 2 {
				t.Fatal("both fork totals not covered", id, seen)
			}
			if !reflect.DeepEqual(original, base) {
				t.Fatal("shared base quota mutated")
			}
		}
	}
}

func TestBossForkSupplyCapacityAndScope(t *testing.T) {
	for _, id := range []uint32{11, 12, 411} {
		for seed := uint32(1); seed <= 64; seed++ {
			family := "water"
			if id == 411 {
				family = "mine"
			}
			p, err := Build(Map{ID: id, Family: family, NativeRule: 1, BossAvailable: true, HiddenCapacity: 3, QuantityMultiplier: 2, BaseQuota: []Count{{1, 40}, {2, 40}, {3, 40}, {24, 9}}}, Options{seed, 5, true})
			if err != nil {
				t.Fatal(err)
			}
			n := countMap(p.Quota)[24]
			if n < 2 || n > 3 || len(p.Pending) > MaxDelayedItems {
				t.Fatal("capacity reduction removed fixed forks", p)
			}
		}
	}
	input := []Count{{1, 8}, {24, 9}}
	for _, tc := range []struct {
		m Map
		o Options
	}{
		{Map{ID: 11, NativeRule: 1, BossAvailable: true}, Options{1, 1, false}},
		{Map{ID: 12, NativeRule: 1}, Options{1, 1, true}},
		{Map{ID: 11, NativeRule: 2, BossAvailable: true}, Options{1, 1, true}},
		{Map{ID: 124, NativeRule: 1, BossAvailable: true}, Options{1, 1, true}},
		{Map{ID: 411, NativeRule: 1, BossAvailable: true}, Options{1, 1, true}},
	} {
		if got := applyBossForkSupply(tc.m, tc.o, input); !reflect.DeepEqual(input, got) {
			t.Fatal("unrequested supply changed", tc, got)
		}
	}
}
