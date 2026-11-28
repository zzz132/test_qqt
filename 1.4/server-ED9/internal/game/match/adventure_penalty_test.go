package match

import (
	"testing"
	"time"
)

func TestAdventurePenaltyStrictBoundaries(t *testing.T) {
	for _, tc := range []struct{ ms, want uint32 }{
		{35000, 0}, {34999, 1}, {30000, 1}, {29999, 10}, {25000, 10}, {24999, 20},
		{20000, 20}, {19999, 30}, {15000, 30}, {14999, 40}, {10000, 40}, {9999, 50}, {5000, 50}, {4999, 60}, {1, 60},
	} {
		if got := AdventureExperiencePenaltyMultiplier(tc.ms); got != tc.want {
			t.Fatalf("XP %dms = %d, want %d", tc.ms, got, tc.want)
		}
	}
	for _, tc := range []struct{ ms, want uint32 }{{0, 0}, {11000, 0}, {10999, 1}, {9000, 1}, {8999, 10}, {7000, 10}, {6999, 30}, {5001, 30}, {5000, 100}, {4999, 100}, {1, 100}} {
		if got := AdventureCouragePenaltyMultiplier(tc.ms); got != tc.want {
			t.Fatalf("courage %dms = %d, want %d", tc.ms, got, tc.want)
		}
	}
	for _, tc := range []struct{ ms, want uint32 }{
		{1, 30}, {39999, 30}, {40000, 100}, {40001, 100}, {60000, 100}, {60001, 100},
		{599999, 100}, {600000, 100}, {600001, 100},
		{1499999, 100}, {1500000, 100}, {1500001, 100},
		{2999999, 100}, {3000000, 100}, {3000001, 100},
		{4799999, 100}, {4800000, 100}, {4800001, 100}, {^uint32(0), 100},
	} {
		if got := AdventureExperienceTimePercent(tc.ms); got != tc.want {
			t.Fatalf("XP time %dms = %d%%, want %d%%", tc.ms, got, tc.want)
		}
	}
}

func TestAdventureStageClockUsesWorstCompletedMapOnce(t *testing.T) {
	battle, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	battle.startedAt = now.Add(-40 * time.Second)
	battle.stageStartedAt = now.Add(-10 * time.Second)
	if _, err = battle.RecordNPCDeath(10); err != nil {
		t.Fatal(err)
	}
	first := battle.ShortestCompletedStageMilliseconds()
	if first < 10000 || first >= 11000 {
		t.Fatalf("first stage=%dms", first)
	}
	if err = battle.AdvanceStageWithRule(1650, 2, 1, 1, battle.Participants()); err != nil {
		t.Fatal(err)
	}
	battle.stageStartedAt = time.Now().Add(-6 * time.Second)
	if _, err = battle.RecordNPCDeath(10); err != nil {
		t.Fatal(err)
	}
	shortest := battle.ShortestCompletedStageMilliseconds()
	if shortest < 6000 || shortest >= 7000 || AdventureCouragePenaltyMultiplier(shortest) != 30 {
		t.Fatalf("worst stage=%dms", shortest)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	frozen := battle.ElapsedMilliseconds()
	battle.stageStartedAt = time.Now().Add(-time.Millisecond) // a replay cannot move the recorded endpoint
	battle.FreezeFinalDoorwayClock()
	if got := battle.ShortestCompletedStageMilliseconds(); got != shortest {
		t.Fatalf("replay changed map clock: %d -> %d", shortest, got)
	}
	if got := battle.ElapsedMilliseconds(); got != frozen {
		t.Fatalf("loot/replay changed whole clock: %d -> %d", frozen, got)
	}
	if _, err = battle.RemoveParticipant(1, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if !battle.FinalVictoryWon(1) {
		t.Fatal("disconnect during grace erased final winner")
	}
}

func TestAdventureDeathDoesNotInventCompletedStage(t *testing.T) {
	battle, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RecordDeath(1); err != nil {
		t.Fatal(err)
	}
	if got := battle.ShortestCompletedStageMilliseconds(); got != 0 {
		t.Fatalf("incomplete map was charged: %d", got)
	}
}
