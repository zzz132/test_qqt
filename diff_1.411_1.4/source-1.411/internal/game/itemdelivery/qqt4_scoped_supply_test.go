package itemdelivery

import (
	"reflect"
	"sync"
	"testing"
)

func TestQQT4ScopedSupplyWholeMapTotalsStableAcrossBossAndFieldMultiplier(t *testing.T) {
	allowed := map[uint32]bool{109: true, 104: true, 108: true, 110: true, 101: true, 114: true, 107: true}
	for _, m := range []Map{{ID: 104, Family: "field"}, {ID: 301, Family: "snow"}, {ID: 411, Family: "mine"}} {
		m.NativeRule = 1
		m.BossAvailable = true
		// Leave room for the separate 3..7 maximum-stat BOSS supply when
		// multiplier=1. multiplier=2 still exercises capacity allocation.
		m.HiddenCapacity = 40
		m.BaseQuota = []Count{{1, 8}, {2, 8}, {3, 8}, {4, 8}, {115, 6}, {24, 9}}
		for seed := uint32(1); seed <= 512; seed++ {
			original := append([]Count(nil), m.BaseQuota...)
			var fixed map[uint32]int
			for _, multiplier := range []int{1, 2} {
				m.QuantityMultiplier = multiplier
				plan, err := Build(m, Options{ItemSeed: seed, Participants: 4, BossActive: true})
				if err != nil || plan.Validate() != nil {
					t.Fatalf("map %d seed %d multiplier %d: %v / %+v", m.ID, seed, multiplier, err, plan)
				}
				current := map[uint32]int{}
				total := 0
				for _, count := range plan.Quota {
					if count.SceneID >= 101 && count.SceneID <= 115 {
						if !allowed[count.SceneID] {
							t.Fatalf("invalid transformation %+v", count)
						}
						current[count.SceneID] = count.Quantity
						total += count.Quantity
					}
					if m.ID == 411 && count.SceneID == 24 {
						current[24] = count.Quantity
					}
				}
				lo, hi := 3, 6
				if hasBossTransformations(m, Options{BossActive: true}) {
					lo, hi = 2, 3
				}
				if m.ID == 411 {
					lo, hi = 2, 3
					if current[24] < 2 || current[24] > 3 {
						t.Fatalf("bad fork count: %v", current)
					}
				}
				if total < lo || total > hi {
					t.Fatalf("wrong whole-map total %d for %+v", total, m)
				}
				if fixed != nil && !reflect.DeepEqual(fixed, current) {
					t.Fatalf("field multiplier changed protected total: %v -> %v", fixed, current)
				}
				fixed = current
			}
			if !reflect.DeepEqual(original, m.BaseQuota) {
				t.Fatal("input quota mutated")
			}
		}
	}
}

func TestQQT4ScopedChoicesCoverSevenTypesWithoutModuloBias(t *testing.T) {
	// 2^32 = 7*613566756 + 4. Reject all four tail values; zero is accepted.
	values := []uint32{4294967292, 4294967293, 4294967294, 4294967295, 0, 1, 2, 3, 4, 5, 6}
	i := 0
	next := func() uint32 { value := values[i]; i++; return value }
	for want := uint32(0); want < 7; want++ {
		if got := scopedSupplyBounded(next, 7); got != want {
			t.Fatalf("choice=%d want=%d", got, want)
		}
	}
	if i != len(values) {
		t.Fatalf("tail not rejected: consumed %d", i)
	}
	counts := map[uint32]int{}
	totals := map[int]bool{}
	repeated := false
	draws := 0
	for seed := uint32(1); seed <= 8192; seed++ {
		quota := ApplyScopedSupply(Map{ID: 301, Family: "snow"}, seed, nil)
		total := 0
		for _, c := range quota {
			counts[c.SceneID] += c.Quantity
			total += c.Quantity
			draws += c.Quantity
			if c.Quantity > 1 {
				repeated = true
			}
		}
		totals[total] = true
		if !reflect.DeepEqual(quota, ApplyScopedSupply(Map{ID: 301, Family: "snow"}, seed, nil)) {
			t.Fatal("seed not deterministic")
		}
	}
	if len(counts) != 7 || len(totals) != 4 || !repeated {
		t.Fatalf("missing seven-way/total/repeated coverage: %v %v %v", counts, totals, repeated)
	}
	for id, count := range counts {
		if count*7 < draws*9/10 || count*7 > draws*11/10 {
			t.Fatalf("scene %d distribution %d/%d", id, count, draws)
		}
	}
	t.Logf("%d draws across seven IDs: %v", draws, counts)
}

func TestQQT4ScopedSupplyLeavesNonTargetQuotaUntouched(t *testing.T) {
	input := []Count{{1, 7}, {115, 4}, {24, 1}}
	for _, m := range []Map{{ID: 410, Family: "mine"}, {ID: 212, Family: "town"}, {ID: 901, Family: "pig"}} {
		before := append([]Count(nil), input...)
		if got := ApplyScopedSupply(m, 7, input); !reflect.DeepEqual(got, before) || !reflect.DeepEqual(input, before) {
			t.Fatalf("out-of-scope input changed: %+v", m)
		}
	}
}

func TestQQT4ScopedConcurrentPlansPreserveInputAndDigest(t *testing.T) {
	m := Map{ID: 104, Family: "field", NativeRule: 1, HiddenCapacity: 8, BossAvailable: true,
		QuantityMultiplier: 2, BaseQuota: []Count{{1, 8}, {2, 8}, {3, 8}, {4, 8}, {115, 6}, {24, 9}}}
	input := append([]Count(nil), m.BaseQuota...)
	const seeds = 128
	var expected [seeds][32]byte
	for seed := range seeds {
		p, err := Build(m, Options{ItemSeed: uint32(seed + 1), Participants: 4, BossActive: true})
		if err != nil {
			t.Fatal(err)
		}
		expected[seed] = p.Digest
	}
	errors := make(chan string, 8)
	var workers sync.WaitGroup
	for range 8 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for seed := range seeds {
				p, err := Build(m, Options{ItemSeed: uint32(seed + 1), Participants: 4, BossActive: true})
				if err != nil || p.Digest != expected[seed] || p.Validate() != nil {
					errors <- "parallel plan changed digest/conservation"
					return
				}
			}
		}()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	if !reflect.DeepEqual(input, m.BaseQuota) {
		t.Fatal("parallel plans mutated shared input")
	}
}
