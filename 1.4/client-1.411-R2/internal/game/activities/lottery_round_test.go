package activities

import "testing"

func TestRoundPoolUsesExactRemainingWeights(t *testing.T) {
	l := *DefaultConfigs()[1].Lottery
	l.Prizes[3].UniquePerRound = true
	remainingWeight := l.TotalWeight() - l.Prizes[3].Weight
	won := map[string]bool{l.Prizes[3].ID: true}
	pool := l.RoundPool(won)
	if pool.TotalWeight() != remainingWeight {
		t.Fatal(pool)
	}
	counts := map[string]uint32{}
	for value := uint32(0); value < pool.TotalWeight(); value++ {
		p, guaranteed, err := l.RoundPrizeAt(value, 0, false, won)
		if err != nil || guaranteed || p.ID == l.Prizes[3].ID {
			t.Fatal(p, guaranteed, err)
		}
		counts[p.ID]++
	}
	for _, p := range pool.Prizes {
		if counts[p.ID] != p.Weight {
			t.Fatal(p, counts)
		}
	}
	if _, _, err := l.RoundPrizeAt(remainingWeight, 0, false, won); err == nil {
		t.Fatal("accepted out-of-pool value")
	}
	if l.RoundComplete(map[string]bool{}) || !l.RoundComplete(won) {
		t.Fatal("wrong completion rule")
	}
	l.Prizes[3].UniquePerRound = false
	if l.RoundComplete(won) || l.RoundPool(won).TotalWeight() != 10000 {
		t.Fatal("repeat prize excluded")
	}
}

func TestRoundPityCannotDuplicateExcludedPrize(t *testing.T) {
	l := *DefaultConfigs()[1].Lottery
	for i := range l.Prizes {
		if l.Prizes[i].ID == l.RarePrizeID {
			l.Prizes[i].UniquePerRound = true
		}
	}
	p, guaranteed, err := l.RoundPrizeAt(0, 199, false, nil)
	if err != nil || !guaranteed || p.ID != l.RarePrizeID {
		t.Fatal(p, guaranteed, err)
	}
	p, guaranteed, err = l.RoundPrizeAt(0, 199, false, map[string]bool{l.RarePrizeID: true})
	if err != nil || guaranteed || p.ID == l.RarePrizeID {
		t.Fatal(p, guaranteed, err)
	}
}
