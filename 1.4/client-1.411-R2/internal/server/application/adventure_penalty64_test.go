package application

import (
	"math"
	"qqtang/internal/protocol/game"
	"testing"
)

func TestAdventurePenaltyUsesFullBalanceAndWideProduct(t *testing.T) {
	if got := subtractAdventurePenalty(4_500_097_925, 1000, 60); got != 4_500_037_925 {
		t.Fatalf("courage deduction truncated the balance: %d", got)
	}
	// A product inside the raised cap subtracts the exact 64-bit amount.
	if got := subtractAdventurePenalty(game.MaxAdventureExperience, 1_000_000, 1000); got != game.MaxAdventureExperience-1_000_000_000 {
		t.Fatalf("courage deduction truncated the raised cap: %d", got)
	}
	// Products beyond the whole cap..debt span must rely on the uint64 compare
	// instead of wrapping; the span now starts at 10^13.
	if got := subtractAdventurePenalty(game.MaxAdventureExperience, math.MaxUint32, 3000); got != game.MinAdventureExperience {
		t.Fatalf("large deduction wrapped: %d", got)
	}
	if got := subtractAdventurePenalty(4_500_097_925, 1000, 100); got != 4_499_997_925 {
		t.Fatalf("hundredfold penalty truncated the balance: %d", got)
	}
	if got := subtractAdventurePenalty(game.MaxAdventureExperience, math.MaxUint32, 100000); got != game.MinAdventureExperience {
		t.Fatalf("hundredfold penalty overflowed instead of saturating at the signed minimum: %d", got)
	}
}
