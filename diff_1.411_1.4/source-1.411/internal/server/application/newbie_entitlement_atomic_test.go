package application

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func newbieAtomicFixture(t *testing.T) (*PlayerService, *persistence.PlayerStore, string) {
	t.Helper()
	service, store, path := adventureRewardFixture(t, 0)
	for uin, experience := range map[uint32]int64{1: 3_000_000_000, 2: 1_000_000_000} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.ExtPoint = experience
		if err := store.Save(t.Context(), uin, profile); err != nil {
			t.Fatal(err)
		}
	}
	return service, store, path
}

func newbieAtomicBackground(t *testing.T, service *PlayerService) {
	t.Helper()
	if _, err := service.ReconcileNewbieWeeks(context.Background(), time.Now()); err != nil {
		t.Fatalf("background maintenance failed: %v", err)
	}
}

func newbieAtomicPoints(t *testing.T, store *persistence.PlayerStore, uin uint32) uint32 {
	t.Helper()
	points, err := store.NewbieWeekPoints(context.Background(), uin, game.NewbieWeekKey(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	return points
}

// A previous run's finalized ledger must never authorize this run's staged but
// uncommitted newbie award. A legitimate final SQL in the same run must award
// exactly once, and the same UIN may win again when a later run reuses the
// numeric game ID.
func TestNewbieEntitlementRequiresSameRunAtomicCommit(t *testing.T) {
	serviceA, store, path := newbieAtomicFixture(t)
	requests := []AdventureSettlementRequest{newbieFinalRequest(1, 7, 150_001, true), newbieFinalRequest(2, 7, 150_001, true)}
	if _, err := serviceA.ApplyAdventureSettlements(context.Background(), requests); err != nil {
		t.Fatal(err)
	}
	if points := newbieAtomicPoints(t, store, 1); points != 1 {
		t.Fatalf("run A veteran points = %d", points)
	}

	// Run B reuses game 7. Stage and then fail only the final reward SQL.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER fail_newbie_run_b BEFORE UPDATE ON local_players WHEN NEW.uin=2 BEGIN SELECT RAISE(ABORT,'newbie run B reward failure'); END`); err != nil {
		t.Fatal(err)
	}
	serviceB, err := NewPlayerService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := serviceB.ApplyAdventureSettlements(context.Background(), requests); err == nil {
		t.Fatal("failed final SQL unexpectedly committed")
	}
	var committed, applied int
	if err := db.QueryRow(`SELECT committed,applied FROM player_newbie_award_staging WHERE run_nonce=(SELECT run_nonce FROM player_newbie_award_staging WHERE game_id=7 AND uin=1 AND run_nonce<>'' ORDER BY staged_ns DESC LIMIT 1) AND game_id=7 AND uin=1`).Scan(&committed, &applied); err != nil {
		t.Fatal(err)
	}
	if committed != 0 || applied != 0 {
		t.Fatalf("failed run B staging became payable: committed=%d applied=%d", committed, applied)
	}
	newbieAtomicBackground(t, serviceB)
	if points := newbieAtomicPoints(t, store, 1); points != 1 {
		t.Fatalf("background used a foreign run's finalized row: points=%d", points)
	}
	var runBLedger int
	if err := db.QueryRow(`SELECT COUNT(*) FROM player_newbie_point_ledger WHERE game_id=7 AND uin=1`).Scan(&runBLedger); err != nil {
		t.Fatal(err)
	}
	if runBLedger != 1 {
		t.Fatalf("failed run B wrote a point ledger row: %d", runBLedger)
	}

	// A legitimate run B final transaction commits the entitlement exactly once.
	if _, err := db.Exec(`DROP TRIGGER fail_newbie_run_b`); err != nil {
		t.Fatal(err)
	}
	if _, err := serviceB.ApplyAdventureSettlements(context.Background(), requests); err != nil {
		t.Fatal(err)
	}
	if points := newbieAtomicPoints(t, store, 1); points != 2 {
		t.Fatalf("run B did not add exactly one point: %d", points)
	}
	newbieAtomicBackground(t, serviceB)
	if _, err := serviceB.ApplyAdventureSettlements(context.Background(), requests); err != nil {
		t.Fatal(err)
	}
	newbieAtomicBackground(t, serviceB)
	if points := newbieAtomicPoints(t, store, 1); points != 2 {
		t.Fatalf("replay/background duplicated run B: %d", points)
	}
	var ledgers, distinctRuns int
	if err := db.QueryRow(`SELECT COUNT(*),COUNT(DISTINCT run_nonce) FROM player_newbie_point_ledger WHERE game_id=7 AND uin=1`).Scan(&ledgers, &distinctRuns); err != nil {
		t.Fatal(err)
	}
	if ledgers != 2 || distinctRuns != 2 {
		t.Fatalf("same UIN cross-run game ID was deduplicated: ledgers=%d runs=%d", ledgers, distinctRuns)
	}

	// A legacy staging row with no run identity is never unlocked by any
	// historical finalized ledger.
	if _, err := db.Exec(`INSERT INTO player_newbie_award_staging(run_nonce,game_id,uin,week_start,points,newbie_count,staged_unix,staged_ns,applied,committed) VALUES('',99,1,?,1,1,1,1000000000,0,0)`, game.NewbieWeekKey(time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO adventure_reward_ledger(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix,ranking_base_courage,award_multiplier,clear_time_violated,victory_money,route_id,money_policy_json) VALUES('0123456789abcdef0123456789abcdef',99,1,'',1,1,1,1,150001,1,0,0,0,0,1,1,1,1,0,0,0,'null')`); err != nil {
		t.Fatal(err)
	}
	newbieAtomicBackground(t, serviceA)
	if points := newbieAtomicPoints(t, store, 1); points != 2 {
		t.Fatalf("legacy unscoped staging was auto-authorized: %d", points)
	}
}
