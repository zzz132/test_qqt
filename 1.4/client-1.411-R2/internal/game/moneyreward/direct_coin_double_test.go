package moneyreward

import "testing"

func TestAdventureDirectDoubleUsesOriginalRoundCapAndExcludesOldPolicies(t *testing.T) {
	p := Adventure{N: 8, CoinValue: 500, RoundLimit: 5000, DailyLimit: 50000}
	if got := p.DirectAmount(); got != 8000 {
		t.Fatalf("4000 nominal doubled to %d", got)
	}
	p.RoundLimit = 1000
	if got := p.DirectAmount(); got != 2000 {
		t.Fatalf("original round cap was not doubled: %d", got)
	}
	p.RoundLimit = 100000
	if p.DirectAmount() != 8000 {
		t.Fatal("largest valid direct amount")
	}
	for _, invalid := range []Adventure{{Ground: true, N: 8, CoinValue: 500, RoundLimit: 5000, DailyLimit: 50000}, {N: 8, RoundLimit: 5000, DailyLimit: 50000}, {N: 9, CoinValue: 500, RoundLimit: 5000, DailyLimit: 50000}} {
		if invalid.DirectAmount() != 0 {
			t.Fatal("historical/invalid policy acquired a direct award", invalid)
		}
	}
}
