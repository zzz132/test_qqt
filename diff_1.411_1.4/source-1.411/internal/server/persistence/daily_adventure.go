package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"
	"strings"
	"time"

	"qqtang/internal/game/adventurereward"
)

const dailyAdventureSchema = `CREATE TABLE IF NOT EXISTS daily_adventure_routes (
	day_key TEXT PRIMARY KEY CHECK (length(day_key)=10),
	route_id INTEGER NOT NULL CHECK (route_id IN (12,6,3,2,4,13)),
	created_unix INTEGER NOT NULL)`

// Expand the old CHECK constraint atomically without redrawing existing days.
// This table has no foreign keys, triggers or secondary indexes in our schema.
func normalizeDailyAdventureTx(ctx context.Context, tx *sql.Tx) error {
	var schema string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='daily_adventure_routes'`).Scan(&schema); err != nil {
		return err
	}
	compact := strings.Join(strings.Fields(strings.ToLower(schema)), "")
	if !strings.Contains(compact, "check(route_idin(12,6,3,2,4))") {
		return nil
	}
	for _, statement := range []string{
		`ALTER TABLE daily_adventure_routes RENAME TO daily_adventure_routes_before_forest`,
		dailyAdventureSchema,
		`INSERT INTO daily_adventure_routes(day_key,route_id,created_unix) SELECT day_key,route_id,created_unix FROM daily_adventure_routes_before_forest`,
		`DROP TABLE daily_adventure_routes_before_forest`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("expand daily adventure route pool: %w", err)
		}
	}
	return nil
}

// EnsureDailyAdventureRoute performs one uniform draw for the whole server.
// The winning insert is authoritative across simultaneous clients/processes
// and restarts; requesting status never rerolls an existing day.
func (store *PlayerStore) EnsureDailyAdventureRoute(ctx context.Context, dayKey string) (uint32, error) {
	day, err := time.Parse("2006-01-02", dayKey)
	if err != nil || day.Format("2006-01-02") != dayKey {
		return 0, fmt.Errorf("invalid adventure day %q", dayKey)
	}
	var routeID uint32
	err = store.db.QueryRowContext(ctx, `SELECT route_id FROM daily_adventure_routes WHERE day_key=?`, dayKey).Scan(&routeID)
	if err == sql.ErrNoRows {
		pool := adventurereward.DailyRoutes()
		index, drawErr := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if drawErr != nil {
			return 0, fmt.Errorf("draw daily adventure route: %w", drawErr)
		}
		_, err = store.db.ExecContext(ctx, `INSERT INTO daily_adventure_routes(day_key,route_id,created_unix)
			VALUES(?,COALESCE((SELECT choice FROM daily_rotation_schedule WHERE day_key=? AND kind='adventure'),?),?)
			ON CONFLICT(day_key) DO NOTHING`, dayKey, dayKey, pool[index.Int64()].ID, time.Now().Unix())
		if err == nil {
			err = store.db.QueryRowContext(ctx, `SELECT route_id FROM daily_adventure_routes WHERE day_key=?`, dayKey).Scan(&routeID)
		}
	}
	if err != nil {
		return 0, fmt.Errorf("load daily adventure route: %w", err)
	}
	if _, ok := adventurereward.LookupRoute(routeID); !ok {
		return 0, fmt.Errorf("unsupported daily adventure route %d", routeID)
	}
	return routeID, nil
}
