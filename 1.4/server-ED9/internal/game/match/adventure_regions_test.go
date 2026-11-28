package match

import (
	"sync"
	"testing"
)

func regionBattle(t *testing.T) *AdventureBattle {
	t.Helper()
	b, err := NewAdventureBattleWithStage(77, 1602, 123, 20, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil || !b.PublishWireStage(77, 88) {
		t.Fatal(err)
	}
	return b
}

func TestAdventureRegionAuthorityAndMonotoneRecovery(t *testing.T) {
	b := regionBattle(t)
	for _, input := range []struct {
		name                                string
		player, host                        uint16
		stable, wire, mapID, count, cleared uint32
	}{
		{"secondary", 2, 1, 77, 88, 1602, 6, 1},
		{"old match", 1, 1, 76, 88, 1602, 6, 1},
		{"old stage", 1, 1, 77, 87, 1602, 6, 1},
		{"other map", 1, 1, 77, 88, 1603, 6, 1},
		{"other host", 1, 2, 77, 88, 1602, 6, 1},
		{"wrong layout", 1, 1, 77, 88, 1602, 5, 1},
		{"past final field", 1, 1, 77, 88, 1602, 6, 7},
		{"empty unlock", 1, 1, 77, 88, 1602, 6, 0},
	} {
		t.Run(input.name, func(t *testing.T) {
			if _, changed, err := b.PublishRegionUnlock(input.player, input.stable, input.wire, input.mapID, input.host, input.count, input.cleared); err == nil || changed {
				t.Fatal("invalid unlock accepted")
			}
		})
	}
	state, changed, err := b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, 3)
	if err != nil || !changed || state.Cleared != 3 {
		t.Fatalf("missed multiple notices did not recover cumulatively: %+v/%t/%v", state, changed, err)
	}
	for _, cleared := range []uint32{3, 1, 2} {
		state, changed, err = b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, cleared)
		if err != nil || changed || state.Cleared != 3 {
			t.Fatal("duplicate/regressive unlock changed state")
		}
	}
	if b.npcDeathCount != 0 || b.stageCompleted || len(b.itemPickups) != 0 {
		t.Fatal("region repair changed NPC/reward/completion accounting")
	}
	if _, err := b.PrepareNextStage(1); err == nil {
		t.Fatal("region notification bypassed the stage death gate")
	}
}

func TestAdventureRegionMigrationStageResetAnd1650(t *testing.T) {
	b := regionBattle(t)
	if _, _, err := b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RemoveParticipant(1, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, 6); err == nil {
		t.Fatal("former host advanced region")
	}
	state, changed, err := b.PublishRegionUnlock(2, 77, 88, 1602, 2, 6, 4)
	if err != nil || !changed || state.HostID != 2 || state.Cleared != 4 {
		t.Fatal(state, err)
	}
	if err := b.AdvanceStageWithRule(1650, 456, 3, 2, []AdventureParticipant{{PlayerID: 2, TeamID: 1}}); err != nil {
		t.Fatal(err)
	}
	if !b.PublishWireStage(77, 99) {
		t.Fatal("new wire stage not published")
	}
	if _, err := b.RegionState(2, 88, 1602); err == nil {
		t.Fatal("old stage snapshot accepted")
	}
	state, err = b.RegionState(2, 99, 1650)
	if err != nil || state.Count != 1 || state.Cleared != 0 {
		t.Fatal("1650 region reset/layout", state, err)
	}
	state, changed, err = b.PublishRegionUnlock(2, 77, 99, 1650, 2, 1, 1)
	if err != nil || !changed || state.Cleared != 1 {
		t.Fatal("1650 final region", state, err)
	}
	if b.npcDeathCount != 0 || b.stageCompleted {
		t.Fatal("1650 NPC state changed")
	}
}

func TestAdventureRegionConcurrentReportsKeepMaximum(t *testing.T) {
	b := regionBattle(t)
	var group sync.WaitGroup
	for i := 1; i <= 6; i++ {
		group.Add(1)
		go func(cleared uint32) {
			defer group.Done()
			if _, _, err := b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, cleared); err != nil {
				t.Error(err)
			}
		}(uint32(i))
	}
	group.Wait()
	state, err := b.RegionState(2, 88, 1602)
	if err != nil || state.Cleared != 6 {
		t.Fatal(state, err)
	}
}

func TestAdventureRegionWireIdentityResetsEvenOnRepeatedMap(t *testing.T) {
	b := regionBattle(t)
	if _, _, err := b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, 3); err != nil {
		t.Fatal(err)
	}
	b.PublishWireStage(77, 88)
	state, err := b.RegionState(2, 88, 1602)
	if err != nil || state.Cleared != 3 {
		t.Fatal("idempotent publication lost cursor", state, err)
	}
	b.PublishWireStage(77, 89)
	state, err = b.RegionState(2, 89, 1602)
	if err != nil || state.Cleared != 0 {
		t.Fatal("new wire identity retained old region cursor", state, err)
	}
	if _, _, err = b.PublishRegionUnlock(1, 77, 88, 1602, 1, 6, 6); err == nil {
		t.Fatal("old wire unlock affected repeated map")
	}
}
