package match

import "testing"

func TestAdventurePetEggPickupLifecycleAndSeasonalIsolation(t *testing.T) {
	b, err := NewAdventureBattleWithStage(77, 1, 1, 1, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1, UIN: 1000001}, {PlayerID: 2, TeamID: 1, UIN: 1000002}})
	if err != nil {
		t.Fatal(err)
	}
	if !b.CanCollectPetEgg(1, 1000001) || b.CanCollectActivity(1, 1000001) || b.CanCollectPetEgg(3, 1000003) || b.CanCollectPetEgg(1, 0) {
		t.Fatal("active-stage eligibility")
	}
	if _, err = b.RecordDeath(1); err != nil {
		t.Fatal(err)
	}
	if b.CanCollectPetEgg(1, 1000001) || !b.CanCollectPetEgg(2, 1000002) {
		t.Fatal("dead player could collect")
	}
	if _, err = b.RecordPlayerRelive(1); err != nil {
		t.Fatal(err)
	}
	if !b.CanCollectPetEgg(1, 1000001) {
		t.Fatal("revived player could not collect")
	}
	if _, err = b.RecordNPCDeath(0); err != nil {
		t.Fatal(err)
	}
	if _, err = b.BeginFinalStageVictory(); err != nil {
		t.Fatal(err)
	}
	if !b.CanCollectPetEgg(1, 1000001) || !b.CanCollectActivity(1, 1000001) || b.CanCollectActivity(1, 1000002) {
		t.Fatal("final loot grace eligibility")
	}
	if _, err = b.FinalizePendingVictory(); err != nil {
		t.Fatal(err)
	}
	if b.CanCollectPetEgg(1, 1000001) {
		t.Fatal("settled battle could collect")
	}
}
