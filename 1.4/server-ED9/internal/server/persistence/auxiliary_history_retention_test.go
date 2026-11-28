package persistence

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// All stores here are disposable SQLite files in t.TempDir. These tests do not
// touch a deployed database, and logical row deletion is not a VACUUM or a
// claim that the database file shrinks.

func insertAuxiliaryReceipt(t *testing.T, store *PlayerStore, index int, day string) {
	t.Helper()
	if _, err := store.db.Exec(`INSERT INTO match_money_receipts(run_nonce,stage_game_id,uin,bucket,day,requested,awarded,daily_limit,daily_total) VALUES(?,?,?,?,?,?,?,?,?)`,
		fmt.Sprintf("%032d", index), index, 1, "competitive", day, 100, 100, 1000, 100); err != nil {
		t.Fatal(err)
	}
}

func storedAuxiliaryReceiptDays(t *testing.T, store *PlayerStore) []string {
	t.Helper()
	rows, err := store.db.Query(`SELECT day FROM match_money_receipts ORDER BY day`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	days := []string{}
	for rows.Next() {
		var day string
		if err = rows.Scan(&day); err != nil {
			t.Fatal(err)
		}
		days = append(days, day)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return days
}

func storedRecentChangeTimes(t *testing.T, store *PlayerStore) []int64 {
	t.Helper()
	rows, err := store.db.Query(`SELECT recorded_unix FROM player_recent_base_changes ORDER BY recorded_unix`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	times := []int64{}
	for rows.Next() {
		var at int64
		if err = rows.Scan(&at); err != nil {
			t.Fatal(err)
		}
		times = append(times, at)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return times
}

func TestAuxiliaryReceiptRetentionKeepsBeijingBusinessDays(t *testing.T) {
	store := newRankingTestStore(t)
	indexes, err := store.db.Query(`PRAGMA index_list(match_money_receipts)`)
	if err != nil {
		t.Fatal(err)
	}
	foundDayIndex := false
	for indexes.Next() {
		var sequence, unique, partial int
		var name, origin string
		if err = indexes.Scan(&sequence, &name, &unique, &origin, &partial); err != nil {
			indexes.Close()
			t.Fatal(err)
		}
		foundDayIndex = foundDayIndex || name == "match_money_receipts_day"
	}
	if err = indexes.Err(); err != nil {
		indexes.Close()
		t.Fatal(err)
	}
	indexes.Close()
	if !foundDayIndex {
		t.Fatal("match_money_receipts_day index missing")
	}
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
	// Today and the two preceding Beijing business days survive. Malformed
	// days, an impossible calendar day, a future day and unknown text are not
	// guessed from insertion time and must also survive.
	kept := []string{"2026-11-11", "2026-11-10", "2026-11-09", "2026-02-30", "2026-1-1", "not-a-day", "2999-01-01"}
	all := append(append([]string{}, kept...), "2026-11-08")
	for index, day := range all {
		insertAuxiliaryReceipt(t, store, index+1, day)
	}
	if got := AuxiliaryReceiptCutoffDay(now); got != "2026-11-09" {
		t.Fatalf("cutoff day=%s, want 2026-11-09", got)
	}
	deleted, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), now, 100)
	if err != nil || deleted != 1 {
		t.Fatalf("expired receipts deleted=%d err=%v, want 1", deleted, err)
	}
	want := append([]string{}, kept...)
	sort.Strings(want)
	if got := storedAuxiliaryReceiptDays(t, store); !reflect.DeepEqual(got, want) {
		t.Fatalf("retained receipt days=%v, want %v", got, want)
	}
}

func TestAuxiliaryReceiptRetentionAtBeijingMidnightKeepsFortyEightHours(t *testing.T) {
	store := newRankingTestStore(t)
	// At exactly Beijing midnight the day two days back is 48h old and must
	// still be retained; the day three days back is 72h old and expires.
	now := time.Date(2026, 11, 11, 0, 0, 0, 0, chatTomeBeijing)
	for index, day := range []string{"2026-11-10", "2026-11-09", "2026-11-08"} {
		insertAuxiliaryReceipt(t, store, index+1, day)
	}
	deleted, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), now, 100)
	if err != nil || deleted != 1 {
		t.Fatalf("midnight receipts deleted=%d err=%v, want 1", deleted, err)
	}
	if got, want := storedAuxiliaryReceiptDays(t, store), []string{"2026-11-09", "2026-11-10"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("retained receipt days=%v, want %v", got, want)
	}
}

