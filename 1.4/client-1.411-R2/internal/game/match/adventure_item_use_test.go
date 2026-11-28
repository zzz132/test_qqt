package match

import (
	"math"
	"testing"
)

// The whole-party consumption total is journey state, not stage state: it is
// shared by every participant, survives an advance to the next map, and only a
// brand-new battle (new journey) starts again from zero.
func TestAdventureItemConsumptionIsWholePartyAndCrossStage(t *testing.T) {
	participants := []AdventureParticipant{
		{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}, {PlayerID: 3, TeamID: 1}, {PlayerID: 4, TeamID: 1},
	}
	battle, err := NewAdventureBattle(88, 1649, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	if got := battle.ItemUseCount(); got != 0 {
		t.Fatalf("new journey started with %d consumptions", got)
	}
	for _, count := range []uint32{1, 1, 0, 1} {
		battle.RecordItemConsumption(count)
	}
	if got := battle.ItemUseCount(); got != 3 {
		t.Fatalf("party total after four successful uses = %d, want 3", got)
	}
	if err = battle.AdvanceStageWithRule(1650, 2, 1, 2, participants[1:]); err != nil {
		t.Fatal(err)
	}
	if got := battle.ItemUseCount(); got != 3 {
		t.Fatalf("party total after stage advance = %d, want the accumulated 3", got)
	}
	// A departed player's contribution is not subtracted: the rule counts what
	// the original party consumed, not who is still present.
	if _, err = battle.RemoveParticipant(3, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if got := battle.ItemUseCount(); got != 3 {
		t.Fatalf("party total after departure = %d, want 3", got)
	}
	next, err := NewAdventureBattle(89, 1649, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	if got := next.ItemUseCount(); got != 0 {
		t.Fatalf("new journey inherited %d consumptions", got)
	}
	var missing *AdventureBattle
	if got := missing.ItemUseCount(); got != 0 {
		t.Fatal("nil battle reported consumptions")
	}
	if got := missing.RecordItemConsumption(1); got != 0 {
		t.Fatal("nil battle accepted a consumption")
	}
}

func TestAdventureItemConsumptionSaturates(t *testing.T) {
	battle, err := NewAdventureBattle(88, 1649, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	battle.RecordItemConsumption(math.MaxUint32)
	if got := battle.RecordItemConsumption(1); got != math.MaxUint32 {
		t.Fatalf("saturated total = %d", got)
	}
}
