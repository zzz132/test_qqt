package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/game/petplan"
)

var petCodexBeijing = time.FixedZone("Beijing", 8*60*60)

func petCodexDayKey(now time.Time) string {
	return now.In(petCodexBeijing).Format("2006-01-02")
}

// PetCodexDailySnapshot is the account's durable current-day aggregate. One
// account keeps its two latest day rows for settlements crossing midnight.
// Storage stays bounded, and no process-local cache can outlive a
// rolled-back settlement or grow with accounts/days seen by the server.
type PetCodexDailySnapshot struct {
	DayKey         string
	ActivatedCount uint32
	PointBPS       uint32
	CourageBPS     uint32
	MoneyBPS       uint32
	IntimacyBPS    uint32
	MaterialBPS    uint32
}

func (snapshot PetCodexDailySnapshot) Bonuses() map[string]uint32 {
	bonuses := make(map[string]uint32, len(petplan.CodexTargets))
	for target, value := range map[string]uint32{
		"积分": snapshot.PointBPS, "勇气": snapshot.CourageBPS, "糖币": snapshot.MoneyBPS,
		"亲密": snapshot.IntimacyBPS, "材料": snapshot.MaterialBPS,
	} {
		if value != 0 {
			bonuses[target] = value
		}
	}
	return bonuses
}

type petCodexQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func loadPetCodexDaily(ctx context.Context, query petCodexQuery, uin uint32, day string) (PetCodexDailySnapshot, error) {
	var snapshot PetCodexDailySnapshot
	err := query.QueryRowContext(ctx, `SELECT day_key, activated_count, point_bps, courage_bps,
		money_bps, intimacy_bps, material_bps FROM player_pet_codex_daily WHERE uin = ? AND day_key = ?`, uin, day).
		Scan(&snapshot.DayKey, &snapshot.ActivatedCount, &snapshot.PointBPS, &snapshot.CourageBPS,
			&snapshot.MoneyBPS, &snapshot.IntimacyBPS, &snapshot.MaterialBPS)
	if err == nil {
		snapshot.IntimacyBPS = petplan.EffectiveCodexBasisPoints("亲密", snapshot.IntimacyBPS)
	}
	return snapshot, err
}

// The caller owns the transaction. Materials and intimacy can create the
// snapshot in their reward transaction; all of it rolls back if rewards fail.
func petCodexDailySnapshotTx(ctx context.Context, query petCodexQuery, uin uint32, now time.Time) (PetCodexDailySnapshot, error) {
	day := petCodexDayKey(now)
	snapshot, err := loadPetCodexDaily(ctx, query, uin, day)
	if err == nil && snapshot.DayKey == day {
		return snapshot, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PetCodexDailySnapshot{}, err
	}
	rows, err := query.QueryContext(ctx, `SELECT pet_type_id FROM player_pet_codex_activations
		WHERE uin = ? AND (effective_day = '' OR effective_day <= ?)`, uin, day)
	if err != nil {
		return PetCodexDailySnapshot{}, fmt.Errorf("aggregate daily pet codex: %w", err)
	}
	bonuses := make(map[string]uint32, len(petplan.CodexTargets))
	snapshot = PetCodexDailySnapshot{DayKey: day}
	for rows.Next() {
		var petTypeID uint32
		if err = rows.Scan(&petTypeID); err != nil {
			rows.Close()
			return PetCodexDailySnapshot{}, err
		}
		if pet, known := petplan.CodexByPetType(petTypeID); known {
			snapshot.ActivatedCount++
			for _, bonus := range pet.Bonuses {
				bonuses[bonus.Target] += bonus.BasisPoints
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return PetCodexDailySnapshot{}, err
	}
	snapshot.PointBPS, snapshot.CourageBPS, snapshot.MoneyBPS = bonuses["积分"], bonuses["勇气"], bonuses["糖币"]
	snapshot.IntimacyBPS, snapshot.MaterialBPS = bonuses["亲密"], bonuses["材料"]
	_, err = query.ExecContext(ctx, `INSERT INTO player_pet_codex_daily
		(uin, day_key, activated_count, point_bps, courage_bps, money_bps, intimacy_bps, material_bps)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(uin, day_key) DO NOTHING`,
		uin, snapshot.DayKey, snapshot.ActivatedCount, snapshot.PointBPS, snapshot.CourageBPS,
		snapshot.MoneyBPS, snapshot.IntimacyBPS, snapshot.MaterialBPS)
	if err != nil {
		return PetCodexDailySnapshot{}, fmt.Errorf("persist daily pet codex: %w", err)
	}
	if _, err := query.ExecContext(ctx, `DELETE FROM player_pet_codex_daily WHERE uin = ? AND day_key NOT IN
		(SELECT day_key FROM player_pet_codex_daily WHERE uin = ? ORDER BY day_key DESC LIMIT 2)`, uin, uin); err != nil {
		return PetCodexDailySnapshot{}, fmt.Errorf("prune daily pet codex: %w", err)
	}
	snapshot.IntimacyBPS = petplan.EffectiveCodexBasisPoints("亲密", snapshot.IntimacyBPS)
	return snapshot, nil
}

func (store *PlayerStore) PetCodexDailySnapshotAt(ctx context.Context, uin uint32, now time.Time) (PetCodexDailySnapshot, error) {
	if store == nil || store.db == nil || uin == 0 {
		return PetCodexDailySnapshot{}, fmt.Errorf("pet codex daily snapshot requires a player and store")
	}
	snapshot, err := loadPetCodexDaily(ctx, store.db, uin, petCodexDayKey(now))
	if err == nil && snapshot.DayKey == petCodexDayKey(now) {
		return snapshot, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return PetCodexDailySnapshot{}, err
	}
	// Only the first access of a day needs the SQLite writer lock. Acquire it
	// before rechecking the day, so concurrent stores cannot both aggregate.
	conn, err := store.db.Conn(ctx)
	if err != nil {
		return PetCodexDailySnapshot{}, err
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return PetCodexDailySnapshot{}, err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	snapshot, err = petCodexDailySnapshotTx(ctx, conn, uin, now)
	if err != nil {
		return PetCodexDailySnapshot{}, err
	}
	if _, err = conn.ExecContext(ctx, "COMMIT"); err != nil {
		return PetCodexDailySnapshot{}, err
	}
	return snapshot, nil
}

// A blank effective_day explicitly preserves every pre-upgrade activation,
// including releases earlier on deployment day. Ownership rows are untouched.
func normalizePetCodexDailyTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(player_pet_codex_activations)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var index, notNull, primary int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&index, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			rows.Close()
			return err
		}
		found = found || name == "effective_day"
	}
	err = rows.Err()
	rows.Close()
	if err != nil || found {
		return err
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE player_pet_codex_activations ADD COLUMN effective_day TEXT NOT NULL DEFAULT ''`)
	return err
}
