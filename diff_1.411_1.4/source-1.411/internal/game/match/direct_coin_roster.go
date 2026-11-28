package match

import "sort"

// DirectCoinRecipient is a frozen account/slot binding, not live membership.
type DirectCoinRecipient struct {
	UIN         uint32
	PlayerID    uint16
	EventGameID uint32
}

func (b *CompetitiveBattle) DirectCoinRoster() []DirectCoinRecipient {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.freezeDirectCoinSharesLocked()
	if !b.teamCoinFrozen || b.teamCoinPool == 0 {
		return nil
	}
	var out []DirectCoinRecipient
	for _, p := range b.participants {
		if _, ok := b.teamCoinShares[p.PlayerID]; ok {
			out = append(out, DirectCoinRecipient{UIN: p.UIN, PlayerID: p.PlayerID, EventGameID: b.gameID})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PlayerID < out[j].PlayerID })
	return out
}

func (b *AdventureBattle) DirectCoinRoster() []DirectCoinRecipient {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.moneyPolicy == nil || b.moneyPolicy.DirectAmount() == 0 || b.clearTimeViolated || b.stageCompletedAt.IsZero() {
		return nil
	}
	var out []DirectCoinRecipient
	for _, r := range b.finalVictoryPlayers {
		p := r.Participant
		if r.Won && p.UIN != 0 && b.initialRewardParticipants[p.PlayerID] == p.UIN {
			out = append(out, DirectCoinRecipient{UIN: p.UIN, PlayerID: p.PlayerID, EventGameID: b.wireStageGameID})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PlayerID < out[j].PlayerID })
	return out
}
