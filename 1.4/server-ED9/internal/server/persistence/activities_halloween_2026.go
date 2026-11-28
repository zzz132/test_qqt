package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"qqtang/internal/game/activities"
	"time"
)

const halloween2026Migration = "halloween-rules-20261030"

func migrateHalloween2026Tx(ctx context.Context, tx *sql.Tx) error {
	if !activityAllowedInThisRelease(activities.HalloweenID) {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS activity_config_migrations(name TEXT PRIMARY KEY,applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var done int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM activity_config_migrations WHERE name=?`, halloween2026Migration).Scan(&done)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	cfg, err := readActivityConfigTx(ctx, tx, activities.HalloweenID)
	if err != nil {
		return err
	}
	if err = cfg.Validate(); err != nil {
		return err
	}
	next := activities.ApplyHalloween2026Rules(cfg)
	before, _ := json.Marshal(cfg)
	after, _ := json.Marshal(next)
	if !bytes.Equal(before, after) {
		next.Revision = cfg.Revision + 1
		if err = saveActivityConfigTx(ctx, tx, next, "system:"+halloween2026Migration, time.Now().UTC()); err != nil {
			return err
		}
	}
	// Published expiry survives a later draft/pause. This approved date change
	// must also move that existing schedule, even if the activity is now draft.
	for _, id := range next.CleanupItemIDs {
		if _, err = tx.ExecContext(ctx, `UPDATE activity_cleanup_schedule SET cleanup_unix=? WHERE activity_id=? AND item_id=?`, next.CleanupAt.Unix(), next.ID, id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO activity_config_migrations(name,applied_at) VALUES(?,?)`, halloween2026Migration, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
