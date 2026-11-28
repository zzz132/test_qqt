package match

import (
	"reflect"
	"testing"
	"time"
)

// These tests exercise the existing score-only API. Equal scores represent
// equal observable reports here; they do not invent an NPC instance ID or
// claim to distinguish one-instance retransmission from separate NPC deaths.
func newWebAnticheatCMatchBattle(t *testing.T, expectedNPCDeaths uint32) *AdventureBattle {
	t.Helper()
	battle, err := NewAdventureBattleWithStage(77, 1601, 9, expectedNPCDeaths, 1, []AdventureParticipant{
		{PlayerID: 1, RoleID: 1, TeamID: 1},
		{PlayerID: 2, RoleID: 2, TeamID: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return battle
}

type webAnticheatCMatchNPCSnapshot struct {
	npcDeathCount     uint32
	expectedNPCDeaths uint32
	stageCompleted    bool
	statistics        map[uint16]AdventurePlayerStatistics
}

func webAnticheatCMatchSnapshot(battle *AdventureBattle) webAnticheatCMatchNPCSnapshot {
	battle.mu.Lock()
	defer battle.mu.Unlock()
	snapshot := webAnticheatCMatchNPCSnapshot{
		npcDeathCount:     battle.npcDeathCount,
		expectedNPCDeaths: battle.expectedNPCDeaths,
		stageCompleted:    battle.stageCompleted,
		statistics:        make(map[uint16]AdventurePlayerStatistics, len(battle.statistics)),
	}
	for playerID, statistics := range battle.statistics {
		snapshot.statistics[playerID] = statistics
	}
	return snapshot
}

func webAnticheatCMatchAssertUnchanged(t *testing.T, battle *AdventureBattle, before webAnticheatCMatchNPCSnapshot) {
	t.Helper()
	if after := webAnticheatCMatchSnapshot(battle); !reflect.DeepEqual(after, before) {
		t.Errorf("NPC progress or participant statistics changed: after=%+v before=%+v", after, before)
	}
}

func webAnticheatCMatchSeedOtherStatistics(t *testing.T, battle *AdventureBattle) {
	t.Helper()
	for _, playerID := range []uint16{1, 2} {
		if err := battle.RecordPlayerRescue(playerID, uint32(playerID)+11); err != nil {
			t.Fatal(err)
		}
		recorded, err := battle.RecordPlayerItemPickup(AdventureItemPickup{
			PlayerID: playerID, ClientTime: 1000, ItemID: 30044, PosX: 20, PosY: 30,
		}, uint32(playerID)+17)
		if err != nil || !recorded {
			t.Fatalf("seed pickup for player %d: recorded=%t err=%v", playerID, recorded, err)
		}
	}
}

func TestWebAnticheatCMatchFinalDoorwayStopsNPCProgress(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 0)
	first, err := battle.RecordNPCDeath(37)
	if err != nil || !first.Recorded || first.DeathOrdinal != 1 || first.StageCompleted {
		t.Fatalf("legal pre-doorway NPC report: progress=%+v err=%v", first, err)
	}
	webAnticheatCMatchSeedOtherStatistics(t, battle)
	if resolution, err := battle.RecordDeath(2); err != nil || resolution.Concluded {
		t.Fatalf("one eliminated teammate must leave the battle active: resolution=%+v err=%v", resolution, err)
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil || len(transition.Survivors) != 1 || len(transition.SettledOut) != 1 {
		t.Fatalf("legal final doorway preparation: transition=%+v err=%v", transition, err)
	}
	// The production final-doorway handler freezes this state before it
	// returns its ACK/GAME_OVER plan to the later network-delivery phase.
	battle.FreezeFinalDoorwayClock()
	results, authoritative := battle.AuthoritativeFinalResults()
	if !authoritative || len(results) != 2 {
		t.Fatalf("final doorway did not establish authoritative results: results=%+v authoritative=%t", results, authoritative)
	}
	for _, result := range results {
		if !result.Won {
			t.Fatalf("final-doorway team victory changed: %+v", results)
		}
	}
	before := webAnticheatCMatchSnapshot(battle)
	want := AdventureNPCDeathProgress{
		DeathOrdinal: before.npcDeathCount, ExpectedDeaths: before.expectedNPCDeaths,
		StageCompleted: before.stageCompleted,
	}
	for report := 0; report < 2; report++ {
		progress, err := battle.RecordNPCDeath(37)
		if err != nil {
			t.Fatalf("late final-doorway report lost its successful no-op return: %v", err)
		}
		if progress != want {
			t.Errorf("late final-doorway report %d changed progress: got=%+v want=%+v", report+1, progress, want)
		}
		webAnticheatCMatchAssertUnchanged(t, battle, before)
	}
}

func TestWebAnticheatCMatchUnknownBeforeDoorwayCountsEqualReports(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 0)
	for ordinal := uint32(1); ordinal <= 3; ordinal++ {
		progress, err := battle.RecordNPCDeath(37)
		if err != nil || !progress.Recorded || progress.DeathOrdinal != ordinal ||
			progress.ExpectedDeaths != 0 || progress.StageCompleted || progress.NewlyCompleted {
			t.Fatalf("unknown-stage equal report %d: progress=%+v err=%v", ordinal, progress, err)
		}
	}
	if !battle.CanAdvanceStage() {
		t.Fatal("unknown legacy stage lost its existing doorway compatibility")
	}
	for playerID, statistics := range webAnticheatCMatchSnapshot(battle).statistics {
		if statistics.KillCount != 3 {
			t.Fatalf("equal reports were collapsed for player %d: %+v", playerID, statistics)
		}
	}
}

func TestWebAnticheatCMatchIntermediateClockAndAdvanceKeepNPCProgress(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 0)
	if progress, err := battle.RecordNPCDeath(37); err != nil || !progress.Recorded || progress.DeathOrdinal != 1 {
		t.Fatalf("first-stage NPC report: progress=%+v err=%v", progress, err)
	}
	battle.FreezeCompletedStageClock()
	if progress, err := battle.RecordNPCDeath(37); err != nil || !progress.Recorded || progress.DeathOrdinal != 2 {
		t.Fatalf("intermediate stage clock incorrectly blocked progress: progress=%+v err=%v", progress, err)
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStageWithRule(1602, 10, 2, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	progress, err := battle.RecordNPCDeath(37)
	if err != nil || !progress.Recorded || progress.DeathOrdinal != 1 || progress.ExpectedDeaths != 2 || progress.StageCompleted {
		t.Fatalf("next-stage progress did not restart normally: progress=%+v err=%v", progress, err)
	}
	for playerID, statistics := range webAnticheatCMatchSnapshot(battle).statistics {
		if statistics.KillCount != 3 {
			t.Fatalf("stage transition lost accumulated statistics for player %d: %+v", playerID, statistics)
		}
	}
}

func TestWebAnticheatCMatchKnownStageCountsEqualReportsAndCaps(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 2)
	first, err := battle.RecordNPCDeath(37)
	if err != nil || !first.Recorded || first.DeathOrdinal != 1 || first.StageCompleted || battle.CanAdvanceStage() {
		t.Fatalf("first equal report prematurely cleared the known stage: progress=%+v err=%v", first, err)
	}
	second, err := battle.RecordNPCDeath(37)
	if err != nil || !second.Recorded || second.DeathOrdinal != 2 || !second.StageCompleted || !second.NewlyCompleted || !battle.CanAdvanceStage() {
		t.Fatalf("second equal report was lost: progress=%+v err=%v", second, err)
	}
	before := webAnticheatCMatchSnapshot(battle)
	progress, err := battle.RecordNPCDeath(37)
	want := AdventureNPCDeathProgress{DeathOrdinal: 2, ExpectedDeaths: 2, StageCompleted: true}
	if err != nil || progress != want {
		t.Fatalf("completed-stage no-op changed: progress=%+v err=%v", progress, err)
	}
	webAnticheatCMatchAssertUnchanged(t, battle, before)
}

func TestWebAnticheatCMatchFinalVictoryGraceKeepsNPCNoOp(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 1)
	if progress, err := battle.RecordNPCDeath(37); err != nil || !progress.NewlyCompleted {
		t.Fatalf("known final objective did not complete: progress=%+v err=%v", progress, err)
	}
	pending, err := battle.BeginFinalStageVictory()
	if err != nil || !pending.NewlyConcluded || len(pending.Players) != 2 {
		t.Fatalf("final loot grace did not start: pending=%+v err=%v", pending, err)
	}
	before := webAnticheatCMatchSnapshot(battle)
	progress, err := battle.RecordNPCDeath(37)
	want := AdventureNPCDeathProgress{DeathOrdinal: 1, ExpectedDeaths: 1, StageCompleted: true}
	if err != nil || progress != want {
		t.Fatalf("final-grace NPC report lost its existing no-op: progress=%+v err=%v", progress, err)
	}
	if timeout, err := battle.ConcludeTimeout(time.Now().Add(time.Hour)); err != nil || timeout.NewlyConcluded {
		t.Fatalf("loot grace was incorrectly converted to timeout: resolution=%+v err=%v", timeout, err)
	}
	webAnticheatCMatchAssertUnchanged(t, battle, before)
}

func TestWebAnticheatCMatchConcludedRejectsNPC(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 0)
	if _, err := battle.RecordNPCDeath(37); err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(1); err != nil {
		t.Fatal(err)
	}
	if resolution, err := battle.RecordDeath(2); err != nil || !resolution.NewlyConcluded {
		t.Fatalf("team elimination did not conclude: resolution=%+v err=%v", resolution, err)
	}
	before := webAnticheatCMatchSnapshot(battle)
	if _, err := battle.RecordNPCDeath(37); err == nil {
		t.Fatal("concluded battle accepted NPC progress")
	}
	webAnticheatCMatchAssertUnchanged(t, battle, before)
}

func TestWebAnticheatCMatchExpiredStageRejectsNPC(t *testing.T) {
	battle := newWebAnticheatCMatchBattle(t, 0)
	if _, err := battle.RecordNPCDeath(37); err != nil {
		t.Fatal(err)
	}
	// Use an already expired server clock, without sleeps or client time.
	battle.mu.Lock()
	battle.stageStartedAt = time.Now().Add(-time.Hour)
	battle.mu.Unlock()
	before := webAnticheatCMatchSnapshot(battle)
	if _, err := battle.RecordNPCDeath(37); err == nil {
		t.Fatal("expired stage accepted NPC progress")
	}
	webAnticheatCMatchAssertUnchanged(t, battle, before)
}
