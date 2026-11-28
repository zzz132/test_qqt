package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/activities"
)

// This v1.2 release does not enable the Halloween period. Historical rows,
// receipts and inventory stay intact; this is a runtime gate, not a migration.
// Other activity IDs and the shared match/pet round state are unchanged.
//
// The v1.4 opt-in profile reuses that same exclusion but removes only the
// Lucky Star entry: Halloween stays closed, and nothing else changes. Builds
// without either tag keep the development behaviour, and a v1.2 build keeps
// both exclusions. The gate never rewrites or deletes stored rows.
func activityAllowedInThisRelease(id string) bool {
	return !releaseActivityExcluded(id)
}

// releaseActivityExcluded lists the periods a release profile keeps dormant.
// Halloween is excluded by both the v1.2 and the v1.4 profile; the Lucky Star
// period is excluded by v1.2 only, so the v1.4 profile still cannot open the
// Halloween period by accident and cannot widen any other activity.
func releaseActivityExcluded(id string) bool {
	if id == activities.HalloweenID {
		return activities.ReleaseNoHalloween || activities.ReleaseActivity14
	}
	if id == activities.LuckyStarID {
		return activities.ReleaseNoHalloween && !activities.ReleaseActivity14
	}
	return false
}

func normalizeActivitiesTx(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS activity_card_lottery_switches(kind TEXT PRIMARY KEY,enabled INTEGER NOT NULL CHECK(enabled IN (0,1)))`,
		`CREATE TABLE IF NOT EXISTS activity_lottery_rounds(activity_id TEXT NOT NULL,uin INTEGER NOT NULL,round_number INTEGER NOT NULL,won_json TEXT NOT NULL,PRIMARY KEY(activity_id,uin))`,
		`CREATE INDEX IF NOT EXISTS player_inventory_activity_cleanup ON player_inventory(item_id,uin)`,
		`CREATE TABLE IF NOT EXISTS activity_configs(id TEXT PRIMARY KEY,revision INTEGER NOT NULL,config_json TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS activity_config_history(activity_id TEXT NOT NULL,revision INTEGER NOT NULL,config_json TEXT NOT NULL,actor TEXT NOT NULL,saved_at TEXT NOT NULL,PRIMARY KEY(activity_id,revision))`,
		`CREATE TABLE IF NOT EXISTS activity_daily(activity_id TEXT NOT NULL,uin INTEGER NOT NULL,day_key TEXT NOT NULL,counter TEXT NOT NULL,count INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(activity_id,uin,day_key,counter))`,
		`CREATE TABLE IF NOT EXISTS activity_claims(activity_id TEXT NOT NULL,uin INTEGER NOT NULL,offer_id TEXT NOT NULL,request_id TEXT NOT NULL,claimed_at TEXT NOT NULL,claim_count INTEGER NOT NULL DEFAULT 1,PRIMARY KEY(activity_id,uin,offer_id))`,
		`CREATE TABLE IF NOT EXISTS activity_progress(activity_id TEXT NOT NULL,uin INTEGER NOT NULL,draw_count INTEGER NOT NULL DEFAULT 0,first_rare_obtained INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(activity_id,uin))`,
		`CREATE TABLE IF NOT EXISTS activity_receipts(id INTEGER PRIMARY KEY AUTOINCREMENT,activity_id TEXT NOT NULL,uin INTEGER NOT NULL,request_id TEXT NOT NULL,fingerprint TEXT NOT NULL,request_json TEXT NOT NULL,result_json TEXT NOT NULL,created_at TEXT NOT NULL,UNIQUE(activity_id,uin,request_id))`,
		`CREATE INDEX IF NOT EXISTS activity_receipts_account ON activity_receipts(uin,id DESC)`,
		`CREATE TABLE IF NOT EXISTS activity_pickups(activity_id TEXT NOT NULL,pickup_id TEXT NOT NULL,uin INTEGER NOT NULL,request_id TEXT NOT NULL,PRIMARY KEY(activity_id,pickup_id))`,
		`CREATE TABLE IF NOT EXISTS activity_cleanup_schedule(activity_id TEXT NOT NULL,item_id INTEGER NOT NULL,cleanup_unix INTEGER NOT NULL,PRIMARY KEY(activity_id,item_id))`,
		`CREATE TABLE IF NOT EXISTS activity_cleanup_history(activity_id TEXT NOT NULL,uin INTEGER NOT NULL,item_id INTEGER NOT NULL,quantity INTEGER NOT NULL,cleaned_at TEXT NOT NULL)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("normalize activities: %w", err)
		}
	}
	if err := ensureNewbieColumn(ctx, tx, "activity_claims", "claim_count", "claim_count INTEGER NOT NULL DEFAULT 1"); err != nil {
		return fmt.Errorf("activity claim counter: %w", err)
	}
	for _, cfg := range append(activities.DefaultConfigs(), activities.WingLotteryDraft()) {
		if !activityAllowedInThisRelease(cfg.ID) {
			continue // Never seed this excluded period into a new or existing DB.
		}
		var found int
		err := tx.QueryRowContext(ctx, `SELECT 1 FROM activity_configs WHERE id=?`, cfg.ID).Scan(&found)
		if err == nil {
			if cfg.ID == activities.HalloweenID || cfg.ID == activities.StarfleeceActivityID {
				current, readErr := readActivityConfigTx(ctx, tx, cfg.ID)
				if readErr != nil {
					return readErr
				}
				actor := ""
				if current.UpgradeHalloweenBossPools() {
					actor = "system:boss-shared-pools-v1"
				}
				if current.AddStarfleeceDropSources() {
					actor = "system:starfleece-drop-sources"
				}
				if actor != "" {
					if current.Revision >= 1<<63-1 {
						return activities.ErrRevisionConflict
					}
					current.Revision++
					if err := saveActivityConfigTx(ctx, tx, current, actor, time.Now().UTC()); err != nil {
						return err
					}
				}
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		cfg.Revision = 1
		if err := saveActivityConfigTx(ctx, tx, cfg, "system:defaults", time.Now().UTC()); err != nil {
			return err
		}
	}
	if activities.ReleaseActivity14 {
		if err := migrateStarfleeceWeekendQuantitiesTx(ctx, tx); err != nil {
			return fmt.Errorf("normalize starfleece weekend quantities: %w", err)
		}
	}
	if _, err := UpgradeLuckyStarMonthlyPrizesTx(ctx, tx, time.Now().UTC(), LuckyMonthlyMigrationEnabled); err != nil {
		return fmt.Errorf("normalize approved Lucky Star pool: %w", err)
	}
	if LuckyMonthlyMigrationEnabled {
		if err := retireSuperBombLuckyPrizesTx(ctx, tx); err != nil {
			return fmt.Errorf("retire SuperBomb Lucky Star prizes: %w", err)
		}
	}
	return migrateHalloween2026Tx(ctx, tx)
}
func saveActivityConfigTx(ctx context.Context, tx *sql.Tx, cfg activities.Config, actor string, at time.Time) error {
	if !activityAllowedInThisRelease(cfg.ID) {
		return activities.ErrClosed
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO activity_configs(id,revision,config_json) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,config_json=excluded.config_json`, cfg.ID, cfg.Revision, string(encoded)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO activity_config_history(activity_id,revision,config_json,actor,saved_at) VALUES(?,?,?,?,?)`, cfg.ID, cfg.Revision, string(encoded), actor, at.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	// The cleanup schedule belongs to the period, not to its revision or switches.
	// Removing an item from a later edit does not erase an already published expiry.
	if cfg.Status == "published" {
		for _, id := range cfg.CleanupItemIDs {
			if _, err = tx.ExecContext(ctx, `INSERT INTO activity_cleanup_schedule(activity_id,item_id,cleanup_unix) VALUES(?,?,?) ON CONFLICT(activity_id,item_id) DO UPDATE SET cleanup_unix=excluded.cleanup_unix`, cfg.ID, id, cfg.CleanupAt.Unix()); err != nil {
				return err
			}
		}
	}
	return nil
}
func readActivityConfigTx(ctx context.Context, tx *sql.Tx, id string) (activities.Config, error) {
	var cfg activities.Config
	if !activityAllowedInThisRelease(id) {
		return cfg, activities.ErrClosed
	}
	var encoded string
	err := tx.QueryRowContext(ctx, `SELECT config_json FROM activity_configs WHERE id=?`, id).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, activities.ErrNotFound
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(encoded), &cfg)
	if err == nil && !activityAllowedInThisRelease(cfg.ID) {
		return activities.Config{}, activities.ErrClosed
	}
	return cfg.WithRouteAdventure(), err
}
func (store *PlayerStore) GetActivityConfig(ctx context.Context, id string) (activities.Config, error) {
	var cfg activities.Config
	if !activityAllowedInThisRelease(id) {
		return cfg, activities.ErrClosed
	}
	var encoded string
	err := store.db.QueryRowContext(ctx, `SELECT config_json FROM activity_configs WHERE id=?`, id).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, activities.ErrNotFound
	}
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal([]byte(encoded), &cfg)
	if err == nil && !activityAllowedInThisRelease(cfg.ID) {
		return activities.Config{}, activities.ErrClosed
	}
	return cfg.WithRouteAdventure(), err
}
func (store *PlayerStore) ListActivityConfigs(ctx context.Context) ([]activities.Config, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT id,config_json FROM activity_configs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []activities.Config{}
	for rows.Next() {
		var id, encoded string
		var cfg activities.Config
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, err
		}
		if !activityAllowedInThisRelease(id) {
			continue // Even a malformed dormant row cannot poison other activities.
		}
		if err := json.Unmarshal([]byte(encoded), &cfg); err != nil {
			return nil, err
		}
		if activityAllowedInThisRelease(cfg.ID) {
			out = append(out, cfg.WithRouteAdventure())
		}
	}
	return out, rows.Err()
}

