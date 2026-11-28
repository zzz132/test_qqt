package probe

import (
	"context"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// The admission fallback for a full worker queue must use the same owner,
// frozen recipients and recovery plan, so its SQL carries a credential.
func TestCompetitiveWorkerFallbackUsesCapturedSettlementPlan(t *testing.T) {
	server, sessions, _, db, delivery, _ := retryCompetitiveFixture(t)
	server.competitiveCompletionOnce.Do(func() { server.competitiveCompletionSlots = make(chan struct{}, 64) })
	for index := 0; index < cap(server.competitiveCompletionSlots); index++ {
		server.competitiveCompletionSlots <- struct{}{}
	}
	err := runRoomActor(server, sessions[0].RoomID, "fill-all-workers", func() error {
		return server.completeRoomResultOnRoomActor(sessions[0].RoomID, 77, delivery.competitiveRoomSettlement, nil, "qqt_competitive_queue_full_fallback", false)
	})
	if !retryableRoomRewardWrite(err) {
		t.Fatalf("full queue was not a retryable admission failure: %v", err)
	}
	deadline := time.Now().Add(25 * time.Second)
	var claims int
	for time.Now().Before(deadline) {
		if err := db.QueryRow(`SELECT COUNT(*) FROM room_settlement_batches WHERE game_id=77`).Scan(&claims); err == nil && claims == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if claims != 1 {
		t.Fatal("worker fallback committed no room batch credential")
	}
	waitRetryState(t, server, sessions[0].RoomID, roomstate.PhasePreparing)
	for _, p := range sessions {
		stored, loadErr := server.playerStore.Load(t.Context(), p.UIN)
		if loadErr != nil || stored.GameInfo.Point <= 1000000 {
			t.Fatalf("worker fallback lost the reward: %+v %v", stored.GameInfo, loadErr)
		}
	}
}

// A changed live set must never overwrite the first attempt's frozen scope
// after its SQL committed. The old 2-account marker must drive finalize-only.
func TestCompetitiveReconcileKeepsOriginalScopeAfterDeparture(t *testing.T) {
	server, sessions, _, db, delivery, packet := retryCompetitiveFixture(t)
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "scope-original"); !handled || !ok {
		t.Fatalf("initial settlement failed: %t/%t", handled, ok)
	}
	server.dropRoomSettlementCommittedMark(77)
	owner := delivery.competitiveRoomSettlement.SettlementOwner
	var completionKey string
	if err := db.QueryRow(`SELECT completion_key FROM room_settlement_batches WHERE game_id=77`).Scan(&completionKey); err != nil {
		t.Fatal(err)
	}
	var frozen []roomSettlementRecipient
	rows, queryErr := db.Query(`SELECT uin, stage_game_id FROM player_match_reward_events WHERE stage_game_id=77 ORDER BY uin`)
	if queryErr != nil {
		t.Fatal(queryErr)
	}
	for rows.Next() {
		var recipient roomSettlementRecipient
		if err := rows.Scan(&recipient.UIN, &recipient.Stage); err != nil {
			t.Fatal(err)
		}
		frozen = append(frozen, recipient)
	}
	rows.Close()
	if len(frozen) != 2 {
		t.Fatalf("expected a two-account frozen plan, got %d", len(frozen))
	}
	if err := runRoomActor(server, sessions[0].RoomID, "one-member-leaves", func() error {
		_, err := server.worldState().LeaveRoom(sessions[1].UIN, roomstate.LeaveVoluntary)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sessions[1].setRoomID(0)
	gate := server.settlementGate(77)
	gate.mu.Lock()
	gate.state, gate.owner = roomstate.MatchSettlementClaimed, owner
	gate.mu.Unlock()
	commit := *delivery.competitiveRoomSettlement
	commit.Recipients = &frozen
	commit.SettlementOwner = owner
	err := runRoomActor(server, sessions[0].RoomID, "scope-reprepare", func() error {
		return server.completeCompetitiveRoomMatchOnRoomActor(sessions[0], sessions[0].connectionID, commit)
	})
	if err == nil {
		t.Fatal("a shrunken live set replaced the frozen scope")
	}
	if len(frozen) != 2 {
		t.Fatalf("frozen scope was overwritten with %d recipients", len(frozen))
	}
	plan := server.roomResultReconcilePlan(sessions[0].RoomID, 77, owner, frozen, &commit, nil, false, completionKey)
	server.reconcileExhaustedRoomSettlementNow(plan)
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementCommitted {
		t.Fatalf("original two-account marker did not finalize-only: %v", decision)
	}
	for _, p := range sessions {
		stored, loadErr := server.playerStore.Load(t.Context(), p.UIN)
		if loadErr != nil || stored.GameInfo.Point <= 1000000 {
			t.Fatalf("scope recovery changed a paid account: %+v %v", stored.GameInfo, loadErr)
		}
	}
}

// Old per-account competitive receipts (a departure can write them) must not
// be accepted as proof that the room batch committed.
func TestWorkerFastRecoveryRequiresRoomMarker(t *testing.T) {
	server, sessions, _, db, delivery, packet := retryCompetitiveFixture(t)
	delivery.settlementRetry = &roomCompletionRetry{deadline: time.Now().Add(roomSettlementRetryTimeout)}
	if handled, ok := server.deliverCompletedRoomGameOver(delivery, packet, "seed-receipt"); !handled || !ok {
		t.Fatalf("seed settlement failed: %t/%t", handled, ok)
	}
	var nonce string
	if err := db.QueryRow(`SELECT run_nonce FROM competitive_settlement_receipts LIMIT 1`).Scan(&nonce); err != nil {
		t.Fatalf("no seed receipt nonce: %v", err)
	}
	for _, p := range sessions {
		if _, err := db.Exec(`INSERT INTO competitive_settlement_receipts(run_nonce,game_id,uin,payload) VALUES(?,?,?,?)`, nonce, 778, p.UIN, `{"CompletionKey":""}`); err != nil {
			t.Fatalf("seed departure receipt: %v", err)
		}
	}
	claim := &persistence.RoomSettlementClaim{GameID: 778, Owner: "owner-r", CompletionKey: "key-r",
		Recipients: []persistence.RoomSettlementRecipient{{UIN: sessions[0].UIN, Stage: 778}, {UIN: sessions[1].UIN, Stage: 778}}}
	prepared := make([]preparedCompetitiveRoomSettlement, 0, len(sessions))
	for _, p := range sessions {
		item, err := server.prepareCompetitiveRoomSettlement(p, competitiveSettlementCommit{Result: game.GameResultLoss}, 0)
		if err != nil {
			t.Fatal(err)
		}
		item.petRound.GameID = 778
		item.petRound.RewardEventID = 778
		item.petRound.RoomClaim = claim
		prepared = append(prepared, item)
	}
	err := server.persistOrRecoverCompetitiveCompletion(prepared)
	players, _ := server.players()
	_, marker, markerErr := players.RoomSettlementBatch(context.Background(), 778)
	if markerErr != nil {
		t.Fatal(markerErr)
	}
	if err == nil && !marker {
		t.Fatal("old departure receipts were accepted as a committed room batch")
	}
}
