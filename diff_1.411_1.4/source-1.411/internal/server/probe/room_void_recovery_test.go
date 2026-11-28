package probe

import (
	"context"
	"testing"

	roomstate "qqtang/internal/game/room"
)

// After a denied game's unpaid escrow failed to void, the retained void-only
// recovery record lets the original owner finish that write. It never pays,
// never changes membership and is dropped only after the void succeeds.
func TestAbandonedVoidPendingRecoveryFinishesVoidWithoutRewards(t *testing.T) {
	server, sessions, adventureBattle, _ := newDamageProbeFixture(t)
	db := retrySettlementDatabase(t, server, sessions)
	beforeExtPoint := make(map[uint32]int64, len(sessions))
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
		beforeExtPoint[p.UIN] = profile.GameInfo.ExtPoint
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
		t.Fatal("could not store void-pending evidence")
	}
	rejectRetryLedgerVoid(t, db)
	if err := server.resumeUnresolvedRoomSettlement(77); err == nil {
		t.Fatal("failed void was reported as recovered")
	}
	if record, ok := server.roomSettlementRecoveryFor(77); !ok || record.Reason != "void_pending" {
		t.Fatalf("failed void dropped or changed the evidence: %+v %t", record, ok)
	}
	var finalized, voided, rows int
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &finalized, &voided); err != nil || rows == 0 || finalized != 0 || voided != 0 {
		t.Fatalf("failed void paid or closed the ledger: rows=%d finalized=%d voided=%d %v", rows, finalized, voided, err)
	}
	releaseRetryLedgerVoid(t, db)
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("void-only recovery failed after the database recovered: %v", err)
	}
	if err := db.QueryRow("SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77").Scan(&rows, &finalized, &voided); err != nil || rows == 0 || finalized != 0 || voided != rows {
		t.Fatalf("recovered void did not close exactly once: rows=%d finalized=%d voided=%d %v", rows, finalized, voided, err)
	}
	if _, ok := server.roomSettlementRecoveryFor(77); ok {
		t.Fatal("successful void kept the recovery evidence")
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("void recovery changed the denied decision: %v", decision)
	}
	state, exists := server.worldState().Room(roomID)
	if !exists || len(state.Snapshot().Members) != 2 || state.Snapshot().Phase != roomstate.PhasePreparing {
		t.Fatalf("void recovery changed membership or display: %+v", state.Snapshot())
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(context.Background(), p.UIN)
		if err != nil || profile.GameInfo.ExtPoint != beforeExtPoint[p.UIN] {
			t.Fatalf("void recovery paid a denied reward: %+v %v", profile.GameInfo, err)
		}
	}
}
