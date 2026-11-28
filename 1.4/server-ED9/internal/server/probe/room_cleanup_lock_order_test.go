package probe

import (
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
)

// The real void-only resume branch must release the gate before any room-actor
// call. A queued actor gate-reader is made to wait while the product code holds
// the cleanup lease; the resume must complete in bounded time once released.
func TestCleanupResumeReleasesGateBeforeActorClose(t *testing.T) {
	server, sessions, adventureBattle, _ := newDamageProbeFixture(t)
	db := retrySettlementDatabase(t, server, sessions)
	for _, p := range sessions {
		if err := adventureBattle.RecordPlayerRescue(p.Profile.PlayerID, 100); err != nil {
			t.Fatal(err)
		}
		if err := server.deferAdventureDepartureReward(p, adventureBattle, p.connectionID); err != nil {
			t.Fatal(err)
		}
	}
	roomID := sessions[0].RoomID
	owner := server.newRoomSettlementOwner(roomID, 77)
	lease, err := server.beginRoomSettlementWrite(77, owner, server.currentSettlementRoom(roomID))
	if err != nil {
		t.Fatal(err)
	}
	lease.Abandon(server.currentSettlementRoom(roomID), "test_denied")
	plan := &roomSettlementReconcile{roomID: roomID, gameID: 77, owner: owner,
		recipients: []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 77}, {UIN: sessions[1].UIN, Stage: 77}}}
	if !server.storeRoomSettlementRecovery(plan, "void_pending") {
		t.Fatal("could not store cleanup evidence")
	}
	holding := make(chan struct{})
	releaseHold := make(chan struct{})
	var holdOnce = make(chan struct{})
	server.settlementCleanupHold = func() {
		select {
		case <-holdOnce:
		default:
			close(holdOnce)
			close(holding)
			<-releaseHold
		}
	}
	resumeDone := make(chan error, 1)
	go func() { resumeDone <- server.resumeUnresolvedRoomSettlement(77) }()
	select {
	case <-holding:
	case <-time.After(5 * time.Second):
		close(releaseHold)
		t.Fatal("resume never reached the cleanup hold seam")
	}
	actorDone := make(chan error, 1)
	go func() {
		actorDone <- runRoomActor(server, roomID, "queued-gate-reader", func() error {
			gate, _ := server.beginRoomSettlementRead(77, nil)
			if gate != nil {
				releaseRoomSettlementRead(gate)
			}
			return nil
		})
	}()
	time.Sleep(150 * time.Millisecond)
	select {
	case <-actorDone:
		close(releaseHold)
		t.Fatal("queued actor did not block while resume held the gate")
	default:
	}
	close(releaseHold)
	select {
	case err := <-resumeDone:
		if err != nil {
			t.Fatalf("void-only resume failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("void-only resume deadlocked in actor close")
	}
	select {
	case err := <-actorDone:
		if err != nil {
			t.Fatalf("queued actor failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("queued actor stayed blocked after resume completed")
	}
	state, exists := server.worldState().Room(roomID)
	if !exists || state.Snapshot().Phase != roomstate.PhasePreparing || len(state.Snapshot().Members) != 2 {
		t.Fatalf("cleanup resume changed membership or display: %+v", state.Snapshot())
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("cleanup resume changed the denied decision: %v", decision)
	}
	_ = db
}
