package match

import (
	"testing"
	"time"
)

func TestAdventureTimeoutBoundaryAllPlayersLoseOnce(t *testing.T) {
	players := []AdventureParticipant{{PlayerID: 2, RoleID: 1, TeamID: 1}, {PlayerID: 1, RoleID: 1, TeamID: 1}}
	battle, err := NewAdventureBattleWithStage(1, 1601, 1, 2, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := battle.RecordDeath(2); err != nil {
		t.Fatal(err)
	}
	deadline := battle.Deadline()
	if got := battle.RemainingSeconds(deadline.Add(-time.Millisecond)); got != 1 {
		t.Fatalf("last fraction of a second = %d", got)
	}
	if result, err := battle.ConcludeTimeout(deadline.Add(-time.Nanosecond)); err != nil || result.NewlyConcluded {
		t.Fatalf("early timeout = %+v, %v", result, err)
	}
	result, err := battle.ConcludeTimeout(deadline)
	if err != nil || !result.NewlyConcluded || len(result.Players) != 2 {
		t.Fatalf("deadline timeout = %+v, %v", result, err)
	}
	for i, player := range result.Players {
		if player.Won || player.Participant.PlayerID != uint16(i+1) {
			t.Fatalf("timeout participant = %+v", player)
		}
	}
	if got := battle.ElapsedMilliseconds(); got != 1_500_000 {
		t.Fatalf("frozen duration = %d", got)
	}
	if got := battle.RemainingSeconds(deadline); got != 0 {
		t.Fatalf("remaining at deadline = %d", got)
	}
	if repeat, err := battle.ConcludeTimeout(deadline.Add(time.Minute)); err != nil || repeat.NewlyConcluded {
		t.Fatalf("duplicate timeout = %+v, %v", repeat, err)
	}
	if final, ended := battle.AuthoritativeFinalResults(); !ended || len(final) != 2 || final[0].Won || final[1].Won {
		t.Fatalf("authoritative results = %+v, ended=%t", final, ended)
	}
	if err := battle.AdvanceStage(1602, 1, players); err == nil {
		t.Fatal("concluded adventure reopened at next stage")
	}
}

func TestAdventureDeadlineResetsForNextStageAndPreservesRouteTime(t *testing.T) {
	players := []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 1, TeamID: 1}}
	battle, _ := NewAdventureBattle(1, 1601, 1, players)
	battle.startedAt = time.Now().Add(-20 * time.Minute)
	battle.stageStartedAt = battle.startedAt
	deadline := battle.Deadline()
	before := time.Now()
	if err := battle.AdvanceStage(1602, 2, players); err != nil {
		t.Fatal(err)
	}
	if !battle.Deadline().After(deadline) || !battle.IsArbitrator(2) {
		t.Fatal("stage transition did not reset deadline or lost new arbitrator")
	}
	if got := battle.Deadline().Sub(before); got < AdventureTimeLimit || got > AdventureTimeLimit+time.Second {
		t.Fatalf("new stage deadline offset = %s", got)
	}
	if got := battle.RemainingSeconds(time.Now()); got != 1500 {
		t.Fatalf("new stage starts with %d seconds", got)
	}
	if got := battle.ElapsedMilliseconds(); got < uint32(20*time.Minute/time.Millisecond) {
		t.Fatalf("stage reset erased whole-route elapsed time: %d", got)
	}
	if result, err := battle.ConcludeTimeout(deadline); err != nil || result.NewlyConcluded {
		t.Fatalf("old deadline ended new stage: %+v, %v", result, err)
	}
	if result, err := battle.ConcludeTimeout(battle.Deadline()); err != nil || !result.NewlyConcluded {
		t.Fatalf("new stage deadline did not conclude: %+v, %v", result, err)
	}
	if got := battle.ElapsedMilliseconds(); got < uint32(45*time.Minute/time.Millisecond) {
		t.Fatalf("timeout lost previous-stage duration: %d", got)
	}
}

func TestAdventureExpiredStageCannotAcceptLateDoorwayOrNPCDeath(t *testing.T) {
	players := []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}}
	battle, _ := NewAdventureBattle(1, 1601, 1, players)
	battle.stageStartedAt = time.Now().Add(-AdventureTimeLimit)
	if battle.CanAdvanceStage() {
		t.Fatal("expired adventure can advance")
	}
	if _, err := battle.PrepareNextStage(1); err == nil {
		t.Fatal("expired doorway accepted before timer callback")
	}
	if _, err := battle.RecordNPCDeath(10); err == nil {
		t.Fatal("late NPC death accepted before timer callback")
	}
}

