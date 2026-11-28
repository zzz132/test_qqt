package activities

// RoundPool preserves configured integer weights; only this account's exhausted
// unique prizes are excluded. PrizeAt samples against TotalWeight, not 10000.
func (l LotteryRule) RoundPool(won map[string]bool) LotteryRule {
	pool := l
	pool.Prizes = nil
	for _, p := range l.Prizes {
		if !p.UniquePerRound || !won[p.ID] {
			pool.Prizes = append(pool.Prizes, p)
		}
	}
	return pool
}

func (l LotteryRule) TotalWeight() uint32 {
	var n uint32
	for _, p := range l.Prizes {
		n += p.Weight
	}
	return n
}

func (l LotteryRule) HasUniquePrizes() bool {
	for _, p := range l.Prizes {
		if p.UniquePerRound {
			return true
		}
	}
	return false
}

func (l LotteryRule) RoundComplete(won map[string]bool) bool {
	found := false
	for _, p := range l.Prizes {
		if p.UniquePerRound {
			found = true
			if !won[p.ID] {
				return false
			}
		}
	}
	return found
}

func (l LotteryRule) RoundPrizeAt(value uint32, draws uint64, obtained bool, won map[string]bool) (Prize, bool, error) {
	pool := l.RoundPool(won)
	if value >= pool.TotalWeight() {
		return Prize{}, false, ErrInvalid
	}
	// A GM may retarget pity to a unique prize already won in this round.
	// Never override its exclusion; the original period pity state is retained.
	for _, p := range l.Prizes {
		if p.ID == l.RarePrizeID && p.UniquePerRound && won[p.ID] {
			obtained = true
		}
	}
	return pool.PrizeAt(value, draws, obtained)
}
