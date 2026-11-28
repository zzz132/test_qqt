package petegg

import "testing"

func TestSupplementExactDistributionAndCounts(t *testing.T) {
	want := map[Reward]int{{}: 70, {26002, 1}: 8, {26003, 1}: 5, {26004, 1}: 2, {26010, 2}: 1, {26009, 1}: 2, {26005, 1}: 7, {26006, 1}: 4, {26007, 1}: 1}
	got := map[Reward]int{}
	for i := uint32(0); i < 100; i++ {
		r := Supplement(i)
		if !r.Valid() {
			t.Fatal(r)
		}
		got[r]++
	}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for r, n := range want {
		if got[r] != n {
			t.Fatalf("%+v: got %d want %d", r, got[r], n)
		}
	}
	for _, r := range []Reward{{0, 1}, {26010, 1}, {26002, 2}, {34990, 1}, {28047, 2}} {
		if r.Valid() {
			t.Fatalf("accepted invalid %+v", r)
		}
	}
}
