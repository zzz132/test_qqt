package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ModerationState is one account's anti-multi-boxing record.
type ModerationState struct {
	Warnings    uint32
	BanCount    uint32
	BannedUntil int64
}

func (store *PlayerStore) Moderation(ctx context.Context, uin uint32) (ModerationState, error) {
	if store == nil || store.db == nil || uin == 0 {
		return ModerationState{}, fmt.Errorf("moderation lookup requires a player store and UIN")
	}
	var warnings, banCount, bannedUntil int64
	err := store.db.QueryRowContext(ctx,
		`SELECT warnings, ban_count, banned_until FROM player_moderation WHERE uin = ?`, uin).
		Scan(&warnings, &banCount, &bannedUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return ModerationState{}, nil
	}
	if err != nil {
		return ModerationState{}, fmt.Errorf("load moderation for UIN %d: %w", uin, err)
	}
	if warnings < 0 {
		warnings = 0
	}
	if banCount < 0 {
		banCount = 0
	}
	return ModerationState{Warnings: uint32(warnings), BanCount: uint32(banCount), BannedUntil: bannedUntil}, nil
}

// AddModerationWarning increments the warning counter and returns its new value.
func (store *PlayerStore) AddModerationWarning(ctx context.Context, uin uint32) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 {
		return 0, fmt.Errorf("moderation warning requires a player store and UIN")
	}
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO player_moderation (uin, warnings) VALUES (?, 1)
		 ON CONFLICT(uin) DO UPDATE SET warnings = warnings + 1`, uin); err != nil {
		return 0, fmt.Errorf("add moderation warning for UIN %d: %w", uin, err)
	}
	state, err := store.Moderation(ctx, uin)
	if err != nil {
		return 0, err
	}
	return state.Warnings, nil
}

// ApplyModerationBan records one ban and clears the accumulated warnings.
func (store *PlayerStore) ApplyModerationBan(ctx context.Context, uin uint32, banCount uint32, bannedUntil int64) error {
	if store == nil || store.db == nil || uin == 0 {
		return fmt.Errorf("moderation ban requires a player store and UIN")
	}
	if _, err := store.db.ExecContext(ctx,
		`INSERT INTO player_moderation (uin, warnings, ban_count, banned_until) VALUES (?, 0, ?, ?)
		 ON CONFLICT(uin) DO UPDATE SET warnings = 0, ban_count = excluded.ban_count, banned_until = excluded.banned_until`,
		uin, int64(banCount), bannedUntil); err != nil {
		return fmt.Errorf("apply moderation ban for UIN %d: %w", uin, err)
	}
	return nil
}