func TestAuxiliaryRecentBaseChangeRetentionUsesRecordedUnix(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	if _, err := store.db.Exec(`DELETE FROM player_recent_base_changes`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
	cutoff := now.UTC().Add(-AuxiliaryRecentBaseChangeRetention).Unix()
	expired, boundary, recent, future := cutoff-1, cutoff, now.Unix()-1, now.Unix()+3600
	for _, at := range []int64{expired, boundary, recent, future} {
		if _, err := store.db.Exec(`INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change) VALUES(?,1000001,1,1)`, at); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := store.PruneAuxiliaryRecentBaseChanges(t.Context(), now, 100)
	if err != nil || deleted != 1 {
		t.Fatalf("expired recent changes deleted=%d err=%v, want 1", deleted, err)
	}
	if got, want := storedRecentChangeTimes(t, store), []int64{boundary, recent, future}; !reflect.DeepEqual(got, want) {
		t.Fatalf("retained recent changes=%v, want %v", got, want)
	}
}

func TestAuxiliaryRetentionStopsAtOneBatchPerTable(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	if _, err := store.db.Exec(`DELETE FROM player_recent_base_changes`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
	cutoff := now.UTC().Add(-AuxiliaryRecentBaseChangeRetention).Unix()
	for index := 0; index < 5; index++ {
		if _, err := store.db.Exec(`INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change) VALUES(?,1000001,1,1)`, cutoff-int64(index+1)); err != nil {
			t.Fatal(err)
		}
	}
	for round, tc := range []struct {
		wantDeleted   int64
		wantRemaining int
	}{{2, 3}, {2, 1}, {1, 0}, {0, 0}} {
		deleted, err := store.PruneAuxiliaryRecentBaseChanges(t.Context(), now, 2)
		if err != nil || deleted != tc.wantDeleted {
			t.Fatalf("round %d deleted=%d err=%v, want %d", round, deleted, err, tc.wantDeleted)
		}
		if remaining := len(storedRecentChangeTimes(t, store)); remaining != tc.wantRemaining {
			t.Fatalf("round %d remaining=%d, want %d", round, remaining, tc.wantRemaining)
		}
	}
}

func TestAuxiliaryRetentionRejectsUnboundedBatchRollsBackAndHonorsCancel(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
	for index := 0; index < 3; index++ {
		insertAuxiliaryReceipt(t, store, index+1, "2026-11-01")
	}
	for _, limit := range []int{0, -1, AuxiliaryRetentionMaxBatch + 1} {
		if _, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), now, limit); err == nil {
			t.Fatalf("batch limit %d was accepted", limit)
		}
	}
	if _, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), time.Time{}, 100); err == nil {
		t.Fatal("zero current time was accepted")
	}
	if got := len(storedAuxiliaryReceiptDays(t, store)); got != 3 {
		t.Fatalf("invalid calls deleted receipts: %d", got)
	}
	// A failing delete must roll back the whole batch in its transaction.
	if _, err := store.db.Exec(`CREATE TRIGGER auxiliary_receipt_delete_abort BEFORE DELETE ON match_money_receipts
		BEGIN SELECT RAISE(ABORT,'injected auxiliary retention failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), now, 100); err == nil {
		t.Fatal("aborted delete reported success")
	}
	if got := len(storedAuxiliaryReceiptDays(t, store)); got != 3 {
		t.Fatalf("failed delete left a partial batch: %d", got)
	}
	if _, err := store.db.Exec(`DROP TRIGGER auxiliary_receipt_delete_abort`); err != nil {
		t.Fatal(err)
	}
	// Cancellation before the statement must not delete anything.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.PruneAuxiliaryMatchMoneyReceipts(canceled, now, 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled retention err=%v", err)
	}
	if got := len(storedAuxiliaryReceiptDays(t, store)); got != 3 {
		t.Fatalf("canceled retention deleted receipts: %d", got)
	}
	deleted, err := store.PruneAuxiliaryMatchMoneyReceipts(t.Context(), now, 100)
	if err != nil || deleted != 3 {
		t.Fatalf("valid retention deleted=%d err=%v, want 3", deleted, err)
	}
}

func TestAuxiliaryRetentionIsolatesPerTableFailure(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	if _, err := store.db.Exec(`DELETE FROM player_recent_base_changes`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
	insertAuxiliaryReceipt(t, store, 1, "2026-11-01")
	expired := now.UTC().Add(-AuxiliaryRecentBaseChangeRetention).Unix() - 60
	if _, err := store.db.Exec(`INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change) VALUES(?,1000001,1,1)`, expired); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TRIGGER auxiliary_receipt_delete_abort BEFORE DELETE ON match_money_receipts
		BEGIN SELECT RAISE(ABORT,'injected auxiliary retention failure'); END`); err != nil {
		t.Fatal(err)
	}
	result, err := store.PruneAuxiliaryHistory(t.Context(), now, 100)
	if err == nil || !strings.Contains(err.Error(), "match money receipts") {
		t.Fatalf("combined retention err=%v", err)
	}
	if result.MoneyReceiptsDeleted != 0 || result.RecentBaseChangesDeleted != 1 {
		t.Fatalf("combined retention result=%+v", result)
	}
	if got := len(storedAuxiliaryReceiptDays(t, store)); got != 1 {
		t.Fatalf("failed table changed: %d", got)
	}
	if got := len(storedRecentChangeTimes(t, store)); got != 0 {
		t.Fatalf("healthy table did not drain: %d", got)
	}
}

