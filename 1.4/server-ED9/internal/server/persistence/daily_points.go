package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// DailyPointsEarned returns the points one account has already earned on the
// given local calendar day. Missing rows read as zero.
func (store *PlayerStore) DailyPointsEarned(ctx context.Context, uin uint32, day string) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 || day == "" {
		return 0, fmt.Errorf("daily points lookup requires a player store, UIN, and day")
	}
	var points int64
	err := store.db.QueryRowContext(ctx,
		`SELECT points FROM player_daily_points WHERE uin = ? AND day = ?`, uin, day).Scan(&points)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load daily points for UIN %d on %s: %w", uin, day, err)
	}
	if points <= 0 {
		return 0, nil
	}
	return uint32(points), nil
}

// AddDailyPoints adds one settled award to the account's daily counter.
func (store *PlayerStore) AddDailyPoints(ctx context.Context, uin uint32, day string, delta uint32) error {
	if store == nil || store.db == nil || uin == 0 || day == "" {
		return fmt.Errorf("daily points update requires a player store, UIN, and day")
	}
	if delta == 0 {
		return nil
	}
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO player_daily_points (uin, day, points) VALUES (?, ?, ?)
		 ON CONFLICT(uin, day) DO UPDATE SET points = points + excluded.points`,
		uin, day, delta); err != nil {
		return fmt.Errorf("add daily points for UIN %d on %s: %w", uin, day, err)
	}
	return nil
}

// DailyMoneyEarned reads the same ledger/day as ordinary coin settlement.
func (store *PlayerStore) DailyMoneyEarned(ctx context.Context, uin uint32, day string) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 || day == "" {
		return 0, fmt.Errorf("daily money lookup requires store, UIN and day")
	}
	var earned uint32
	err := store.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT money FROM player_daily_money WHERE uin=? AND day=?),0)`, uin, day).Scan(&earned)
	return earned, err
}

// ReserveDailyMoney atomically reserves up to limit sugar coins for one
// account and local calendar day. Explicitly exempt rewards bypass this method.
func (store *PlayerStore) ReserveDailyMoney(ctx context.Context, uin uint32, day string, requested, limit uint32) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 || day == "" {
		return 0, fmt.Errorf("daily money reservation requires a player store, UIN, and day")
	}
	if requested == 0 || limit == 0 {
		return requested, nil
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin daily money reservation: %w", err)
	}
	defer tx.Rollback()
	var earned uint32
	err = tx.QueryRowContext(ctx, `SELECT money FROM player_daily_money WHERE uin = ? AND day = ?`, uin, day).Scan(&earned)
	if errors.Is(err, sql.ErrNoRows) {
		earned = 0
	} else if err != nil {
		return 0, fmt.Errorf("load daily money for UIN %d on %s: %w", uin, day, err)
	}
	granted := requested
	if earned >= limit {
		granted = 0
	} else if granted > limit-earned {
		granted = limit - earned
	}
	if granted > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO player_daily_money (uin, day, money) VALUES (?, ?, ?)
			ON CONFLICT(uin, day) DO UPDATE SET money = money + excluded.money`, uin, day, granted); err != nil {
			return 0, fmt.Errorf("reserve daily money for UIN %d on %s: %w", uin, day, err)
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit daily money reservation: %w", err)
	}
	return granted, nil
}
