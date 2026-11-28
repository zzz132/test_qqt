package itemdelivery

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func countMap(items []Count) map[uint32]int {
	result := map[uint32]int{}
	for _, item := range items {
		result[item.SceneID] += item.Quantity
	}
	return result
}
func sumCounts(items []Count) int {
	n := 0
	for _, item := range items {
		n += item.Quantity
	}
	return n
}
func testMap(id uint32, family string, rule uint32, capacity int) Map {
	return Map{ID: id, Family: family, NativeRule: rule, HiddenCapacity: capacity, BossAvailable: true}
}

func TestWorkbookExactRangesAndCorrectedTotals(t *testing.T) {
	tests := []struct {
		m                Map
		cell             string
		ranges           []Range
		lo, hi, blo, bhi int
	}{
		{testMap(905, "pig", 1, 65), "C7", []Range{{115, 2, 4}, {24, 1, 2}, {23, 2, 3}, {25, 1, 2}, {27, 2, 4}, {1, 8, 10}, {2, 8, 10}, {3, 8, 10}, {6, 2, 4}, {7, 2, 4}, {8, 2, 4}, {5, 1, 3}, {4, 1, 2}}, 40, 62, 70, 104},
		{testMap(1018, "match", 4, 34), "C8", []Range{{1, 17, 23}, {2, 18, 23}, {3, 19, 25}, {6, 3, 3}, {7, 2, 2}, {8, 3, 3}, {25, 3, 3}, {23, 3, 3}, {27, 3, 3}, {5, 1, 3}, {4, 1, 3}, {101, 2, 3}}, 75, 97, 137, 176},
		{testMap(212, "town", 1, 71), "C9", []Range{{1, 10, 10}, {2, 9, 10}, {3, 10, 10}, {6, 5, 5}, {7, 5, 5}, {8, 4, 5}, {25, 2, 2}, {23, 5, 5}, {4, 1, 2}}, 51, 54, 94, 99},
	}
	for _, tt := range tests {
		t.Run(tt.cell, func(t *testing.T) {
			cell, ranges := WorkbookRanges(tt.m)
			if cell != tt.cell || !reflect.DeepEqual(ranges, tt.ranges) {
				t.Fatalf("wrong workbook table %s: %+v", cell, ranges)
			}
			lo, hi, blo, bhi := 0, 0, 0, 0
			for _, r := range ranges {
				lo += r.Minimum
				hi += r.Maximum
				factor := 1
				if BossDoubles(r.SceneID) {
					factor = 2
				}
				blo += r.Minimum * factor
				bhi += r.Maximum * factor
			}
			if lo != tt.lo || hi != tt.hi || blo != tt.blo || bhi != tt.bhi {
				t.Fatalf("totals %d..%d boss %d..%d", lo, hi, blo, bhi)
			}
		})
	}
	for _, id := range []uint32{201, 211, 214, 217} {
		if cell, _ := WorkbookRanges(testMap(id, "town", 1, 60)); cell != "" {
			t.Fatalf("unrequested town map %d changed", id)
		}
	}
	for _, id := range []uint32{212, 216} {
		if cell, _ := WorkbookRanges(testMap(id, "town", 1, 71)); cell != "C9" {
			t.Fatalf("new year %d missing", id)
		}
	}
	for _, id := range []uint32{4, 5, 23, 24, 25, 27, 81, 82, 115, 150, 161} {
		if BossDoubles(id) {
			t.Fatalf("non-stat %d doubled", id)
		}
	}
}

