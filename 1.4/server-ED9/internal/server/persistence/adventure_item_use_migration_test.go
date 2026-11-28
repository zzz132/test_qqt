package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func itemUseLedgerColumns(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `PRAGMA table_info(adventure_reward_ledger)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := make(map[string]bool, 3)
	for rows.Next() {
		var id, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&id, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatal(err)
		}
		if name == "item_use_rule_version" || name == "item_use_count" || name == "item_use_percent" {
			found[name] = true
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return found
}

// An interrupted migration can leave only a prefix of the three snapshot
// columns behind. Every restart must add each missing column on its own: the
// pending-row SELECT reads all three, so trusting the first existing column
// would leave the ledger unreadable after a partial upgrade.
func TestAdventureItemUseLedgerRepairsPartiallyMigratedColumns(t *testing.T) {
	for _, tc := range []struct {
		name   string
		remove []string
	}{
		{"only_rule_version_present", []string{"item_use_count", "item_use_percent"}},
		{"only_count_present", []string{"item_use_rule_version", "item_use_percent"}},
		{"only_percent_present", []string{"item_use_rule_version", "item_use_count"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "partial.sqlite")
			store, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			const nonce = "0123456789abcdef0123456789abcdef"
			if _, err = store.db.ExecContext(t.Context(), `INSERT INTO adventure_reward_ledger
	(run_nonce,game_id,uin,remote_ip,base_courage,won,ready,finalized,whole_elapsed_ms,shortest_stage_ms,
 experience_multiplier,courage_multiplier,deducted_experience,deducted_courage,awarded_experience,updated_unix,ranking_base_courage)
	VALUES(?,77,1,'',100,1,1,0,0,0,0,0,0,0,0,1,100)`, nonce); err != nil {
				store.Close()
				t.Fatal(err)
			}
			for _, column := range tc.remove {
				if _, err = store.db.ExecContext(t.Context(), `ALTER TABLE adventure_reward_ledger DROP COLUMN `+column); err != nil {
					store.Close()
					t.Fatalf("prepare partial schema: %v", err)
				}
			}
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			// Two restarts must both repair the schema; the second one proves the
			// per-column check is idempotent and does not rely on the first column.
			for attempt := 0; attempt < 2; attempt++ {
				reopened, openErr := OpenPlayerStore(path)
				if openErr != nil {
					t.Fatalf("attempt %d open: %v", attempt, openErr)
				}
				found := itemUseLedgerColumns(t, reopened.db)
				for _, name := range []string{"item_use_rule_version", "item_use_count", "item_use_percent"} {
					if !found[name] {
						reopened.Close()
						t.Fatalf("attempt %d did not restore %s", attempt, name)
					}
				}
				// The SELECT uses every snapshot column: a missing one would fail here.
				entries, pendingErr := reopened.PendingAdventureRewards(t.Context(), nonce, 77)
				if pendingErr != nil || len(entries) != 1 {
					reopened.Close()
					t.Fatalf("attempt %d pending=%+v err=%v", attempt, entries, pendingErr)
				}
				if got := entries[0]; got.ItemUseRuleVersion != 0 || got.ItemUseCount != 0 || got.ItemUsePercent != 0 || got.BaseCourage != 100 || !got.Ready {
					reopened.Close()
					t.Fatalf("attempt %d repaired row changed the legacy meaning: %+v", attempt, got)
				}
				if err = reopened.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