func TestAdventureArbitratorMigrationDoesNotResetStageClock(t *testing.T) {
	players := []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}, {PlayerID: 2, RoleID: 1, TeamID: 1}}
	battle, _ := NewAdventureBattle(1, 1601, 1, players)
	deadline := battle.Deadline()
	if _, err := battle.RemoveParticipant(1, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if battle.Deadline() != deadline || !battle.IsArbitrator(2) {
		t.Fatal("arbitrator migration reset the stage clock or lost new arbitrator")
	}
}

func TestAdventureTimeoutPreservesAlreadyWonLootGraceAndDoorway(t *testing.T) {
	for _, doorway := range []bool{false, true} {
		battle, _ := NewAdventureBattleWithStage(1, 1601, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, RoleID: 1, TeamID: 1}})
		if doorway {
			battle.FreezeFinalDoorwayClock()
		} else {
			if _, err := battle.RecordNPCDeath(10); err != nil {
				t.Fatal(err)
			}
			if _, err := battle.BeginFinalStageVictory(); err != nil {
				t.Fatal(err)
			}
		}
		frozen := battle.ElapsedMilliseconds()
		if result, err := battle.ConcludeTimeout(battle.Deadline()); err != nil || result.NewlyConcluded || battle.ElapsedMilliseconds() != frozen {
			t.Fatalf("won game overwritten: %+v, %v", result, err)
		}
		if !doorway {
			result, err := battle.FinalizePendingVictory()
			if err != nil || !result.NewlyConcluded || !result.Players[0].Won {
				t.Fatalf("loot grace outcome = %+v, %v", result, err)
			}
		}
	}
}

func TestAdventureDifficultyTimeLimitAtEveryLevel(t *testing.T) {
	for level := byte(0); level <= 9; level++ {
		battle, err := NewAdventureBattle(1, 1601, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
		if err != nil {
			t.Fatal(err)
		}
		if err := battle.SetDifficulty(level); err != nil {
			t.Fatal(err)
		}
		want := time.Duration(25+5*int(level)) * time.Minute
		if got := battle.Deadline().Sub(battle.stageStartedAt); got != want {
			t.Errorf("level %d deadline duration = %s, want %s", level, got, want)
		}
		if got := battle.RemainingSeconds(battle.stageStartedAt); got != uint32(want/time.Second) {
			t.Errorf("level %d wire seconds = %d", level, got)
		}
		if level > 0 {
			if result, err := battle.ConcludeTimeout(battle.stageStartedAt.Add(AdventureTimeLimit)); err != nil || result.NewlyConcluded {
				t.Fatalf("level %d ended at original 25-minute deadline: %+v %v", level, result, err)
			}
		}
		if result, err := battle.ConcludeTimeout(battle.Deadline().Add(-time.Nanosecond)); err != nil || result.NewlyConcluded {
			t.Fatalf("level %d ended before extended deadline", level)
		}
		if result, err := battle.ConcludeTimeout(battle.Deadline()); err != nil || !result.NewlyConcluded || result.Players[0].Won {
			t.Fatalf("level %d did not lose at extended deadline: %+v %v", level, result, err)
		}
	}
}

func TestAdventureDifficultyTimeLimitPreservedOnHostChangeAndStageReset(t *testing.T) {
	players := []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}}
	battle, err := NewAdventureBattle(1, 1601, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	if err := battle.SetDifficulty(9); err != nil {
		t.Fatal(err)
	}
	deadline := battle.Deadline()
	if _, err := battle.RemoveParticipant(1, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if battle.Deadline() != deadline || !battle.IsArbitrator(2) {
		t.Fatal("host change reset stage deadline")
	}
	if err := battle.AdvanceStage(1602, 2, players[1:]); err != nil {
		t.Fatal(err)
	}
	if got := battle.Deadline().Sub(battle.stageStartedAt); got != 70*time.Minute {
		t.Fatalf("new stage duration = %s, want fresh 70 minutes", got)
	}
	if battle.Difficulty() != 9 {
		t.Fatal("stage change lost frozen difficulty")
	}
}

func TestAdventureDifficultyTimeLimitKeepsExplicitEventLimit(t *testing.T) {
	for _, configureFirst := range []bool{true, false} {
		battle, err := NewAdventureBattle(1, 1601, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
		if err != nil {
			t.Fatal(err)
		}
		if configureFirst {
			if err := battle.ConfigureTimeLimit(2 * time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		if err := battle.SetDifficulty(9); err != nil {
			t.Fatal(err)
		}
		if !configureFirst {
			if err := battle.ConfigureTimeLimit(2 * time.Minute); err != nil {
				t.Fatal(err)
			}
		}
		if got := battle.Deadline().Sub(battle.stageStartedAt); got != 2*time.Minute {
			t.Fatalf("explicit event limit became %s", got)
		}
	}
}
