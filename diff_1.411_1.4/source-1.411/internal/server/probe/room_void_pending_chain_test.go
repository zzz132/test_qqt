package probe

import (
	"context"
	"testing"

	roomstate "qqtang/internal/game/room"
)

// A sealed Unresolved record that resolves to a typed None must be promoted to
// void_pending with the same original owner before the first cleanup write.
// Failed void keeps the evidence, an exhausted retry budget still leaves it
// recoverable, and prune must not reclaim the authoritative gate meanwhile.
func TestUnresolvedNonePromotesVoidPendingAndSurvivesFailedCleanup(t *testing.T) {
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
		t.Fatal("could not store the sealed evidence")
	}
	rejectRetryLedgerVoid(t, db)
	// Typed proof is None (both deferred rows are still pending); the first
	// resume abandons and starts cleanup. The first void failure must already
	// promote the record to void_pending.
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("first resume: %v", err)
	}
	record, ok := server.roomSettlementRecoveryFor(77)
	if !ok || record.Reason != "void_pending" || record.Owner != owner {
		t.Fatalf("None did not promote the same-owner evidence: %+v %t", record, ok)
	}
	// The actual second resume must report the failed cleanup and keep evidence.
	if err := server.resumeUnresolvedRoomSettlement(77); err == nil {
		t.Fatal("failed cleanup was reported as recovered")
	}
	if record, ok := server.roomSettlementRecoveryFor(77); !ok || record.Reason != "void_pending" {
		t.Fatalf("failed cleanup dropped the evidence: %+v %t", record, ok)
	}
	// Simulate an already exhausted retry budget: one more failed attempt must
	// not schedule away or delete the evidence either.
	exhausted := &roomSettlementReconcile{roomID: roomID, gameID: 77, owner: owner, recipients: recipients,
		cleanupAttempt: roomSettlementCleanupAttempts - 1}
	server.finishDeniedRoomSettlementCleanup(exhausted)
	if record, ok := server.roomSettlementRecoveryFor(77); !ok || record.Reason != "void_pending" {
		t.Fatalf("exhausted budget dropped the evidence: %+v %t", record, ok)
	}
	// Prune must keep the authoritative gate while the void is pending.
	server.settlementMu.Lock()
	reclaimable := server.settlementGateReclaimable(77, gate)
	server.settlementMu.Unlock()
	if reclaimable {
		t.Fatal("prune would reclaim a gate with pending void evidence")
	}
	releaseRetryLedgerVoid(t, db)
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("recovery after database repair: %v", err)
	}
	if _, ok := server.roomSettlementRecoveryFor(77); ok {
		t.Fatal("successful void kept the evidence")
	}
	var rows, finalized, voided int
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &finalized, &voided); err != nil || rows == 0 || finalized != 0 || voided != rows {
		t.Fatalf("recovered void was not exact: rows=%d finalized=%d voided=%d %v", rows, finalized, voided, err)
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("recovery changed the denied decision: %v", decision)
	}
	state, exists := server.worldState().Room(roomID)
	if !exists || len(state.Snapshot().Members) != 2 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatalf("recovery changed membership or display: %+v", state.Snapshot())
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(context.Background(), p.UIN)
		if err != nil || profile.GameInfo.ExtPoint != before[p.UIN] {
			t.Fatalf("recovery paid a denied reward: %+v %v", profile.GameInfo, err)
		}
	}
}
