package persistence

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/game/adventurereward"
)

func TestDailyAdventureSharedAcrossConnectionsAndRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daily.sqlite")
	first, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	type result struct {
		route uint32
		err   error
	}
	results := make(chan result, 32)
	var workers sync.WaitGroup
	for index := 0; index < 32; index++ {
		store := first
		if index%2 != 0 {
			store = second
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			route, err := store.EnsureDailyAdventureRoute(t.Context(), "2026-10-04")
			results <- result{route, err}
		}()
	}
	workers.Wait()
	close(results)
	var picked uint32
	for result := range results {
		if result.err != nil {
			t.Fatal(result.err)
		}
		if _, ok := adventurereward.LookupRoute(result.route); !ok {
			t.Fatal("route outside daily-map pool", result.route)
		}
		if picked != 0 && picked != result.route {
			t.Fatal("players received different daily routes")
		}
		picked = result.route
	}
	third, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if got, err := third.EnsureDailyAdventureRoute(t.Context(), "2026-10-04"); err != nil || got != picked {
		t.Fatal("restart rerolled route", got, err)
	}
	for _, day := range []string{"2026-10-05", "2026-10-06"} {
		if _, err := third.EnsureDailyAdventureRoute(t.Context(), day); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := third.db.QueryRow(`SELECT COUNT(*) FROM daily_adventure_routes`).Scan(&count); err != nil || count != 3 {
		t.Fatal(count, err)
	}
	if _, err := third.EnsureDailyAdventureRoute(t.Context(), "2026-02-30"); err == nil {
		t.Fatal("invalid day accepted")
	}
}

func TestDailyAdventureForestMigrationPreservesHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-pool.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	oldSchema := strings.Replace(dailyAdventureSchema, "12,6,3,2,4,13", "12,6,3,2,4", 1)
	for _, statement := range []string{`DROP TABLE daily_adventure_routes`, oldSchema,
		`INSERT INTO daily_adventure_routes VALUES('2026-10-04',3,12345)`} {
		if _, err = store.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	store.Close()
	for attempt := 0; attempt < 2; attempt++ {
		store, err = OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if route, e := store.EnsureDailyAdventureRoute(t.Context(), "2026-10-04"); e != nil || route != 3 {
			t.Fatal(route, e)
		}
		var created int
		if e := store.db.QueryRow(`SELECT created_unix FROM daily_adventure_routes WHERE day_key='2026-10-04'`).Scan(&created); e != nil || created != 12345 {
			t.Fatal(created, e)
		}
		if _, e := store.db.Exec(`INSERT INTO daily_adventure_routes VALUES('2026-10-05',13,56789) ON CONFLICT(day_key) DO NOTHING`); e != nil {
			t.Fatal(e)
		}
		if route, e := store.EnsureDailyAdventureRoute(t.Context(), "2026-10-05"); e != nil || route != 13 {
			t.Fatal(route, e)
		}
		if _, e := store.db.Exec(`INSERT INTO daily_adventure_routes VALUES('2026-10-06',999,1)`); e == nil {
			t.Fatal("unknown route accepted")
		}
		store.Close()
	}
}

func TestAdventureAwardMultiplierSurvivesLedgerMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "migration.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct the ledger before multiplier and clear-time fields existed.
	// Named columns keep this fixture independent of future appended columns.
	for _, column := range []string{"award_multiplier", "clear_time_violated"} {
		if _, err := store.db.Exec(`ALTER TABLE adventure_reward_ledger DROP COLUMN ` + column); err != nil {
			store.Close()
			t.Fatal(err)
		}
	}
	const nonce = "0123456789abcdef0123456789abcdef"
	if _, err := store.db.Exec(`INSERT INTO adventure_reward_ledger
  (run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,
   whole_elapsed_ms,shortest_stage_ms,experience_multiplier,courage_multiplier,
   deducted_experience,deducted_courage,awarded_experience,updated_unix,ranking_base_courage)
  VALUES(?,7,1,'',100,0,1,0,0,0,0,0,0,0,0,12345,100)`, nonce); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening exercises the real migration and its idempotence on a second startup.
	for attempt := 0; attempt < 2; attempt++ {
		reopened, err := OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := reopened.PendingAdventureRewards(t.Context(), nonce, 7)
		if err != nil || len(rows) != 1 {
			reopened.Close()
			t.Fatal(rows, err)
		}
		row := rows[0]
		if row.UIN != 1 || row.GameID != 7 || row.BaseCourage != 100 || !row.Ready || row.Won ||
			row.RankingBaseCourage == nil || *row.RankingBaseCourage != 100 ||
			row.AwardMultiplier != 1 || row.ClearTimeViolated {
			reopened.Close()
			t.Fatalf("startup %d changed legacy reward: %+v", attempt, row)
		}
		var stamp int64
		err = reopened.db.QueryRow(`SELECT updated_unix FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=7 AND uin=1`, nonce).Scan(&stamp)
		closeErr := reopened.Close()
		if err != nil || closeErr != nil || stamp != 12345 {
			t.Fatalf("migration rewrote history: timestamp=%d query=%v close=%v", stamp, err, closeErr)
		}
	}
}

func TestFractionalAdventureMultiplierSurvivesLegacyIntegerLedgerAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-integer.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var schema string
	if err := store.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='adventure_reward_ledger'`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	// The prior release declares INTEGER affinity. SQLite is non-STRICT;
	// fractional values persist as REAL without rebuilding existing rows.
	legacy := strings.Replace(schema, "award_multiplier REAL", "award_multiplier INTEGER", 1)
	if legacy == schema {
		t.Fatal("test did not create the old ledger schema")
	}
	if _, err := store.db.Exec(`DROP TABLE adventure_reward_ledger`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(legacy); err != nil {
		t.Fatal(err)
	}
	const nonce = "0123456789abcdef0123456789abcdef"
	for index, multiplier := range []float64{1, 1.5, 3, 6} {
		if err := store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{
			UIN: uint32(index + 1), GameID: 7, BaseCourage: 101, AwardMultiplier: multiplier,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	rows, err := reopened.PendingAdventureRewards(t.Context(), nonce, 7)
	if err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
	for index, want := range []float64{1, 1.5, 3, 6} {
		if rows[index].AwardMultiplier != want || rows[index].BaseCourage != 101 {
			t.Fatalf("legacy/restart changed frozen reward: %+v", rows[index])
		}
	}
}
