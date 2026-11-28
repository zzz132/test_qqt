package match

import (
	"testing"
	"time"
)

func TestConcludedClockExcludesLootAndDeliveryDelays(t *testing.T) {
	battle, err := NewCompetitiveBattleWithRuleConfig(1, 11, 1, []CompetitiveParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 1, TeamID: 2}}, CompetitiveRuleConfig{})
	if err != nil {
		t.Fatal(err)
	}
	battle.startedAt = time.Now().Add(-20 * time.Second)
	if _, err := battle.RecordDeath(2); err != nil {
		t.Fatal(err)
	}
	// Move the frozen interval into the past without sleeping in this test.
	battle.startedAt = battle.startedAt.Add(-time.Minute)
	battle.concludedAt = battle.concludedAt.Add(-time.Minute)
	if ms := battle.ElapsedMilliseconds(); ms < 19000 || ms > 21000 {
		t.Fatalf("concluded elapsed includes delivery delay: %d", ms)
	}
}
