package match

import (
	"testing"
	"time"
)

func TestAdventureWireStageIdentity(t *testing.T) {
	b, err := NewAdventureBattle(77, 1601, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if b.WireStageGameID() != 77 {
		t.Fatal("initial wire stage differs from match")
	}
	if b.PublishWireStage(78, 88) || b.PublishWireStage(77, 0) {
		t.Fatal("accepted unrelated or empty stage publication")
	}
	if b.WireStageGameID() != 77 {
		t.Fatal("rejected publication changed current stage")
	}
	if !b.PublishWireStage(77, 88) || b.WireStageGameID() != 88 {
		t.Fatal("failed to publish server-created next stage")
	}
	var absent *AdventureBattle
	if absent.PublishWireStage(77, 88) || absent.WireStageGameID() != 0 {
		t.Fatal("nil battle unexpectedly active")
	}
}

func TestAdventureOptionalNativeAuthorityNeverWaitsForBusyBattle(t *testing.T) {
	b, err := NewAdventureBattle(77, 1601, 1, []AdventureParticipant{{PlayerID: 1, TeamID: 1}, {PlayerID: 2, TeamID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	done := make(chan bool, 1)
	go func() { _, _, ok := b.TryNativeAuthority(); done <- ok }()
	select {
	case ok := <-done:
		b.mu.Unlock()
		if ok {
			t.Fatal("busy authority was reported as available")
		}
	case <-time.After(time.Second):
		b.mu.Unlock()
		t.Fatal("optional UDP sample waited on a busy battle")
	}
	if !b.PublishWireStage(77, 88) {
		t.Fatal("new stage rejected")
	}
	if _, err := b.RemoveParticipant(1, AdventureDepartureLeftMatch); err != nil {
		t.Fatal(err)
	}
	if stage, host, ok := b.TryNativeAuthority(); !ok || stage != 88 || host != 2 {
		t.Fatalf("stale authority pair: %d %d %v", stage, host, ok)
	}
	if _, err := b.RemoveParticipant(2, AdventureDepartureDisconnected); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := b.TryNativeAuthority(); ok {
		t.Fatal("concluded battle remained an optional source")
	}
}
