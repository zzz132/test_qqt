package match

import "testing"

func TestAdventureDifficultyFrozenThroughStageAndHostChange(t *testing.T) {
	party := []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}}
	battle, err := NewAdventureBattle(77, 1623, 1, party)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.SetDifficulty(10); err == nil {
		t.Fatal("invalid level")
	}
	if err = battle.SetDifficulty(9); err != nil {
		t.Fatal(err)
	}
	if err = battle.SetDifficulty(0); err == nil {
		t.Fatal("changed frozen difficulty")
	}
	transition, err := battle.PrepareNextStage(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = battle.AdvanceStage(1624, transition.ArbitratorPlayerID, transition.Survivors); err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RemoveParticipant(1, AdventureDepartureLeftMatch); err != nil {
		t.Fatal(err)
	}
	if battle.Difficulty() != 9 {
		t.Fatal("stage/host change changed difficulty")
	}
	next, err := NewAdventureBattle(78, 1601, 2, party[1:])
	if err != nil {
		t.Fatal(err)
	}
	if next.Difficulty() != 0 {
		t.Fatal("new battle inherited difficulty")
	}
}
