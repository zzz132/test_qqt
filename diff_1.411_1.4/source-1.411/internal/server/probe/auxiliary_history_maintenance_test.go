package probe

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// These tests use a disposable SQLite store and the real maintenance entry.
// They do not record a production database read or deployment.

type auxiliaryMaintenanceFixture struct {
	server *Server
	store  *persistence.PlayerStore
	seed   *sql.DB
	logs   *bytes.Buffer
	now    time.Time
}

func newAuxiliaryMaintenanceFixture(t *testing.T) *auxiliaryMaintenanceFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	seed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seed.Close() })
	if _, err = seed.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 500
	if err = store.Save(context.Background(), 1, profile); err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	return &auxiliaryMaintenanceFixture{
		server: &Server{playerStore: store, logWriter: logs, serverLifecycle: newServerLifecycle()},
		store:  store, seed: seed, logs: logs,
		now: time.Date(2026, 11, 11, 20, 0, 0, 0, time.FixedZone("Beijing", 8*60*60)),
	}
}

func (fixture *auxiliaryMaintenanceFixture) insertReceipt(t *testing.T, index int, day string) {
	t.Helper()
	if _, err := fixture.seed.Exec(`INSERT INTO match_money_receipts(run_nonce,stage_game_id,uin,bucket,day,requested,awarded,daily_limit,daily_total) VALUES(?,?,?,?,?,?,?,?,?)`,
		fmt.Sprintf("%032d", index), index, 1, "competitive", day, 100, 100, 1000, 100); err != nil {
		t.Fatal(err)
	}
}

func (fixture *auxiliaryMaintenanceFixture) insertRecent(t *testing.T, at int64) {
	t.Helper()
	if _, err := fixture.seed.Exec(`INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change) VALUES(?,1,1,1)`, at); err != nil {
		t.Fatal(err)
	}
}

func (fixture *auxiliaryMaintenanceFixture) count(t *testing.T, table string) int {
	t.Helper()
	var count int
	if err := fixture.seed.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (fixture *auxiliaryMaintenanceFixture) seedProtectedRows(t *testing.T) {
	t.Helper()
	nonce := strings.Repeat("s", 32)
	for _, statement := range []string{
		`INSERT INTO player_match_reward_events(uin,run_nonce,stage_game_id,applied_utc) VALUES(1,'` + nonce + `',123,'2026-10-01T00:00:00Z')`,
		`INSERT INTO adventure_reward_ledger(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix) VALUES('` + nonce + `',999,1,'',0,0,0,0,0,0,1,1,0,0,0,0)`,
		`INSERT INTO competitive_settlement_receipts(run_nonce,game_id,uin,payload) VALUES('` + nonce + `',999,1,'{}')`,
		`INSERT INTO room_settlement_batches(run_nonce,game_id,owner,plan_digest,completion_key,recipients,created_unix) VALUES('` + nonce + `',999,'owner','digest','key',1,0)`,
		`INSERT INTO player_daily_money(uin,day,money) VALUES(1,'2026-11-01',777)`,
		`INSERT INTO player_daily_adventure_money(uin,day,money) VALUES(1,'2026-11-01',888)`,
	} {
		if _, err := fixture.seed.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAuxiliaryHistoryMaintenanceEntryPrunesBoundedAuxiliaryRowsOnly(t *testing.T) {
	fixture := newAuxiliaryMaintenanceFixture(t)
	fixture.insertReceipt(t, 1, "2026-11-01") // expired
	fixture.insertReceipt(t, 2, "2026-11-10") // yesterday, retained
	fixture.insertReceipt(t, 3, "2026-02-30") // impossible day, retained
	fixture.insertRecent(t, fixture.now.UTC().Add(-49*time.Hour).Unix())
	fixture.insertRecent(t, fixture.now.UTC().Add(-time.Hour).Unix())
	fixture.seedProtectedRows(t)
	protected := []string{"player_match_reward_events", "adventure_reward_ledger", "competitive_settlement_receipts", "room_settlement_batches", "player_daily_money", "player_daily_adventure_money"}
	before := map[string]int{}
	for _, table := range protected {
		before[table] = fixture.count(t, table)
	}
	gated, err := fixture.store.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}

	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now)

	if got := fixture.count(t, "match_money_receipts"); got != 2 {
		t.Fatalf("auxiliary receipts after maintenance=%d, want 2", got)
	}
	var expiredReceipts int
	if err = fixture.seed.QueryRow(`SELECT COUNT(*) FROM match_money_receipts WHERE day='2026-11-01'`).Scan(&expiredReceipts); err != nil || expiredReceipts != 0 {
		t.Fatalf("expired receipt remained: %d %v", expiredReceipts, err)
	}
	if got := fixture.count(t, "player_recent_base_changes"); got != 1 {
		t.Fatalf("recent base changes after maintenance=%d, want 1", got)
	}
	for _, table := range protected {
		if got := fixture.count(t, table); got != before[table] {
			t.Fatalf("%s changed by maintenance: %d -> %d", table, before[table], got)
		}
	}
	after, err := fixture.store.Load(t.Context(), 1)
	if err != nil || after.GameInfo.Money != gated.GameInfo.Money || after.GameInfo.Money != 500 {
		t.Fatalf("wallet changed by maintenance: %d -> %d (%v)", gated.GameInfo.Money, after.GameInfo.Money, err)
	}
	if !strings.Contains(fixture.logs.String(), `"event":"auxiliary_history_pruned"`) ||
		!strings.Contains(fixture.logs.String(), "money_receipts_1_recent_base_changes_1_receipt_cutoff_2026-11-09") {
		t.Fatalf("missing bounded retention summary: %s", fixture.logs.String())
	}
	if fixture.server.auxiliaryHistoryRunning.Load() {
		t.Fatal("maintenance left its reentrancy flag set")
	}
}

func TestAuxiliaryHistoryMaintenanceIsReentrancySafeAndSilentWhenEmpty(t *testing.T) {
	fixture := newAuxiliaryMaintenanceFixture(t)
	fixture.insertReceipt(t, 1, "2026-11-01")
	fixture.server.auxiliaryHistoryRunning.Store(true)
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now)
	if got := fixture.count(t, "match_money_receipts"); got != 1 || fixture.logs.Len() != 0 {
		t.Fatalf("overlapping round ran: receipts=%d logs=%q", got, fixture.logs.String())
	}
	fixture.server.auxiliaryHistoryRunning.Store(false)
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now)
	if got := fixture.count(t, "match_money_receipts"); got != 0 {
		t.Fatalf("maintenance did not prune: %d", got)
	}
	quiet := fixture.logs.Len()
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now)
	if fixture.logs.Len() != quiet {
		t.Fatalf("empty round logged: %s", fixture.logs.String())
	}
}

