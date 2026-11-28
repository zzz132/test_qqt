package match

import (
	"testing"
	"time"
)

func TestCompetitiveTerminalClockRetainsThirtySecondBoundary(t *testing.T) {
	for _, ms := range []uint32{29999, 30000, 30001} {
		for _, boss := range []bool{false, true} {
			players := []CompetitiveParticipant{{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 2}}
			rule := CompetitiveRuleConfig{}
			if boss {
				players[1].TeamID = 1
				rule = CompetitiveRuleConfig{Objective: CompetitiveObjectiveBoss, ConclusionPolicy: CompetitiveConclusionClientRule, TeamTopology: CompetitiveTeamsCooperative, BossID: "sailor", BossEntityIDs: []uint16{30001}}
			}
			b, err := NewCompetitiveBattleWithRuleConfig(1, 101, 1, players, rule)
			if err != nil {
				t.Fatal(err)
			}
			if boss {
				_, err = b.RecordBossDeath(30001)
			} else {
				_, err = b.RecordDeath(2)
			}
			if err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			b.startedAt = b.concludedAt.Add(-time.Duration(ms) * time.Millisecond)
			b.mu.Unlock()
			if got := b.ElapsedMilliseconds(); got != ms {
				t.Fatal(boss, ms, got)
			}
			// Moving wall-clock time into a simulated later settlement/pickup phase
			// cannot convert a 29.999s conclusion into an eligible 30s battle.
			b.mu.Lock()
			b.startedAt = b.startedAt.Add(-time.Minute)
			b.concludedAt = b.concludedAt.Add(-time.Minute)
			b.mu.Unlock()
			if got := b.ElapsedMilliseconds(); got != ms {
				t.Fatal("loot/settlement time counted", boss, ms, got)
			}
		}
	}
}