func TestWorkbookAuditedMapMultiSeedConservation(t *testing.T) {
	var fixture struct {
		Maps []struct {
			ID       uint32 `json:"id"`
			Family   string `json:"family"`
			Rule     uint32 `json:"native_rule"`
			Capacity int    `json:"hidden_cells"`
			Boss     int    `json:"boss_candidates"`
		}
	}
	data, err := os.ReadFile("testdata/audited-map-capacities.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	checked, normalMax, bossMax := 0, 0, 0
	for _, f := range fixture.Maps {
		m := testMap(f.ID, f.Family, f.Rule, f.Capacity)
		m.BossAvailable = f.Boss > 0
		cell, ranges := WorkbookRanges(m)
		if cell == "" {
			continue
		}
		checked++
		for seed := uint32(1); seed <= 512; seed++ {
			for _, players := range []int{1, 2, 5, 6, 8} {
				for _, boss := range []bool{false, true} {
					if boss && (!m.BossAvailable || players >= 6) {
						continue
					}
					o := Options{seed, players, boss}
					p, err := Build(m, o)
					if err != nil {
						t.Fatalf("map %d players %d seed %d boss %v: %v", m.ID, players, seed, boss, err)
					}
					again, err := Build(m, o)
					if err != nil || !reflect.DeepEqual(p, again) {
						t.Fatal("same input changed plan")
					}
					if err = p.Validate(); err != nil {
						t.Fatal(err)
					}
					if sumCounts(p.Hidden) > m.HiddenCapacity || sumCounts(p.Hidden)+len(p.Pending) != sumCounts(p.Quota) {
						t.Fatal("capacity or conservation failed")
					}
					counts := countMap(p.Quota)
					if cell == "C8" {
						forms := 0
						for id, n := range counts {
							if isTransformation(id) {
								forms += n
								delete(counts, id)
							}
						}
						counts[101] = forms
					}
					if len(counts) != len(ranges) {
						t.Fatal("unrequested item or missing item")
					}
					for _, r := range ranges {
						factor := 1
						if boss && BossDoubles(r.SceneID) {
							factor = 2
						}
						n := counts[r.SceneID]
						minimum := r.Minimum
						if n < minimum*factor || n > r.Maximum*factor || n%factor != 0 {
							t.Fatalf("map %d scene %d invalid quota %d", m.ID, r.SceneID, n)
						}
					}
					if boss && len(p.Pending) > bossMax {
						bossMax = len(p.Pending)
					}
					if !boss && len(p.Pending) > normalMax {
						normalMax = len(p.Pending)
					}
				}
			}
		}
	}
	if checked != 53 {
		t.Fatalf("map coverage %d, expected 53", checked)
	}
	// Brawl's largest quota is 97 on a 30-cell map: 67 managed items.
	// The native fixed array is exposed as a rolling window of at most 64.
	if normalMax > 67 || bossMax > 39 {
		t.Fatalf("unexpected overflow maxima %d/%d", normalMax, bossMax)
	}
	t.Logf("53 audited workbook maps x 512 seeds x 5 ordinary player counts; eligible Boss maps x 3 player counts. Observed overflow normal=%d Boss=%d; configured bounds 67 and 39.", normalMax, bossMax)
}

func TestWorkbookBossOnlySixTypesAndNoSyntheticSoccerItems(t *testing.T) {
	m := testMap(11, "water", 1, 38)
	m.BaseQuota = []Count{{1, 8}, {2, 8}, {3, 8}, {6, 2}, {7, 2}, {8, 2}, {4, 1}, {5, 2}, {24, 1}, {81, 1}}
	p, err := Build(m, Options{123, 5, true})
	if err != nil {
		t.Fatal(err)
	}
	got := countMap(p.Quota)
	for _, count := range m.BaseQuota {
		if count.SceneID == 24 {
			if got[24] < 2 || got[24] > 3 {
				t.Fatalf("final Water11 fork supply = %d, want 2..3", got[24])
			}
			continue
		}
		if count.SceneID >= 6 && count.SceneID <= 8 {
			if got[count.SceneID] < 3 || got[count.SceneID] > 7 {
				t.Fatalf("final max-stat scene %d = %d, want 3..7", count.SceneID, got[count.SceneID])
			}
			continue
		}
		want := count.Quantity
		if BossDoubles(count.SceneID) {
			want *= 2
		}
		if got[count.SceneID] != want {
			t.Fatalf("scene %d got %d want %d", count.SceneID, got[count.SceneID], want)
		}
	}
	soccer := testMap(701, "bomb", 2, 0)
	p, err = Build(soccer, Options{1, 5, true})
	if err != nil || len(p.Quota) != 0 || len(p.Pending) != 0 {
		t.Fatal("zero-table soccer invented items")
	}
}

func TestWorkbookExtremeCapacityAndNegativeInputs(t *testing.T) {
	for capacity := 0; capacity <= 195; capacity++ {
		// Keep this exact 65-item boundary independent of the four-family
		// BOSS max-stat supply, which has its own extreme-capacity tests.
		m := testMap(211, "town", 1, capacity)
		m.BaseQuota = []Count{{1, 32}, {4, 1}}
		p, err := Build(m, Options{1, 2, true})
		if capacity == 0 {
			if err == nil {
				t.Fatal("65-item overflow accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if sumCounts(p.Hidden)+len(p.Pending) != 65 || len(p.Pending) > 64 {
			t.Fatal("extreme capacity lost item")
		}
	}
	m := testMap(905, "pig", 1, 65)
	invalid := []Options{{0, 2, false}, {1, 0, false}, {1, 9, false}, {1, 6, true}, {1, 8, true}}
	for _, o := range invalid {
		if _, err := Build(m, o); err == nil {
			t.Fatalf("invalid options accepted %+v", o)
		}
	}
	noBoss := m
	noBoss.BossAvailable = false
	if _, err := Build(noBoss, Options{1, 2, true}); err == nil {
		t.Fatal("synthetic Boss accepted")
	}
	for _, items := range [][]Count{{{1, 0}}, {{1, -1}}, {{1, 32768}}, {{1, 16384}}, {{1, 1}, {1, 1}}, {{20007, 1}}, {{149, 1}}, {{150, 1}}} {
		bad := testMap(11, "water", 1, 38)
		bad.BaseQuota = items
		if _, err := Build(bad, Options{1, 2, true}); err == nil {
			t.Fatalf("invalid count accepted %+v", items)
		}
	}
	p, err := Build(m, Options{7, 2, true})
	if err != nil {
		t.Fatal(err)
	}
	p.Hidden[0].Quantity++
	p.Digest = planDigest(p)
	if p.Validate() == nil {
		t.Fatal("per-scene conservation defect accepted")
	}
	p, err = Build(m, Options{7, 2, true})
	if err != nil {
		t.Fatal(err)
	}
	p.Pending[0].SceneID = 20007
	p.Digest = planDigest(p)
	if p.Validate() == nil {
		t.Fatal("foreign scene accepted")
	}
}