func TestAuxiliaryHistoryMaintenanceThrottlesWarningsAndSkipsCancellation(t *testing.T) {
	fixture := newAuxiliaryMaintenanceFixture(t)
	fixture.insertReceipt(t, 1, "2026-11-01")
	if _, err := fixture.seed.Exec(`CREATE TRIGGER auxiliary_receipt_delete_abort BEFORE DELETE ON match_money_receipts
		BEGIN SELECT RAISE(ABORT,'injected auxiliary retention failure'); END`); err != nil {
		t.Fatal(err)
	}
	warnings := func() int {
		return strings.Count(fixture.logs.String(), `"event":"auxiliary_history_retention_failed"`)
	}
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now)
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now.Add(5*time.Minute))
	if got := warnings(); got != 1 {
		t.Fatalf("warnings within an hour=%d, want 1: %s", got, fixture.logs.String())
	}
	fixture.server.maintainAuxiliaryHistory(t.Context(), fixture.now.Add(2*time.Hour))
	if got := warnings(); got != 2 {
		t.Fatalf("warnings after an hour=%d, want 2: %s", got, fixture.logs.String())
	}
	if _, err := fixture.seed.Exec(`DROP TRIGGER auxiliary_receipt_delete_abort`); err != nil {
		t.Fatal(err)
	}
	fixture.insertReceipt(t, 2, "2026-11-02")
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	fixture.server.maintainAuxiliaryHistory(canceled, fixture.now.Add(3*time.Hour))
	if got := warnings(); got != 2 {
		t.Fatalf("cancellation logged a failure: %d", got)
	}
	if got := fixture.count(t, "match_money_receipts"); got != 2 {
		t.Fatalf("canceled maintenance deleted receipts: %d", got)
	}
}

func TestAuxiliaryHistoryMaintenanceWorkerRunsAndStops(t *testing.T) {
	fixture := newAuxiliaryMaintenanceFixture(t)
	fixture.insertReceipt(t, 1, "2026-11-01")
	ctx, cancel := context.WithCancel(t.Context())
	fixture.server.wg.Add(1)
	go fixture.server.runAuxiliaryHistoryMaintenance(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for fixture.count(t, "match_money_receipts") != 0 {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("maintenance worker did not prune its first bounded batch")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	stopped := make(chan struct{})
	go func() { fixture.server.wg.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("maintenance worker did not stop after cancellation")
	}
	if !strings.Contains(fixture.logs.String(), `"event":"auxiliary_history_pruned"`) {
		t.Fatalf("worker did not log its nonzero round: %s", fixture.logs.String())
	}
}

// Close waits for background workers before it closes closeDone. The worker
// must therefore stop on done even when Start's caller has not canceled ctx.
func TestAuxiliaryHistoryMaintenanceStopsOnServerShutdown(t *testing.T) {
	fixture := newAuxiliaryMaintenanceFixture(t)
	fixture.server.wg.Add(1)
	go fixture.server.runAuxiliaryHistoryMaintenance(context.Background())
	close(fixture.server.done)
	stopped := make(chan struct{})
	go func() { fixture.server.wg.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("maintenance waited for closeDone while shutdown waits for workers")
	}
	select {
	case <-fixture.server.closeDone:
		t.Fatal("test must exercise shutdown before closeDone")
	default:
	}
}
