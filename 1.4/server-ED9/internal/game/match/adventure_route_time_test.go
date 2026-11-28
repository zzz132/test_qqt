package match

import (
	"testing"
	"time"

	"qqtang/internal/game/adventurereward"
)

func TestRouteJourneyAuthoritativeClockAcrossStagesAndFreshMatch(t *testing.T) {
	party := []AdventureParticipant{{UIN: 1, PlayerID: 1, TeamID: 1}}
	battle, err := NewAdventureBattle(7, 1800, 1, party)
	if err != nil {
		t.Fatal(err)
	}
	policy := adventurereward.ForMap(1800, 0, "2026-10-24")
	if err = battle.SetCourageRewardPolicy(policy); err != nil {
		t.Fatal(err)
	}
	// Deterministic server-owned timestamps, never a client GAME_OVER.Time.
	start := time.Now().Add(-12 * time.Minute)
	battle.startedAt, battle.stageStartedAt = start, start
	if err = battle.AdvanceStage(1801, 1, party); err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStage(1802, 1, party); err != nil {
		t.Fatal(err)
	}
	if battle.startedAt != start || battle.CourageRewardPolicy() != policy || battle.stageClockGeneration != 3 {
		t.Fatal("stage transition changed the original match clock/route")
	}
	battle.concludedAt = start.Add(12*time.Minute + time.Millisecond)
	if elapsed := battle.ElapsedMilliseconds(); elapsed != 720_001 || adventurereward.JourneyTimePercent(policy.RouteID, elapsed) != 200 {
		t.Fatal("multi-stage journey was timed as one stage", elapsed)
	}
	for range 3 {
		if battle.ElapsedMilliseconds() != 720_001 {
			t.Fatal("settlement/loot delay extended the frozen endpoint")
		}
	}
	next, err := NewAdventureBattle(8, 1800, 1, party)
	if err != nil {
		t.Fatal(err)
	}
	if err = next.SetCourageRewardPolicy(policy); err != nil {
		t.Fatal(err)
	}
	if elapsed := next.ElapsedMilliseconds(); elapsed >= 40_000 || adventurereward.JourneyTimePercent(policy.RouteID, elapsed) == 200 {
		t.Fatal("next match inherited a previous match duration", elapsed)
	}
}

func TestRouteJourneyClockMissingRollbackQuantizationAndMidnight(t *testing.T) {
	start := time.Date(2026, 10, 24, 15, 55, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		from, end   time.Time
		ms, percent uint32
	}{
		{"missing_start_after_recovery", time.Time{}, start.Add(time.Hour), 0, 100},
		{"clock_rollback", start, start.Add(-time.Second), 1, 140},
		{"exact_threshold", start, start.Add(12 * time.Minute), 720_000, 100},
		{"sub_millisecond_not_proven", start, start.Add(12*time.Minute + 999*time.Microsecond), 720_000, 100},
		{"proven_millisecond_over_across_midnight", start, start.Add(12*time.Minute + time.Millisecond), 720_001, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &AdventureBattle{startedAt: tc.from, concludedAt: tc.end}
			ms := b.ElapsedMilliseconds()
			if ms != tc.ms || adventurereward.JourneyTimePercent(13, ms) != tc.percent {
				t.Fatal(ms, tc)
			}
		})
	}
}
