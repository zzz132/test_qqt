package persistence

import (
	"path/filepath"
	"testing"
)

func TestJourneyMoneyLedgerMigrationPreservesOriginalRows(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "migration.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	// Seed a held departure reward created by the old direct payout logic.
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO adventure_reward_ledger
	(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,
	experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix,award_multiplier,clear_time_violated,victory_money,money_policy_json)
	VALUES('0123456789abcdef0123456789abcdef',77,1,'203.0.113.1',100,1,1,0,0,0,0,0,0,0,0,1,2,0,950,'{"requested":950}')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = store.normalizeAdventureRewards(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := store.PendingAdventureRewards(t.Context(), "0123456789abcdef0123456789abcdef", 77)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	if entries[0].BaseCourage != 100 || entries[0].AwardMultiplier != 2 || !entries[0].Ready || !entries[0].Won {
		t.Fatalf("migration changed prior reward: %+v", entries[0])
	}
	entries[0].Final = true
	if err = store.InitializeAdventureRewards(t.Context(), "0123456789abcdef0123456789abcdef", entries); err != nil {
		t.Fatal(err)
	}
	var money uint32
	var policy string
	err = store.db.QueryRowContext(t.Context(), "SELECT victory_money,money_policy_json FROM adventure_reward_ledger WHERE game_id=77").Scan(&money, &policy)
	if err != nil || money != 950 || policy != `{"requested":950}` {
		t.Fatalf("legacy money evidence changed: %d %q %v", money, policy, err)
	}
}