// Save uses optimistic revision matching. New IDs start at revision zero.
// Editing a configuration never resets an account's receipts, quotas or pity.
func (store *PlayerStore) SaveActivityConfig(ctx context.Context, cfg activities.Config, actor string) (activities.Config, error) {
	if !activityAllowedInThisRelease(cfg.ID) {
		return cfg, activities.ErrClosed
	}
	cfg = cfg.WithRouteAdventure()
	if actor == "" || len(actor) > 200 {
		return cfg, activities.ErrInvalid
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return cfg, err
	}
	defer tx.Rollback()
	var current uint64
	var previousJSON string
	err = tx.QueryRowContext(ctx, `SELECT revision,config_json FROM activity_configs WHERE id=?`, cfg.ID).Scan(&current, &previousJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return cfg, err
	}
	if cfg.Revision != current || current >= 1<<63-1 {
		return cfg, activities.ErrRevisionConflict
	}
	deadlineChanged := false
	if current > 0 {
		var previous activities.Config
		if err = json.Unmarshal([]byte(previousJSON), &previous); err != nil {
			return cfg, err
		}
		if cfg.Kind != previous.Kind && (activities.IsCardLottery(cfg.Kind) || activities.IsCardLottery(previous.Kind)) {
			return cfg, activities.ErrInvalid
		}
		deadlineChanged = cfg.Kind != "lottery" && !activities.IsCardLottery(cfg.Kind) && !cfg.ClaimEndsAt.Equal(previous.ClaimEndsAt)
		if deadlineChanged {
			if cfg.ClaimEndsAt.IsZero() {
				return cfg, activities.ErrInvalid
			}
			cfg = cfg.WithLinkedDeadline()
		}
	}
	cfg.Revision = current + 1
	if err = saveActivityConfigTx(ctx, tx, cfg, actor, time.Now().UTC()); err != nil {
		return cfg, err
	}
	if deadlineChanged {
		// A paused/draft period may still have an expiry registered by an earlier
		// published revision. Move those existing rows too, including removed IDs.
		// This UPDATE never schedules cleanup for a never-published draft.
		if _, err = tx.ExecContext(ctx, `UPDATE activity_cleanup_schedule SET cleanup_unix=? WHERE activity_id=?`, cfg.ClaimEndsAt.Unix(), cfg.ID); err != nil {
			return cfg, err
		}
	}
	if err = tx.Commit(); err != nil {
		return cfg, err
	}
	return cfg, nil
}
func (store *PlayerStore) ListActivityConfigHistory(ctx context.Context, id string) ([]activities.ConfigHistory, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT config_json,actor,saved_at FROM activity_config_history WHERE activity_id=? ORDER BY revision DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []activities.ConfigHistory{}
	for rows.Next() {
		var entry activities.ConfigHistory
		var encoded, stamp string
		if err := rows.Scan(&encoded, &entry.Actor, &stamp); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(encoded), &entry.Config); err != nil {
			return nil, err
		}
		entry.SavedAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}
func (store *PlayerStore) ListActivityTransactions(ctx context.Context, uin uint32, id string, limit int) ([]activities.Transaction, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	rows, err := store.db.QueryContext(ctx, `SELECT id,uin,request_json,result_json,created_at FROM activity_receipts WHERE (?=0 OR uin=?) AND (?='' OR activity_id=?) ORDER BY id DESC LIMIT ?`, uin, uin, id, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []activities.Transaction{}
	for rows.Next() {
		var entry activities.Transaction
		var request, result, stamp string
		if err := rows.Scan(&entry.ID, &entry.UIN, &request, &result, &stamp); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(request), &entry.Request); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(result), &entry.Result); err != nil {
			return nil, err
		}
		entry.CreatedAt, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}
