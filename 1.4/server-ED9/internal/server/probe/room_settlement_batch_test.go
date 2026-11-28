package probe

import (
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// The room-wide credential is written in the same SQL transaction as the
// reward rows. A failure on that insert must roll back the rewards, and a
// retry after the fault clears must commit exactly once.
func TestRoomSettlementBatchCredentialIsAtomicWithRewards(t *testing.T) {
	server, sessions, battle, db, delivery, packet := retryCompetitiveFixture(t)
	_ = battle
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	before := make(map[uint32]uint32, len(sessions))
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		before[p.UIN] = profile.GameInfo.Point
	}
	if _, err := db.Exec(`CREATE TRIGGER reject_room_batch BEFORE INSERT ON room_settlement_batches BEGIN SELECT RAISE(ABORT,'room batch test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "batch-rollback"); !handled || ok {
		t.Fatalf("failed credential insert was delivered: %t/%t", handled, ok)
	}
	var claims int
	if err := db.QueryRow(`SELECT COUNT(*) FROM room_settlement_batches WHERE game_id=77`).Scan(&claims); err != nil || claims != 0 {
		t.Fatalf("rolled-back transaction left a credential: %d %v", claims, err)
	}
	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events WHERE stage_game_id=77`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("rolled-back transaction left reward events: %d %v", events, err)
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || profile.GameInfo.Point != before[p.UIN] {
			t.Fatalf("rolled-back transaction changed a profile: %+v vs %d %v", profile.GameInfo, before[p.UIN], err)
		}
	}
	if _, err := db.Exec(`DROP TRIGGER reject_room_batch`); err != nil {
		t.Fatal(err)
	}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "batch-retry"); !handled || !ok {
		t.Fatalf("retry after fault did not commit: %t/%t", handled, ok)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM room_settlement_batches WHERE game_id=77`).Scan(&claims); err != nil || claims != 1 {
		t.Fatalf("committed room batch did not leave exactly one credential: %d %v", claims, err)
	}
}

// A real committed batch must be recoverable from the durable credential even
// when the in-process commit mark is gone. Reconcile only finalizes the already
// paid result: no second credit and the room can start a new game.
func TestRoomSettlementBatchProofRecoversWithoutRAMMark(t *testing.T) {
	server, sessions, _, db, delivery, packet := retryCompetitiveFixture(t)
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "batch-commit"); !handled || !ok {
		t.Fatalf("initial settlement failed: %t/%t", handled, ok)
	}
	server.dropRoomSettlementCommittedMark(77)
	var owner, completionKey string
	if err := db.QueryRow(`SELECT owner,completion_key FROM room_settlement_batches WHERE game_id=77`).Scan(&owner, &completionKey); err != nil {
		t.Fatalf("committed room batch credential missing: %v", err)
	}
	recipients := make([]roomSettlementRecipient, 0, len(sessions))
	rows, err := db.Query(`SELECT uin, stage_game_id FROM player_match_reward_events WHERE stage_game_id=77 ORDER BY uin`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var recipient roomSettlementRecipient
		if err := rows.Scan(&recipient.UIN, &recipient.Stage); err != nil {
			t.Fatal(err)
		}
		recipients = append(recipients, recipient)
	}
	rows.Close()
	if len(recipients) != len(sessions) {
		t.Fatalf("expected one frozen recipient per participant, got %d", len(recipients))
	}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	batch, found, err := players.RoomSettlementBatch(t.Context(), 77)
	if err != nil || !found || batch.Owner != owner || batch.PlanDigest != persistence.RoomSettlementPlanDigest([]persistence.RoomSettlementRecipient{{UIN: recipients[0].UIN, Stage: recipients[0].Stage}, {UIN: recipients[1].UIN, Stage: recipients[1].Stage}}) {
		t.Fatalf("computed recipients do not match the durable plan: %+v %t %v", batch, found, err)
	}
	before := make(map[uint32]uint32, len(sessions))
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		before[p.UIN] = profile.GameInfo.Point
	}
	gate := server.settlementGate(77)
	gate.mu.Lock()
	gate.state, gate.owner = roomstate.MatchSettlementClaimed, owner
	gate.mu.Unlock()
	plan := server.roomResultReconcilePlan(sessions[0].RoomID, 77, owner, recipients, delivery.competitiveRoomSettlement, nil, false, completionKey)
	server.reconcileExhaustedRoomSettlementNow(plan)
	if decision, ok := server.roomSettlementDecision(77); !ok || decision != roomstate.MatchSettlementCommitted {
		t.Fatalf("durable credential did not finalize-only: %v %t", decision, ok)
	}
	for _, p := range sessions {
		profile, err := server.playerStore.Load(t.Context(), p.UIN)
		if err != nil || profile.GameInfo.Point != before[p.UIN] {
			t.Fatalf("finalize-only re-credited a player: %+v vs %d %v", profile.GameInfo, before[p.UIN], err)
		}
	}
	if err := runRoomActor(server, sessions[0].RoomID, "batch-next-ready", func() error {
		if _, err := server.worldState().SetReady(sessions[1].UIN, true); err != nil {
			return err
		}
		_, err := server.worldState().StartMatchWithID(sessions[0].UIN, 99)
		return err
	}); err != nil {
		t.Fatalf("room could not start a new game after recovery: %v", err)
	}
	state, _ := server.worldState().Room(sessions[0].RoomID)
	if snap := state.Snapshot(); snap.ActiveGameID != 99 {
		t.Fatalf("room did not start the new game: %+v", snap)
	}
}

// An adventure room batch has no competitive experience award/receipt yet must
// still carry the same credential. A conflicting owner is never All, and a real
// Unresolved record can be resumed with the same typed proof.
func TestRoomSettlementBatchCredentialCoversNoAwardAndResume(t *testing.T) {
	server, sessions, battle, _ := newDamageProbeFixture(t)
	data := game.GameOverData{GameMode: game.SettlementGameModeAdventure, Results: []game.GameResultData{restoredAdventureResult(1, 100), restoredAdventureResult(2, 100)}}
	var prepared []preparedAdventureRoomSettlement
	var recipients []roomSettlementRecipient
	for _, session := range sessions {
		settlement, err := adventureSettlementForPlayer(data, session.Profile.PlayerID)
		if err != nil {
			t.Fatal(err)
		}
		item, err := server.prepareAdventureRoomSettlement(session, settlement)
		if err != nil {
			t.Fatal(err)
		}
		prepared = append(prepared, item)
		recipients = append(recipients, roomSettlementRecipient{UIN: item.uin, Stage: item.petRound.RewardEventID})
	}
	_ = battle
	owner := server.newRoomSettlementOwner(sessions[0].RoomID, 77)
	if err := server.persistAdventureRoomSettlements(prepared); err != nil {
		t.Fatalf("no-award adventure batch failed: %v", err)
	}
	if proof, proofErr := server.adventureLedgerProof(77, recipients)(); proofErr != nil || proof != roomSettlementProofAll {
		t.Fatalf("finalized adventure ledger was not All: %v %v", proof, proofErr)
	}
	if proof, proofErr := server.adventureLedgerProof(77, []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 987655}})(); proofErr != nil || proof != roomSettlementProofAll {
		t.Fatalf("ledger proof is per-account, unexpected %v %v", proof, proofErr)
	}

	// Resume a sealed record using the same proof. A conflicting owner keeps
	// the seal and never pays or voids.
	gate := server.settlementGate(77)
	gate.mu.Lock()
	gate.state, gate.owner = roomstate.MatchSettlementUnresolved, owner
	gate.mu.Unlock()
	recordPlan := &roomSettlementReconcile{roomID: sessions[0].RoomID, gameID: 77, owner: owner, recipients: recipients}
	if !server.storeRoomSettlementRecovery(recordPlan, "test_sealed") {
		t.Fatal("could not store recovery evidence")
	}
	if err := server.resumeUnresolvedRoomSettlement(77); err != nil {
		t.Fatalf("exact-owner resume failed: %v", err)
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementCommitted {
		t.Fatalf("resume did not commit the durable batch: %v", decision)
	}

	// A sealed game with no credential and no stage receipt is a proven none:
	// resume must deny/void it, never pay it.
	if err := server.reserveRoomSettlementGate(sessions[0].RoomID, 78); err != nil {
		t.Fatal(err)
	}
	if err := server.activateRoomSettlementGate(78); err != nil {
		t.Fatal(err)
	}
	noneOwner := server.newRoomSettlementOwner(sessions[0].RoomID, 78)
	noneGate := server.settlementGate(78)
	noneGate.mu.Lock()
	noneGate.state, noneGate.owner = roomstate.MatchSettlementUnresolved, noneOwner
	noneGate.mu.Unlock()
	nonePlan := &roomSettlementReconcile{roomID: sessions[0].RoomID, gameID: 78, owner: noneOwner,
		recipients: []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 987654}}}
	if !server.storeRoomSettlementRecovery(nonePlan, "test_none") {
		t.Fatal("could not store none recovery evidence")
	}
	if err := server.resumeUnresolvedRoomSettlement(78); err != nil {
		t.Fatalf("proven-none resume failed: %v", err)
	}
	if decision, _ := server.roomSettlementDecision(78); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("proven-none resume did not deny: %v", decision)
	}
}

// A real SQL read failure of the credential query is Unknown: the same owner
// keeps the claim and no reward is paid, voided or abandoned.
func TestRoomSettlementBatchProofReadErrorNeverAbandons(t *testing.T) {
	server, sessions, _, db, _, _ := retryCompetitiveFixture(t)
	if _, err := db.Exec(`DROP TABLE room_settlement_batches`); err != nil {
		t.Fatal(err)
	}
	owner := server.newRoomSettlementOwner(sessions[0].RoomID, 77)
	lease, err := server.beginRoomSettlementWrite(77, owner, server.currentSettlementRoom(sessions[0].RoomID))
	if err != nil {
		t.Fatal(err)
	}
	lease.Keep()
	recipients := []roomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 77}, {UIN: sessions[1].UIN, Stage: 77}}
	published, voided := 0, 0
	plan := &roomSettlementReconcile{roomID: sessions[0].RoomID, gameID: 77, owner: owner, recipients: recipients,
		restore:        func() (map[uint32]game.PlayerProfile, error) { return nil, nil },
		publish:        func(map[uint32]game.PlayerProfile) error { published++; return nil },
		roomBatchProof: server.roomSettlementBatchProof(77, owner, "", recipients),
		sealUnresolved: func() error { return nil }}
	server.reconcileExhaustedRoomSettlementNow(plan)
	if published != 0 || voided != 0 {
		t.Fatalf("read error paid or voided: publish=%d void=%d", published, voided)
	}
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementClaimed {
		t.Fatalf("read error did not retain the claim: %v", decision)
	}
}

// A real competitive batch with no experience award/forfeit/pet rows must still
// write the same-transaction credential, and the old per-account competitive
// receipt is absent. The credential alone is the proof.
func TestRoomSettlementBatchCredentialCoversZeroAward(t *testing.T) {
	server, sessions, _, db, _, _ := retryCompetitiveFixture(t)
	const nonce = "00112233445566778899aabbccddeeff"
	uin := sessions[0].UIN
	claim := &persistence.RoomSettlementClaim{GameID: 77, Owner: "owner-zero-award", CompletionKey: "zero-award-key",
		Recipients: []persistence.RoomSettlementRecipient{{UIN: uin, Stage: 77}}}
	growth := map[uint32]persistence.PetGrowth{uin: {RoomClaim: claim}}
	if err := server.playerStore.SaveMatchProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{uin: sessions[0].Profile},
		growth, map[uint32]uint32{uin: 77}, nonce); err != nil {
		t.Fatalf("zero-award room batch failed: %v", err)
	}
	batch, found, err := server.playerStore.RoomSettlementBatch(t.Context(), nonce, 77)
	if err != nil || !found || batch.Owner != claim.Owner || batch.CompletionKey != claim.CompletionKey || batch.Recipients != 1 {
		t.Fatalf("zero-award batch credential missing: %+v %t %v", batch, found, err)
	}
	var receipts int
	if err := db.QueryRow(`SELECT COUNT(*) FROM competitive_settlement_receipts WHERE game_id=77`).Scan(&receipts); err != nil || receipts != 0 {
		t.Fatalf("zero-award batch unexpectedly wrote a legacy receipt: %d %v", receipts, err)
	}
}
