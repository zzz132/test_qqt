package probe

import (
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
)

func waitDeniedState(t *testing.T, server *Server, roomID uint16, phase roomstate.Phase, wait time.Duration) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		state, exists := server.worldState().Room(roomID)
		if exists && state.Snapshot().Phase == phase {
			if err := runRoomActor(server, roomID, "denied-state-drain", func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	state, _ := server.worldState().Room(roomID)
	t.Fatalf("room did not reach phase %d: %+v", phase, state.Snapshot())
}

// A denied game whose unpaid escrow void keeps failing must still close only
// the observable match (members retained, no payment), then finish the bounded
// void retry once the database recovers.
func TestDeniedSettlementDisplayClosesBeforeEscrowVoidRecovers(t *testing.T) {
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
	rejectRetrySettlement(t, db)
	rejectRetryLedgerVoid(t, db)
	roomID := sessions[0].RoomID
	if err := adventureBattle.ConfigureTimeLimit(time.Millisecond); err != nil {
		t.Fatal(err)
	}
	server.scheduleAdventureTimeout(adventureTimeoutSchedule{RoomID: roomID, GameID: 77, Battle: adventureBattle})
	retryTimerWaitSettling(t, server, roomID, 0)
	waitDeniedState(t, server, roomID, roomstate.PhasePreparing, 30*time.Second)
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("denied game did not stay abandoned: %v", decision)
	}
	state, _ := server.worldState().Room(roomID)
	if members := len(state.Snapshot().Members); members != 2 {
		t.Fatalf("display close removed actual members: %d", members)
	}
	var rows, finalized, voided int
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77`).Scan(&rows, &finalized, &voided); err != nil || rows != 2 || finalized != 0 || voided != 0 {
		t.Fatalf("blocked cleanup paid or closed the ledger: rows=%d finalized=%d voided=%d %v", rows, finalized, voided, err)
	}
	releaseRetryLedgerVoid(t, db)
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(finalized),0), COALESCE(SUM(voided),0) FROM adventure_reward_ledger WHERE game_id=77`).Scan(&rows, &finalized, &voided); err == nil && voided == rows && rows != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rows == 0 || finalized != 0 || voided != rows {
		t.Fatalf("bounded retry did not void the unpaid ledger exactly: rows=%d finalized=%d voided=%d", rows, finalized, voided)
	}
	waitRetryBattleRemoved(t, server, 77, true)
	if decision, _ := server.roomSettlementDecision(77); decision != roomstate.MatchSettlementAbandoned {
		t.Fatalf("late void reopened the denied decision: %v", decision)
	}
}
