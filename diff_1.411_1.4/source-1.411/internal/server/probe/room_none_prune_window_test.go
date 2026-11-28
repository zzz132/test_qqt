package probe

import (
	"context"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
)

// While a typed-None resume is still holding the gate but after evidence
// promotion, a real full-capacity reserve/prune must not reclaim the gate or
// the void evidence. After repair the actual resume completes the void.
func TestNoneResumePromotesBeforeAbandonAndSurvivesConcurrentPrune(t *testing.T) {
	server, sessions, adventureBattle, _ := newDamageProbeFixture(t)
	db := retrySettlementDatabase(t, server, sessions)
	before := make(map[uint32]int64, len(sessions))
	for _, p := range sessions {
		if err := adventureBattle.RecordPlayerRescue(p.Profile.PlayerID, 100); err != nil {
			t.Fatal(err)
		}
		if err := server.deferAdventureDepartureReward(p, adventureBattle, p.connectionID); err != nil {
			t.Fatal(err)
		}
		profile, err := server.playerStore.Load(context.Background(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		before[p.UIN] = profile.GameInfo.ExtPoint
	}
	roomID := sessions[0].RoomID
	owner := server.newRoomSettlementOwner(roomID, 77)
	gate := server.settlementGate(77)
	gate.mu.Lock()
	gate.state, gate.owner = roomstate.MatchSettlementUnresolved, owner
	gate.mu.Unlock()
	recipients := []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 77}, {UIN: sessions[1].UIN, Stage: 77}}
	plan := &roomSettlementReconcile{roomID: roomID, gameID: 77, owner: owner, recipients: recipients}
	if !server.storeRoomSettlementRecovery(plan, "receipt_probe_attempts_spent") {
		t.Fatal("could not store sealed evidence")
	}
	// The real sealed state has already detached the original battle. Use the
	// production close path so prune cannot be protected merely by a registered
	// battle; members and the void evidence stay.
	if err := server.closeUnresolvedRoomMatch(roomID, 77, nil, &adventureRoomSettlementCommit{Battle: adventureBattle}); err != nil {
		t.Fatalf("sealed display close: %v", err)
	}
	if _, err := server.adventureBattle(77); err == nil {
		t.Fatal("sealed battle is still registered")
	}
	state, exists := server.worldState().Room(roomID)
	if !exists || len(state.Snapshot().Members) != 2 {
		t.Fatalf("sealed close removed members: %+v", state.Snapshot())
	}
	rejectRetryLedgerVoid(t, db)
	var reserveErr error
	server.settlementNoneBeforeAbandon = func() {
		server.settlementMu.Lock()
		for index := 0; index < roomSettlementGateLimit-1; index++ {
			server.settlementGates[uint32(710000+index)] = &roomSettlementGate{state: roomstate.MatchSettlementClaimed, roomID: 1, owner: "held"}
		}
		server.settlementMu.Unlock()
		reserveErr = server.reserveRoomSettlementGate(1, 999999)
	}
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("first resume: %v", err)
	}
	if reserveErr == nil {
		t.Fatal("capacity reserve unexpectedly succeeded while a claim was held")
	}
	// After Abandon releases the gate, a second real reserve/prune must also
	// keep the Abandoned gate because of the void_pending record, not because
	// the gate is still Claimed or a battle is registered.
	if err := server.reserveRoomSettlementGate(1, 999998); err == nil {
		t.Fatal("capacity reserve unexpectedly succeeded after abandon")
	}
	gate = server.settlementGate(77)
	if gate == nil {
		t.Fatal("concurrent prune removed the authoritative gate")
	}
	gate.mu.RLock()
	gateState := gate.state
	gate.mu.RUnlock()
	if gateState != roomstate.MatchSettlementAbandoned {
		t.Fatalf("gate state = %d, want abandoned", gateState)
	}
	record, ok := server.roomSettlementRecoveryFor(77)
	if !ok || record.Reason != "void_pending" || record.Owner != owner {
		t.Fatalf("void evidence lost or changed owner: %+v %t", record, ok)
	}
	releaseRetryLedgerVoid(t, db)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := server.roomSettlementRecoveryFor(77); !ok {
			break
		}
		_ = server.resumeUnresolvedRoomSettlement(77)
		time.Sleep(50 * time.Millisecond)
	}
	var rows, finalized, voided int
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &finalized, &voided); err != nil || rows == 0 || finalized != 0 || voided != rows {
		t.Fatalf("recovered void not exact: rows=%d finalized=%d voided=%d %v", rows, finalized, voided, err)
	}
	if _, ok := server.roomSettlementRecoveryFor(77); ok {
		t.Fatal("successful void kept the evidence")
	}
	room, exists := server.worldState().Room(roomID)
	if !exists || len(room.Snapshot().Members) != 2 {
		t.Fatalf("recovery changed membership: %+v", room.Snapshot())
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(context.Background(), p.UIN)
		if err != nil || profile.GameInfo.ExtPoint != before[p.UIN] {
			t.Fatalf("recovery paid a denied reward: %+v %v", profile.GameInfo, err)
		}
	}
	if _, err := server.adventureBattle(77); err == nil {
		t.Fatal("recovery re-registered the detached battle")
	}
}
