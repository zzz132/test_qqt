package persistence

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

type weekendStartupReceipt struct {
	ID                                                     int64
	RequestID, Fingerprint, RequestJSON, ResultJSON, Saved string
}

func weekendStartupReceipts(t *testing.T, store *PlayerStore) []weekendStartupReceipt {
	t.Helper()
	rows, err := store.db.QueryContext(t.Context(), `SELECT id,request_id,fingerprint,request_json,result_json,created_at FROM activity_receipts WHERE activity_id=? AND uin=101 ORDER BY id`, activities.StarfleeceActivityID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var receipts []weekendStartupReceipt
	for rows.Next() {
		var row weekendStartupReceipt
		if err := rows.Scan(&row.ID, &row.RequestID, &row.Fingerprint, &row.RequestJSON, &row.ResultJSON, &row.Saved); err != nil {
			t.Fatal(err)
		}
		receipts = append(receipts, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return receipts
}

func weekendStartupCount(t *testing.T, store *PlayerStore, query string, args ...any) int {
	t.Helper()
	var count int
	if err := store.db.QueryRowContext(t.Context(), query, args...).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func weekendStartupQuantity(value uint32) *uint32 { return &value }

// Both release profiles run the same real file-backed Open/Close/Reopen path.
// Only fixture setup removes the new marker to represent a pre-upgrade DB;
// no migration function is invoked directly by this test.
func TestWeekendStartupMigrationAndLegacyReleaseIsolation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edit   func(*activities.Config)
		want   map[uint32][2]*uint32
		change bool
	}{
		{"legacy_nil_four_maps", func(*activities.Config) {}, map[uint32][2]*uint32{
			217: {weekendStartupQuantity(4), weekendStartupQuantity(4)}, 311: {weekendStartupQuantity(4), weekendStartupQuantity(4)},
			218: {weekendStartupQuantity(8), weekendStartupQuantity(8)}, 310: {weekendStartupQuantity(8), weekendStartupQuantity(8)},
		}, true},
		{"GM_zero_custom_disabled_rule_and_zero_base", func(c *activities.Config) {
			c.BossDrops.Bosses[0].Drops[0].SaturdayQuantity = weekendStartupQuantity(0)
			c.BossDrops.Bosses[0].Drops[1].Enabled = false
			c.BossDrops.Bosses[1].Drops[0].Quantity = 0
			c.BossDrops.Bosses[1].Drops[1].SundayQuantity = weekendStartupQuantity(7)
		}, map[uint32][2]*uint32{
			217: {weekendStartupQuantity(0), weekendStartupQuantity(4)}, 311: {}, 218: {},
			310: {weekendStartupQuantity(8), weekendStartupQuantity(7)},
		}, true},
		{"GM_activity_drop_disabled", func(c *activities.Config) { c.DropEnabled = false }, map[uint32][2]*uint32{}, false},
		{"GM_boss_disabled_and_zero_chance", func(c *activities.Config) {
			c.BossDrops.Bosses[0].Enabled = false
			c.BossDrops.Bosses[1].Drops[0].ChanceBPS = 0
		}, map[uint32][2]*uint32{217: {}, 311: {}, 218: {}, 310: {weekendStartupQuantity(8), weekendStartupQuantity(8)}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "owned-weekend-startup.sqlite")
			var store *PlayerStore
			open := func() {
				t.Helper()
				var err error
				store, err = OpenPlayerStore(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			close := func() {
				t.Helper()
				if store != nil {
					err := store.Close()
					store = nil
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Cleanup(close)
			open()
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.Money = 100000
			profile.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(activities.StarfleeceStarID, 200)}
			if _, err := store.LoadOrCreate(t.Context(), 101, profile); err != nil {
				t.Fatal(err)
			}
			cfg, err := store.GetActivityConfig(t.Context(), activities.StarfleeceActivityID)
			if err != nil {
				t.Fatal(err)
			}
			for bi := range cfg.BossDrops.Bosses {
				for di := range cfg.BossDrops.Bosses[bi].Drops {
					cfg.BossDrops.Bosses[bi].Drops[di].WeekendQuantities = activities.WeekendQuantities{}
				}
			}
			cfg.Title, cfg.Description = "GM retained title", "GM retained rules"
			cfg.Offers[0].Title = "GM retained pet offer"
			tc.edit(&cfg)
			cfg, err = store.SaveActivityConfig(t.Context(), cfg, "test:legacy-weekend-startup")
			if err != nil {
				t.Fatal(err)
			}
			at := cfg.StartsAt.Add(60 * time.Hour)
			requests := []activities.Request{
				{ActivityID: cfg.ID, RequestID: "startup-login", Action: "login", Quantity: 1},
				{ActivityID: cfg.ID, RequestID: "startup-buy", Action: "buy", Quantity: 2},
				{ActivityID: cfg.ID, RequestID: "startup-redeem", Action: "redeem", OfferID: "gold-helmet", Quantity: 1},
			}
			for _, request := range requests {
				if _, err := store.ApplyActivityAction(t.Context(), 101, request, at); err != nil {
					t.Fatal(err)
				}
			}
			beforeState, err := store.ActivityState(t.Context(), 101, cfg.ID, at)
			if err != nil {
				t.Fatal(err)
			}
			beforeProfile, err := store.Load(t.Context(), 101)
			if err != nil {
				t.Fatal(err)
			}
			beforeReceipts := weekendStartupReceipts(t, store)
			if len(beforeReceipts) != len(requests) || beforeState.Balance != 90000 || beforeState.Inventory[activities.StarfleeceStarID] != 187 || beforeState.DailyCounts["buy"] != 2 {
				t.Fatal("account fixture did not persist real actions", beforeState)
			}
			if _, err = store.db.ExecContext(t.Context(), `CREATE TABLE IF NOT EXISTS activity_config_migrations(name TEXT PRIMARY KEY,applied_at TEXT NOT NULL)`); err != nil {
				t.Fatal(err)
			}
			if _, err = store.db.ExecContext(t.Context(), `DELETE FROM activity_config_migrations WHERE name=?`, starfleeceWeekendMigration); err != nil {
				t.Fatal(err)
			}
			if weekendStartupCount(t, store, `SELECT COUNT(*) FROM activity_config_history WHERE activity_id=? AND actor=?`, cfg.ID, starfleeceWeekendMigrationActor) != 0 {
				t.Fatal("legacy fixture already contains the new history")
			}
			// Build an independent expected configuration: literal approved map
			// totals, not a call back into the migration implementation.
			encoded, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			var expected activities.Config
			if err = json.Unmarshal(encoded, &expected); err != nil {
				t.Fatal(err)
			}
			wantHistory, wantMarker := 0, 0
			if activities.ReleaseActivity14 {
				wantMarker = 1
				if tc.change {
					expected.Revision++
					wantHistory = 1
				}
				for bi := range expected.BossDrops.Bosses {
					for di := range expected.BossDrops.Bosses[bi].Drops {
						d := &expected.BossDrops.Bosses[bi].Drops[di]
						pair := tc.want[d.MapID]
						d.WeekendQuantities = activities.WeekendQuantities{SaturdayQuantity: pair[0], SundayQuantity: pair[1]}
					}
				}
			}
			close()
			assertPersisted := func() {
				t.Helper()
				actual, err := store.GetActivityConfig(t.Context(), cfg.ID)
				if err != nil || !reflect.DeepEqual(actual, expected) {
					t.Fatalf("startup configuration changed unexpectedly: got %+v want %+v err=%v", actual, expected, err)
				}
				if got := weekendStartupCount(t, store, `SELECT COUNT(*) FROM activity_config_history WHERE activity_id=? AND actor=?`, cfg.ID, starfleeceWeekendMigrationActor); got != wantHistory {
					t.Fatalf("migration history=%d want %d", got, wantHistory)
				}
				if got := weekendStartupCount(t, store, `SELECT COUNT(*) FROM activity_config_migrations WHERE name=?`, starfleeceWeekendMigration); got != wantMarker {
					t.Fatalf("migration marker=%d want %d", got, wantMarker)
				}
				state, err := store.ActivityState(t.Context(), 101, cfg.ID, at)
				wantState := beforeState
				wantState.Revision = expected.Revision
				if err != nil || !reflect.DeepEqual(state, wantState) {
					t.Fatal("account balance/inventory/counters changed", state, wantState, err)
				}
				profile, err := store.Load(t.Context(), 101)
				if err != nil || !reflect.DeepEqual(profile, beforeProfile) || !reflect.DeepEqual(weekendStartupReceipts(t, store), beforeReceipts) {
					t.Fatal("account profile or immutable receipts changed", err)
				}
			}
			open()
			assertPersisted()
			close()
			open()
			assertPersisted() // No second revision/history on the next startup.
			// A subsequent deliberate GM removal must not be filled back in.
			expected.BossDrops.Bosses[1].Drops[1].SundayQuantity = nil
			expected.Title = "GM later removes optional Sunday override"
			expected, err = store.SaveActivityConfig(t.Context(), expected, "test:GM-after-weekend-migration")
			if err != nil {
				t.Fatal(err)
			}
			close()
			open()
			assertPersisted()
			for _, request := range requests {
				result, err := store.ApplyActivityAction(t.Context(), 101, request, at)
				if err != nil || !result.Replayed {
					t.Fatal("pre-upgrade receipt no longer replays", err)
				}
			}
			assertPersisted()
		})
	}
}
