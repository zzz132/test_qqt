package match

import (
	"time"

	"qqtang/internal/game/moneyreward"
)

func (b *AdventureBattle) FinalLootWindowOpen(duration time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.finalVictoryPending && !b.concluded && time.Since(b.stageCompletedAt) < duration
}

// Pin once for the whole route, including later stages and deferred settlement.
func (b *AdventureBattle) PinMoneyPolicy(p moneyreward.Adventure) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.moneyPolicy == nil {
		b.moneyPolicy = &p
	}
}
func (b *AdventureBattle) MoneyPolicy() (moneyreward.Adventure, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.moneyPolicy == nil {
		return moneyreward.Adventure{}, false
	}
	return *b.moneyPolicy, true
}

// FinalCoinAward binds the route policy and Beijing accounting day to the
// server's objective, even when a recipient disconnects during the loot timer.
func (b *AdventureBattle) FinalCoinAward(playerID uint16, uin uint32) (moneyreward.Adventure, time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if uin == 0 || b.initialRewardParticipants[playerID] != uin || b.clearTimeViolated ||
		b.moneyPolicy == nil || b.moneyPolicy.DirectAmount() == 0 || b.stageCompletedAt.IsZero() {
		return moneyreward.Adventure{}, time.Time{}
	}
	for _, result := range b.finalVictoryPlayers {
		if result.Won && result.Participant.PlayerID == playerID && result.Participant.UIN == uin {
			return *b.moneyPolicy, b.stageCompletedAt
		}
	}
	return moneyreward.Adventure{}, time.Time{}
}
