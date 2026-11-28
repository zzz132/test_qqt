package itemdelivery

import (
	"reflect"
	"testing"
)

func TestBrawlOpeningQuotaIndependentOfParticipants(t *testing.T) {
	m := testMap(1018, "match", 4, 30)
	for seed := uint32(1); seed <= 512; seed++ {
		full, err := Build(m, Options{seed, 8, false})
		if err != nil {
			t.Fatal(err)
		}
		for players := 1; players <= 8; players++ {
			lo, hi := BrawlTotalRange(players)
			if lo != 75 || hi != 97 {
				t.Fatal(lo, hi)
			}
			p, err := Build(m, Options{seed, players, false})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(p.Quota, full.Quota) || !reflect.DeepEqual(p.Hidden, full.Hidden) || !reflect.DeepEqual(p.Pending, full.Pending) {
				t.Fatal("room size changed initial supply")
			}
			q := countMap(p.Quota)
			transforms := 0
			for id, n := range q {
				if isTransformation(id) {
					transforms += n
					if BrawlGroup(id) != 0 {
						t.Fatal("unexpected form", id)
					}
				}
			}
			if transforms < 2 || transforms > 3 {
				t.Fatal("initial forms", transforms)
			}
			hiddenForms := 0
			for _, c := range p.Hidden {
				if isTransformation(c.SceneID) {
					hiddenForms += c.Quantity
				}
			}
			if hiddenForms != transforms {
				t.Fatal("opening forms deferred to bird")
			}
			for _, r := range []Range{{1, 17, 23}, {2, 18, 23}, {3, 19, 25}, {6, 3, 3}, {7, 2, 2}, {8, 3, 3}, {25, 3, 3}, {23, 3, 3}, {27, 3, 3}, {5, 1, 3}, {4, 1, 3}} {
				if q[r.SceneID] < r.Minimum || q[r.SceneID] > r.Maximum {
					t.Fatal(r, q)
				}
			}
			if p.Validate() != nil || sumCounts(p.Quota) < 75 || sumCounts(p.Quota) > 97 {
				t.Fatal("invalid conserved plan")
			}
		}
	}
}

func TestOverflowSmallPassesPreserveQuotaAndOrdinaryCapacity(t *testing.T) {
	counts := map[int]int{}
	for seed := uint32(1); seed <= 64; seed++ {
		p, err := Build(testMap(1018, "match", 4, 30), Options{seed, 8, false})
		if err != nil {
			t.Fatal(err)
		}
		q, err := NewQueue(p, "small-passes")
		if err != nil {
			t.Fatal(err)
		}
		landed := map[uint32]bool{}
		for now := uint32(150000); len(landed) < len(p.Pending); now += 30000 {
			// A saturated ordinary budget defers every initial overflow item.
			if b, err := q.BeginPass(now, freeTestCells(64), 40, false); err != nil || b != nil {
				t.Fatal("recycle priority bypassed", b, err)
			}
			b, err := q.BeginPass(now, freeTestCells(64), 0, false)
			if err != nil || b == nil || len(b.Targets) < 1 || len(b.Targets) > 2 {
				t.Fatalf("overflow pass: %+v %v", b, err)
			}
			counts[len(b.Targets)]++
			for _, target := range b.Targets {
				if landed[target.Ordinal] {
					t.Fatal("landed item was generated again")
				}
				landed[target.Ordinal] = true
			}
			if _, err = q.FinishPass(b.PassKey, finishedIDs(b)); err != nil {
				t.Fatal(err)
			}
			// A restored authority has exactly the same next pass and budget.
			copy, err := Restore(q.Checkpoint())
			if err != nil {
				t.Fatal(err)
			}
			q = copy
			if now > 3000000 {
				t.Fatal("initial quota never drained")
			}
		}
		if b, err := q.BeginPass(4000000, freeTestCells(64), 40, false); err != nil || b != nil {
			t.Fatal("exhausted quota restarted")
		}
		assertStateConserved(t, q)
	}
	if counts[1] == 0 || counts[2] == 0 {
		t.Fatal("overflow count does not vary between one and two")
	}
}
