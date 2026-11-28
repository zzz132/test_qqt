package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	TimedEffectChatTome       = "chat_tome"
	TimedEffectLoveCard       = "love_card"
	timedEffectsSchemaColumns = `(
		uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		effect_kind TEXT NOT NULL CHECK (effect_kind IN ('chat_tome', 'love_card', 'chat_tome_4052', 'chat_tome_4055', 'chat_tome_4058')),
		item_id INTEGER NOT NULL CHECK (item_id > 0 AND item_id <= 65535),
		expires_unix INTEGER NOT NULL CHECK (expires_unix > 0),
		PRIMARY KEY (uin, effect_kind)
	)`
)

// TimedEffectSpec describes cards enabled on explicit use. Chat tome durations
// are day counts settled at Beijing midnight; love cards use elapsed time.
func TimedEffectSpec(itemID uint16) (string, time.Duration, bool) {
	switch itemID {
	case 4052, 4055, 4058:
		return TimedEffectChatTome, 24 * time.Hour, true
	case 4061:
		return TimedEffectLoveCard, 24 * time.Hour, true
	case 4062:
		return TimedEffectLoveCard, 7 * 24 * time.Hour, true
	default:
		return "", 0, false
	}
}

// SQLite cannot widen a CHECK constraint in place, so preserve existing effects
// while replacing the original two-kind table. Per-tome keys from older
// purchase-activated buffs remain readable until their existing expiry.
func normalizeTimedEffectsTx(ctx context.Context, tx *sql.Tx) error {
	var definition string
	if err := tx.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'player_timed_effects'`).Scan(&definition); err != nil {
		return fmt.Errorf("read timed effect schema: %w", err)
	}
	if strings.Contains(definition, "'chat_tome_4052'") &&
		strings.Contains(definition, "'chat_tome_4055'") &&
		strings.Contains(definition, "'chat_tome_4058'") {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE player_timed_effects_upgrade ` + timedEffectsSchemaColumns,
		`INSERT INTO player_timed_effects_upgrade(uin, effect_kind, item_id, expires_unix)
			SELECT uin, effect_kind, item_id, expires_unix FROM player_timed_effects`,
		`DROP TABLE player_timed_effects`,
		`ALTER TABLE player_timed_effects_upgrade RENAME TO player_timed_effects`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("upgrade timed effect schema: %w", err)
		}
	}
	return nil
}

