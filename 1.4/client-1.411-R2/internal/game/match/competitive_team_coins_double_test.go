package match

import "testing"

func TestCompetitiveDirectCoinsDoubleOverflowBoundAndEventRollback(t *testing.T) {
	const limit = ^uint32(0) / 2
	if _, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, directCoinPlayers(), CompetitiveRuleConfig{TeamCoinsDirect: true, TeamCoinPool: limit + 1}); err == nil {
		t.Fatal("doubled unrepresentable pool accepted")
	}
	b := directCoinBossBattle(t, limit)
	if _, err := b.RecordBossCoinEvent(30001, "overflow-after-bonus", 1); err == nil {
		t.Fatal("doubled event overflow accepted")
	}
	if b.teamCoinPotential != limit || b.teamBossCoinPending[30001] != 0 || len(b.teamBossCoinEvents[30001]) != 0 {
		t.Fatal("rejected event mutated escrow")
	}
	b.ConcludeTimeout()
	var sum uint64
	for _, share := range b.DirectCoinShares() {
		sum += uint64(share)
	}
	if sum != uint64(limit)*2 {
		t.Fatal("pool wrapped or multiplied twice", sum)
	}
	before := b.DirectCoinShares()
	b.ConcludeTimeout()
	for id, share := range before {
		if b.DirectCoinShares()[id] != share {
			t.Fatal("retry multiplied frozen share")
		}
	}
}
