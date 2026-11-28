package persistence

import (
	"context"
	"database/sql"
	"errors"

	"qqtang/internal/game/activities"
)

// The absence of an override preserves existing bubble periods on upgrade.
func cardLotteryEnabled(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, kind string) (bool, error) {
	if !activities.IsCardLottery(kind) {
		return false, activities.ErrInvalid
	}
	var enabled bool
	err := db.QueryRowContext(ctx, `SELECT enabled FROM activity_card_lottery_switches WHERE kind=?`, kind).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return kind == activities.BubbleLotteryKind, nil
	}
	return enabled, err
}

func (store *PlayerStore) CardLotteryEnabled(ctx context.Context, kind string) (bool, error) {
	return cardLotteryEnabled(ctx, store.db, kind)
}

func (store *PlayerStore) SetCardLotteryEnabled(ctx context.Context, kind string, enabled bool) error {
	if !activities.IsCardLottery(kind) {
		return activities.ErrInvalid
	}
	_, err := store.db.ExecContext(ctx, `INSERT INTO activity_card_lottery_switches(kind,enabled) VALUES(?,?)
		ON CONFLICT(kind) DO UPDATE SET enabled=excluded.enabled`, kind, enabled)
	return err
}

func requireCardLotteryEnabled(ctx context.Context, tx *sql.Tx, kind string) error {
	if !activities.IsCardLottery(kind) {
		return nil
	}
	enabled, err := cardLotteryEnabled(ctx, tx, kind)
	if err != nil {
		return err
	}
	if !enabled {
		return activities.ErrCardLotteryClosed
	}
	return nil
}