// This mirrors the earlier root audit on this source: after the auxiliary
// receipt is removed, player_match_reward_events (ordinary stage) or the
// finalized adventure_reward_ledger row still rejects the replay. It also
// checks that retention does not alter quota, wallet or settlement guards.
func TestAuxiliaryReceiptPruningKeepsReplayGuards(t *testing.T) {
	for _, final := range []bool{false, true} {
		name := "ordinary_stage"
		if final {
			name = "zero_stage_final"
		}
		t.Run(name, func(t *testing.T) {
			store := newRankingTestStore(t)
			saveRankingTestProfile(t, store, 1, 0, 0)
			profile, err := store.Load(t.Context(), 1)
			if err != nil {
				t.Fatal(err)
			}
			profile.GameInfo.Money = 0
			if err = store.Save(t.Context(), 1, profile); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`DELETE FROM player_recent_base_changes`); err != nil {
				t.Fatal(err)
			}
			nonce := strings.Repeat("a", 32)
			const day = "2026-11-01"
			award := MoneyAward{Bucket: "competitive", Day: day, DailyLimit: 1000, Requested: 100}
			stages := map[uint32]uint32{1: 7}
			var rewards []AdventureReward
			if final {
				stages[1] = 0
				award.Bucket = "adventure"
				rewards = []AdventureReward{{UIN: 1, GameID: 7, Ready: true, Final: true, MoneyAward: &award}}
			}
			// Protected sentinels: no retention path may delete these tables.
			if _, err = store.db.Exec(`INSERT INTO player_match_reward_events(uin,run_nonce,stage_game_id,applied_utc) VALUES(1,?,123,'2026-10-01T00:00:00Z')`, strings.Repeat("s", 32)); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`INSERT INTO adventure_reward_ledger(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix) VALUES(?,999,1,'',0,0,0,0,0,0,1,1,0,0,0,0)`, strings.Repeat("s", 32)); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`INSERT INTO competitive_settlement_receipts(run_nonce,game_id,uin,payload) VALUES(?,999,1,'{}')`, strings.Repeat("s", 32)); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`INSERT INTO room_settlement_batches(run_nonce,game_id,owner,plan_digest,completion_key,recipients,created_unix) VALUES(?,999,'owner','digest','key',1,0)`, strings.Repeat("s", 32)); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`INSERT INTO player_daily_money(uin,day,money) VALUES(1,'2026-11-01',777)`); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.Exec(`INSERT INTO player_daily_adventure_money(uin,day,money) VALUES(1,'2026-11-01',888)`); err != nil {
				t.Fatal(err)
			}
			apply := func() (MoneyCredit, error) {
				current, loadErr := store.Load(t.Context(), 1)
				if loadErr != nil {
					return MoneyCredit{}, loadErr
				}
				current.GameInfo.Money += 100
				_, credits, saveErr := store.SaveMoneyMatchProfilesWithPetGrowth(t.Context(),
					map[uint32]game.PlayerProfile{1: current}, nil, stages, nonce, rewards,
					nil, nil, nil, map[uint32]MoneyAward{1: award})
				return credits[1], saveErr
			}
			credit, err := apply()
			if err != nil || credit.Awarded != 100 {
				t.Fatalf("initial award %+v: %v", credit, err)
			}
			quotaTable := "player_daily_money"
			if final {
				quotaTable = "player_daily_adventure_money"
			}
			var quotaAfterAward int
			if err = store.db.QueryRow(`SELECT money FROM `+quotaTable+` WHERE uin=1 AND day=?`, day).Scan(&quotaAfterAward); err != nil {
				t.Fatal(err)
			}
			protected := []string{"player_match_reward_events", "adventure_reward_ledger", "competitive_settlement_receipts", "room_settlement_batches", "player_daily_money", "player_daily_adventure_money"}
			before := map[string]int{}
			for _, table := range protected {
				var count int
				if err = store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
					t.Fatal(err)
				}
				before[table] = count
			}
			if got := len(storedAuxiliaryReceiptDays(t, store)); got != 1 {
				t.Fatalf("initial receipts=%d", got)
			}
			now := time.Date(2026, 11, 11, 20, 0, 0, 0, chatTomeBeijing)
			result, err := store.PruneAuxiliaryHistory(t.Context(), now, 100)
			if err != nil {
				t.Fatal(err)
			}
			if result.MoneyReceiptsDeleted != 1 || result.RecentBaseChangesDeleted != 0 {
				t.Fatalf("retention result=%+v", result)
			}
			if got := len(storedAuxiliaryReceiptDays(t, store)); got != 0 {
				t.Fatalf("expired receipt remained: %d", got)
			}
			for _, table := range protected {
				var count int
				if err = store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != before[table] {
					t.Fatalf("%s changed by retention: %d -> %d", table, before[table], count)
				}
			}
			if final {
				var finalized int
				if err = store.db.QueryRow(`SELECT finalized FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=7 AND uin=1`, nonce).Scan(&finalized); err != nil || finalized != 1 {
					t.Fatalf("final guard missing: %d %v", finalized, err)
				}
			} else {
				var guardCount int
				if err = store.db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events WHERE run_nonce=? AND stage_game_id=7 AND uin=1`, nonce).Scan(&guardCount); err != nil || guardCount != 1 {
					t.Fatalf("ordinary guard missing: %d %v", guardCount, err)
				}
			}
			if _, err = apply(); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
				t.Fatalf("replay after receipt pruning: %v", err)
			}
			stored, err := store.Load(t.Context(), 1)
			if err != nil || stored.GameInfo.Money != 100 {
				t.Fatalf("wallet after rejected replay %d %v", stored.GameInfo.Money, err)
			}
			var quota int
			if err = store.db.QueryRow(`SELECT money FROM `+quotaTable+` WHERE uin=1 AND day=?`, day).Scan(&quota); err != nil || quota != quotaAfterAward {
				t.Fatalf("quota after rejected replay=%d err=%v, want %d", quota, err, quotaAfterAward)
			}
		})
	}
}
