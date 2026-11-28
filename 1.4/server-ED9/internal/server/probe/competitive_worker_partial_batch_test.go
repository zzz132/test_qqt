package probe

import (
	"context"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// A real individual departure after the worker froze its plan must not let the
// whole batch be reported committed: the worker's batch SQL conflicts with the
// departure's stage event, the application must reject the erroneous replay
// (no room marker), and the game must seal without paying the other member.
func TestCompetitiveWorkerPartialDepartureDoesNotCommitWholeBatch(t *testing.T) {
	server, sessions, _, db, delivery, _ := retryCompetitiveFixture(t)
	baseline := make(map[uint32]uint32, len(sessions))
	for _, p := range sessions {
		profile, err := server.playerStore.Load(context.Background(), p.UIN)
		if err != nil {
			t.Fatal(err)
		}
		baseline[p.UIN] = profile.GameInfo.Point
	}
	var once sync.Once
	departureDone := make(chan error, 1)
	server.competitiveWorkerPreClaim = func() {
		once.Do(func() {
			departureDone <- server.commitCompetitiveSettlement(sessions[1], competitiveSettlementCommit{Result: game.GameResultLoss}, sessions[1].connectionID)
		})
	}
	if err := runRoomActor(server, sessions[0].RoomID, "start-worker-with-departure", func() error {
		return server.completeRoomResultOnRoomActor(sessions[0].RoomID, 77, delivery.competitiveRoomSettlement, nil, "qqt_competitive_partial_departure", false)
	}); err != nil {
		t.Fatalf("worker start: %v", err)
	}
	select {
	case departErr := <-departureDone:
		if departErr != nil {
			t.Fatalf("real individual departure failed: %v", departErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker pre-claim hook never produced the real departure")
	}
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		decision, ok := server.roomSettlementDecision(77)
		if ok && decision == roomstate.MatchSettlementUnresolved {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	decision, _ := server.roomSettlementDecision(77)
	if decision != roomstate.MatchSettlementUnresolved {
		t.Fatalf("partial departure batch ended at %d, want unresolved", decision)
	}
	var markers int
	if err := db.QueryRow(`SELECT COUNT(*) FROM room_settlement_batches WHERE game_id=77`).Scan(&markers); err != nil || markers != 0 {
		t.Fatalf("partial batch wrote a room marker: %d %v", markers, err)
	}
	var departureEvents int
	if err := db.QueryRow("SELECT COUNT(*) FROM player_match_reward_events WHERE uin=? AND stage_game_id=77", sessions[1].UIN).Scan(&departureEvents); err != nil || departureEvents == 0 {
		t.Fatalf("real departure stage event missing: %d %v", departureEvents, err)
	}
	other, err := server.playerStore.Load(context.Background(), sessions[0].UIN)
	if err != nil || other.GameInfo.Point != baseline[sessions[0].UIN] {
		t.Fatalf("non-departed member was paid by a denied batch: %+v %v", other.GameInfo, err)
	}
	state, exists := server.worldState().Room(sessions[0].RoomID)
	if !exists || len(state.Snapshot().Members) != 2 {
		t.Fatalf("sealing removed actual members: %+v", state.Snapshot())
	}
}
