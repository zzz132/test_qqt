package match

import (
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestJourneyPartySnapshotUsesAuthenticatedActualLevelOnce(t *testing.T) {
	below := game.AdventureRanks()[33].MinPoints - 1
	above := game.AdventureRanks()[33].MinPoints
	players := []AdventureParticipant{
		{UIN: 1, PlayerID: 1, TeamID: 1, ExtPoint: below},
		{UIN: 2, PlayerID: 2, TeamID: 1, ExtPoint: above},
		{UIN: 1, PlayerID: 3, TeamID: 1, ExtPoint: below}, // duplicate session
		{PlayerID: 4, TeamID: 1},                          // offline placeholder, no authenticated account
	}
	battle, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	if humans, low := battle.PartyRewardSnapshot(); humans != 2 || low != 1 {
		t.Fatalf("party=%d low=%d", humans, low)
	}
	if !battle.OriginalRewardParticipant(1, 1) || battle.OriginalRewardParticipant(1, 2) || battle.OriginalRewardParticipant(3, 1) || battle.OriginalRewardParticipant(4, 0) || battle.OriginalRewardParticipant(8, 8) {
		t.Fatal("a spectator/reused ID/duplicate account entered the reward roster")
	}
	if _, err = battle.RemoveParticipant(2, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	players = []AdventureParticipant{{UIN: 1, PlayerID: 1, TeamID: 1, ExtPoint: above}}
	if err = battle.AdvanceStageWithRule(1650, 2, 1, 1, players); err != nil {
		t.Fatal(err)
	}
	if humans, low := battle.PartyRewardSnapshot(); humans != 2 || low != 1 {
		t.Fatalf("stage/departure changed frozen roster: %d/%d", humans, low)
	}
	next, err := NewAdventureBattle(2, 1649, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	if humans, low := next.PartyRewardSnapshot(); humans != 1 || low != 0 {
		t.Fatalf("new match inherited prior roster: %d/%d", humans, low)
	}
}

func TestJourneyPartyFullRosterAndLevel33Boundary(t *testing.T) {
	for _, count := range []int{1, 8} {
		var players []AdventureParticipant
		for i := 1; i <= count; i++ {
			points := game.AdventureRanks()[33].MinPoints
			if i%2 == 1 {
				points--
			}
			players = append(players, AdventureParticipant{UIN: uint32(i), PlayerID: uint16(i), TeamID: 1, ExtPoint: points})
		}
		battle, err := NewAdventureBattle(1, 1649, 1, players)
		if err != nil {
			t.Fatal(err)
		}
		if humans, low := battle.PartyRewardSnapshot(); humans != uint32(count) || low != uint32((count+1)/2) {
			t.Fatalf("roster%d got%d low%d", count, humans, low)
		}
	}
}

func TestJourneyClockSurvivesStageAndNewMatchResets(t *testing.T) {
	players := []AdventureParticipant{{UIN: 1, PlayerID: 1, TeamID: 1}}
	battle, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	battle.startedAt = time.Now().Add(-51 * time.Minute)
	if err = battle.AdvanceStageWithRule(1650, 2, 1, 1, players); err != nil {
		t.Fatal(err)
	}
	if got := AdventureExperienceTimePercent(battle.ElapsedMilliseconds()); got != 100 {
		t.Fatalf("long journey retained a time bonus: %d", got)
	}
	if _, err = battle.RecordNPCDeath(100); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	frozen := battle.ElapsedMilliseconds()
	for range 3 {
		battle.FreezeFinalDoorwayClock()
	}
	if got := battle.ElapsedMilliseconds(); got != frozen {
		t.Fatalf("duplicate final event changed clock %d -> %d", frozen, got)
	}
	next, err := NewAdventureBattle(2, 1649, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	if got := AdventureExperienceTimePercent(next.ElapsedMilliseconds()); got != 30 {
		t.Fatalf("new journey inherited old bonus: %d", got)
	}
}
