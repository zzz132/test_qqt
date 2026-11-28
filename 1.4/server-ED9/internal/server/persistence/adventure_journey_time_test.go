package persistence

import (
	"path/filepath"
	"testing"
)

func TestRouteJourneyLegacyLedgerMigrationDoesNotInventOriginalRoute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-route-ledger.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	const nonce = "0123456789abcdef0123456789abcdef"
	if err = store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 1, GameID: 7, RouteID: 13}}); err != nil {
		store.Close()
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`UPDATE adventure_reward_ledger SET updated_unix=12345`); err == nil {
		_, err = store.db.Exec(`ALTER TABLE adventure_reward_ledger DROP COLUMN route_id`)
	}
	closeErr := store.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	for range 2 {
		reopened, err := OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := reopened.PendingAdventureRewards(t.Context(), nonce, 7)
		var stamp int64
		queryErr := reopened.db.QueryRow(`SELECT updated_unix FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=7 AND uin=1`, nonce).Scan(&stamp)
		closeErr := reopened.Close()
		if err != nil || queryErr != nil || closeErr != nil || len(rows) != 1 || rows[0].RouteID != 0 || rows[0].Ready || rows[0].Final || stamp != 12345 {
			t.Fatal("legacy row guessed a route/award or changed audit timestamp", rows, stamp, err, queryErr, closeErr)
		}
	}
}
