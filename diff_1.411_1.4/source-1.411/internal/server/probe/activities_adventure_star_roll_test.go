package probe

import (
	"qqtang/internal/game/activities"
	"testing"
	"time"
)

func TestAdventureStarIndependentHumanRolls(t *testing.T) {
	for _, tc := range []struct {
		name  string
		n     int
		bps   uint32
		qty   int
		draws []uint32
		want  int
	}{
		{"zero", 0, 10000, 2, nil, 0}, {"one", 1, 10000, 2, []uint32{9999}, 2},
		{"many", 3, 10000, 2, []uint32{0, 5000, 9999}, 6},
		{"40 boundary", 3, 4000, 1, []uint32{3999, 4000, 9999}, 1},
		{"80 boundary", 3, 8000, 1, []uint32{7999, 8000, 0}, 2},
		{"zero chance", 2, 0, 2, []uint32{0, 9999}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got := adventureStarDropQuantity(tc.n, tc.bps, tc.qty, func(n uint32) uint32 {
				if n != 10000 {
					t.Fatal(n)
				}
				v := tc.draws[calls]
				calls++
				return v
			})
			if got != tc.want || calls != tc.n {
				t.Fatalf("got %d calls %d", got, calls)
			}
		})
	}
}
func TestAdventureStarWeekendUsesConfiguredTotal(t *testing.T) {
	q := uint32(2)
	d := activities.DropRule{Quantity: 2, WeekendQuantities: activities.WeekendQuantities{SaturdayQuantity: &q, SundayQuantity: &q}}
	for _, day := range []int{20, 21, 22} {
		at := time.Date(2026, 11, day, 12, 0, 0, 0, activities.Beijing)
		got := adventureStarDropQuantity(2, 10000, int(d.QuantityAt(at)), func(uint32) uint32 { return 0 })
		if got != 4 {
			t.Fatalf("day%d got%d", day, got)
		}
	}
}