// ActivateTimedEffect consumes one item and starts its timed effect. Different
// chat tomes have independent remaining days; another active copy of the same tome is
// rejected without consumption. Love cards remain exclusive by category.
func (store *PlayerStore) ActivateTimedEffect(ctx context.Context, uin uint32, kind string, itemID uint16, now time.Time, duration time.Duration) (uint32, time.Time, error) {
	if store == nil || store.db == nil || uin == 0 || itemID == 0 || duration <= 0 ||
		(kind != TimedEffectChatTome && kind != TimedEffectLoveCard) {
		return 0, time.Time{}, fmt.Errorf("invalid timed effect activation")
	}
	storageKind := kind
	if kind == TimedEffectChatTome {
		if itemID != 4052 && itemID != 4055 && itemID != 4058 {
			return 0, time.Time{}, fmt.Errorf("item %d is not a chat tome", itemID)
		}
		storageKind = fmt.Sprintf("chat_tome_%d", itemID)
		if err := store.RefreshDailyChatTomes(ctx, now); err != nil {
			return 0, time.Time{}, err
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("begin timed effect activation: %w", err)
	}
	defer tx.Rollback()
	if kind == TimedEffectChatTome {
		var day int64
		if err = tx.QueryRowContext(ctx, `SELECT day_unix FROM chat_tome_daily_state WHERE id = 1`).Scan(&day); err != nil || day != ChatTomeDayStart(now).Unix() {
			return 0, time.Time{}, fmt.Errorf("chat tome activation day changed: %v", err)
		}
	}
	// A legacy common-key row still owns its purchased expiry. It conflicts
	// only with a new copy of that same tome, never with another tome tier.
	var activeItem uint16
	var activeExpiry int64
	err = tx.QueryRowContext(ctx, `SELECT item_id, expires_unix FROM player_timed_effects
		WHERE uin = ? AND (effect_kind = ? OR (? = 'chat_tome' AND effect_kind = 'chat_tome' AND item_id = ?))
		ORDER BY expires_unix DESC LIMIT 1`, uin, storageKind, kind, itemID).Scan(&activeItem, &activeExpiry)
	if err == nil && activeExpiry > now.Unix() {
		return 0, time.Time{}, fmt.Errorf("%s effect item %d remains active until %d", kind, activeItem, activeExpiry)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, fmt.Errorf("load timed effect: %w", err)
	}
	remaining, err := consumeInventoryItemTx(ctx, tx, uin, itemID)
	if err != nil {
		return 0, time.Time{}, err
	}
	expires := now.Add(duration)
	if kind == TimedEffectChatTome {
		expires = chatTomeExpiry(now, duration)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_timed_effects(uin, effect_kind, item_id, expires_unix) VALUES(?, ?, ?, ?)
		ON CONFLICT(uin, effect_kind) DO UPDATE SET item_id = excluded.item_id, expires_unix = excluded.expires_unix`,
		uin, storageKind, itemID, expires.Unix()); err != nil {
		return 0, time.Time{}, fmt.Errorf("save timed effect: %w", err)
	}
	if kind == TimedEffectChatTome {
		if _, err = tx.ExecContext(ctx, `DELETE FROM player_chat_tome_daily_bonus WHERE uin = ?`, uin); err != nil {
			return 0, time.Time{}, fmt.Errorf("replace activated chat tome bonus: %w", err)
		}
		if err = insertChatTomeDailyBonusesTx(ctx, tx, ChatTomeDayStart(now).Unix(), uin); err != nil {
			return 0, time.Time{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, time.Time{}, fmt.Errorf("commit timed effect activation: %w", err)
	}
	return remaining, expires, nil
}

type ChatTomeEffect struct {
	ItemID    uint16
	ExpiresAt time.Time
}

// ActiveChatTomes returns each active tier once, including both generations
// of storage keys. Duplicate legacy rows use the latest paid expiry instead
// of granting the same card's bonus twice.
func (store *PlayerStore) ActiveChatTomes(ctx context.Context, uin uint32, now time.Time) ([]ChatTomeEffect, error) {
	if store == nil || store.db == nil || uin == 0 {
		return nil, fmt.Errorf("chat tome lookup requires a player store and UIN")
	}
	rows, err := store.db.QueryContext(ctx, `SELECT item_id, MAX(expires_unix) FROM player_timed_effects
		WHERE uin = ? AND effect_kind IN ('chat_tome', 'chat_tome_4052', 'chat_tome_4055', 'chat_tome_4058')
		AND item_id IN (4052, 4055, 4058) AND expires_unix > ?
		GROUP BY item_id ORDER BY item_id`, uin, now.Unix())
	if err != nil {
		return nil, fmt.Errorf("load active chat tomes: %w", err)
	}
	defer rows.Close()
	var effects []ChatTomeEffect
	for rows.Next() {
		var effect ChatTomeEffect
		var expires int64
		if err := rows.Scan(&effect.ItemID, &expires); err != nil {
			return nil, err
		}
		effect.ExpiresAt = time.Unix(expires, 0)
		effects = append(effects, effect)
	}
	return effects, rows.Err()
}

func (store *PlayerStore) ActiveTimedEffect(ctx context.Context, uin uint32, kind string, now time.Time) (uint16, time.Time, bool, error) {
	if store == nil || store.db == nil || uin == 0 {
		return 0, time.Time{}, false, fmt.Errorf("timed effect lookup requires a player store and UIN")
	}
	var itemID uint16
	var expires int64
	var err error
	if kind == TimedEffectChatTome {
		err = store.db.QueryRowContext(ctx, `SELECT item_id, expires_unix FROM player_timed_effects
			WHERE uin = ? AND effect_kind IN (?, 'chat_tome_4052', 'chat_tome_4055', 'chat_tome_4058') AND expires_unix > ?
			ORDER BY item_id DESC LIMIT 1`, uin, kind, now.Unix()).Scan(&itemID, &expires)
	} else {
		err = store.db.QueryRowContext(ctx, `SELECT item_id, expires_unix FROM player_timed_effects WHERE uin = ? AND effect_kind = ?`, uin, kind).Scan(&itemID, &expires)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, err
	}
	expiry := time.Unix(expires, 0)
	return itemID, expiry, now.Before(expiry), nil
}

// ReserveDailyChatIdleSeconds atomically accounts effective chat-room time.
func (store *PlayerStore) ReserveDailyChatIdleSeconds(ctx context.Context, uin uint32, day string, requested, limit uint32) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 || day == "" || limit == 0 {
		return 0, fmt.Errorf("daily chat-idle reservation is invalid")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var used uint32
	err = tx.QueryRowContext(ctx, `SELECT seconds FROM player_daily_chat_idle WHERE uin = ? AND day = ?`, uin, day).Scan(&used)
	if errors.Is(err, sql.ErrNoRows) {
		used = 0
	} else if err != nil {
		return 0, err
	}
	granted := requested
	if used >= limit {
		granted = 0
	} else if granted > limit-used {
		granted = limit - used
	}
	if granted > 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO player_daily_chat_idle(uin, day, seconds) VALUES(?, ?, ?)
			ON CONFLICT(uin, day) DO UPDATE SET seconds = seconds + excluded.seconds`, uin, day, granted)
		if err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return granted, nil
}
