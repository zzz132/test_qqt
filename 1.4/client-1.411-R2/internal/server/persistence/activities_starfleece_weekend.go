package persistence

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"qqtang/internal/game/activities"
)

const starfleeceWeekendMigration = "starfleece-weekend-double-v1"
const starfleeceWeekendMigrationActor = "system:" + starfleeceWeekendMigration

// Run in the existing activity normalization transaction. A migration marker
// prevents a later deliberate GM removal of optional fields being reapplied.
// No balances, counters, receipts, awards or other activity rows are changed.
func migrateStarfleeceWeekendQuantitiesTx(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS activity_config_migrations(name TEXT PRIMARY KEY,applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var found int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM activity_config_migrations WHERE name=?`, starfleeceWeekendMigration).Scan(&found)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	cfg, err := readActivityConfigTx(ctx, tx, activities.StarfleeceActivityID)
	if errors.Is(err, activities.ErrNotFound) || errors.Is(err, activities.ErrClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	if cfg.AddStarfleeceWeekendQuantities() {
		if cfg.Revision >= 1<<63-1 {
			return activities.ErrRevisionConflict
		}
		cfg.Revision++
		if err = saveActivityConfigTx(ctx, tx, cfg, starfleeceWeekendMigrationActor, time.Now().UTC()); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO activity_config_migrations(name,applied_at) VALUES(?,?)`, starfleeceWeekendMigration, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
