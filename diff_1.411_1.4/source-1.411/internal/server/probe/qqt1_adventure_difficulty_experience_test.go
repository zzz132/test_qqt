package probe

import (
	"math"
	"testing"
)

func TestAdventureDifficultyExperienceHighTierPercentages(t *testing.T) {
	// All legacy levels are neutral; none can restore the retired multiplier.
	wants := []uint32{10000, 10000, 10000, 10000, 10000, 10000, 10000, 10000, 10000, 10000}
	for level, want := range wants {
		if got := adventureDifficultyExperience(10000, byte(level)); got != want {
			t.Errorf("difficulty %d: got %d, want %d", level, got, want)
		}
	}
}

func TestAdventureDifficultyExperienceRoundingAndBounds(t *testing.T) {
	for _, test := range []struct {
		name  string
		value uint32
		level byte
		want  uint32
	}{
		{"zero reward remains zero", 0, 9, 0},
		{"low difficulty keeps old floor", 3, 3, 4},
		{"level five keeps old floor", 3, 5, 5},
		{"level nine multiplies a small reward", 1, 9, 10},
		{"fractional final reward floors once", 11, 7, 36},
		{"level six fractional reward floors", 3, 6, 7},
		{"level eight fractional reward floors", 3, 8, 13},
		{"level eight percentage is retained", 1000, 8, 4400},
		{"large reward cannot wrap", math.MaxUint32, 9, math.MaxUint32},
		{"zero level preserves full range", math.MaxUint32, 0, math.MaxUint32},
		{"invalid level is unchanged", 1000, 10, 1000},
		{"invalid byte cannot loop or overflow", math.MaxUint32, 255, math.MaxUint32},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := adventureDifficultyExperience(test.value, test.level); got != test.value {
				t.Fatalf("got %d, want %d", got, test.value)
			}
		})
	}
}
