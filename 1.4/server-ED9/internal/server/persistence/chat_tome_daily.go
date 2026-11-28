package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var chatTomeBeijing = time.FixedZone("Beijing", 8*60*60)

const chatTomeDailyStateSchema = `CREATE TABLE IF NOT EXISTS chat_tome_daily_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	day_unix INTEGER NOT NULL CHECK (day_unix > 0)
)`

const chatTomeDailyBonusSchema = `CREATE TABLE IF NOT EXISTS player_chat_tome_daily_bonus (
	uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
	day_unix INTEGER NOT NULL CHECK (day_unix > 0),
	multiplier INTEGER NOT NULL CHECK (multiplier BETWEEN 2 AND 8)
)`

const chatTomeKindsSQL = `effect_kind IN ('chat_tome', 'chat_tome_4052', 'chat_tome_4055', 'chat_tome_4058')
	AND item_id IN (4052, 4055, 4058)`

// Expiry is a Beijing midnight. Its distance from today's midnight is the
// remaining number of days, so advancing a day subtracts exactly one without
// rewriting every still-active card or ever consuming unused inventory.
func ChatTomeDayStart(now time.Time) time.Time {
	local := now.In(chatTomeBeijing)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, chatTomeBeijing)
}

func chatTomeExpiry(now time.Time, duration time.Duration) time.Time {
	days := duration / (24 * time.Hour)
	if duration%(24*time.Hour) != 0 {
		days++
	}
	return ChatTomeDayStart(now).Add(time.Duration(days) * 24 * time.Hour)
}

// RefreshDailyChatTomes removes exhausted effects and builds one current-day
// multiplier per active account. The durable day marker makes restarts and
// concurrent callers idempotent. Missed midnights are accounted for directly
// from expiry, including for offline accounts. No profile or inventory is read.
func (store *PlayerStore) RefreshDailyChatTomes(ctx context.Context, now time.Time) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("daily chat tomes require a player store")
	}
	day := ChatTomeDayStart(now).Unix()
	if day <= 0 {
		return fmt.Errorf("invalid chat tome day")
	}
	if store.chatTomeDay.Load() == day {
		return nil
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin daily chat tomes: %w", err)
	}
	defer tx.Rollback()
	var previous int64
	err = tx.QueryRowContext(ctx, `SELECT day_unix FROM chat_tome_daily_state WHERE id = 1`).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("load chat tome day: %w", err)
	}
	if previous > day {
		return fmt.Errorf("chat tome day %d precedes settled day %d", day, previous)
	}
	if previous != day {
		if previous == 0 {
			// Preserve every still-valid old 24-hour purchase: round its paid
			// expiry up to midnight once. Already expired cards stay expired.
			if _, err = tx.ExecContext(ctx, `UPDATE player_timed_effects SET
				expires_unix = CAST((expires_unix + 28800 + 86399) / 86400 AS INTEGER) * 86400 - 28800
				WHERE `+chatTomeKindsSQL+` AND expires_unix > ?`, now.Unix()); err != nil {
				return fmt.Errorf("align existing chat tome expiry: %w", err)
			}
		}
		cutoff := day
		if previous == 0 {
			cutoff = now.Unix()
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM player_timed_effects WHERE `+chatTomeKindsSQL+` AND expires_unix <= ?`, cutoff); err != nil {
			return fmt.Errorf("expire daily chat tomes: %w", err)
		}
		// Only today's active accounts remain; account/day history and offline
		// players are never accumulated in memory.
		if _, err = tx.ExecContext(ctx, `DELETE FROM player_chat_tome_daily_bonus`); err != nil {
			return fmt.Errorf("replace daily chat tome bonuses: %w", err)
		}
		if err = insertChatTomeDailyBonusesTx(ctx, tx, day, 0); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO chat_tome_daily_state(id, day_unix) VALUES(1, ?)
			ON CONFLICT(id) DO UPDATE SET day_unix = excluded.day_unix`, day); err != nil {
			return fmt.Errorf("save chat tome day: %w", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("commit daily chat tomes: %w", err)
	}
	for prior := store.chatTomeDay.Load(); prior < day; prior = store.chatTomeDay.Load() {
		if store.chatTomeDay.CompareAndSwap(prior, day) {
			break
		}
	}
	return nil
}

func insertChatTomeDailyBonusesTx(ctx context.Context, tx *sql.Tx, day int64, uin uint32) error {
	filter := ""
	args := []any{day, day}
	if uin != 0 {
		filter = " AND uin = ?"
		args = append(args, uin)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO player_chat_tome_daily_bonus(uin, day_unix, multiplier)
		SELECT uin, ?, 1 + SUM(CASE item_id WHEN 4052 THEN 1 WHEN 4055 THEN 2 WHEN 4058 THEN 4 END)
		FROM (SELECT DISTINCT uin, item_id FROM player_timed_effects WHERE `+chatTomeKindsSQL+`
			AND expires_unix > ?`+filter+`) GROUP BY uin`, args...)
	if err != nil {
		return fmt.Errorf("calculate daily chat tome bonuses: %w", err)
	}
	return nil
}

// DailyChatTomeMultiplier reads the previously computed scalar. Callers cache
// it on the owning live session for this day and invalidate on explicit use.
func (store *PlayerStore) DailyChatTomeMultiplier(ctx context.Context, uin uint32, now time.Time) (uint32, error) {
	if uin == 0 {
		return 0, fmt.Errorf("daily chat tome multiplier requires a UIN")
	}
	if err := store.RefreshDailyChatTomes(ctx, now); err != nil {
		return 0, err
	}
	var settledDay int64
	var multiplier uint32
	err := store.db.QueryRowContext(ctx, `SELECT state.day_unix, COALESCE(bonus.multiplier, 1)
		FROM chat_tome_daily_state AS state LEFT JOIN player_chat_tome_daily_bonus AS bonus
		ON bonus.uin = ? AND bonus.day_unix = state.day_unix WHERE state.id = 1`, uin).Scan(&settledDay, &multiplier)
	if err != nil {
		return 0, fmt.Errorf("load daily chat tome multiplier: %w", err)
	}
	if settledDay != ChatTomeDayStart(now).Unix() {
		return 0, fmt.Errorf("chat tome multiplier day changed during lookup")
	}
	return multiplier, nil
}
