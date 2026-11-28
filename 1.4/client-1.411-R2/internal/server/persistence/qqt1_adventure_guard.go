package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"qqtang/internal/protocol/game"
)

const adventureGuardSchema = `CREATE TABLE IF NOT EXISTS adventure_guard_bans (
 uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
 banned_until INTEGER NOT NULL, reason TEXT NOT NULL, revision INTEGER NOT NULL DEFAULT 1);
CREATE TABLE IF NOT EXISTS adventure_guard_actions (
 action_key TEXT PRIMARY KEY, reason TEXT NOT NULL, created_utc TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS adventure_guard_targets (
 action_key TEXT NOT NULL REFERENCES adventure_guard_actions(action_key),
 uin INTEGER NOT NULL, PRIMARY KEY(action_key,uin));`

// Freeze only the ban fields after the first guard action. Both active bans
// and GM-cleared tombstones are authoritative over ordinary stale profile
// saves. Inventory, balances and all other fields keep their original path.
func protectAdventureGuardBanTx(ctx context.Context, tx *sql.Tx, uin uint32, profile *game.PlayerProfile) error {
	var until int64
	var reason string
	err := tx.QueryRowContext(ctx, `SELECT banned_until,reason FROM adventure_guard_bans WHERE uin=?`, uin).Scan(&until, &reason)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	profile.BannedUntil, profile.BanReason = until, reason
	return nil
}

// The action receipt and all participants' bans commit atomically. Replaying
// an old action after a GM unban must never ban those accounts a second time.
func (store *PlayerStore) ApplyAdventureGuardBan(ctx context.Context, key string, roomID uint16, uins []uint32, reason string) (bool, error) {
	if len(key) < 16 || len(key) > 200 || len(uins) < 1 || len(uins) > 8 || reason == "" || utf8.RuneCountInString(reason) > 200 {
		return false, fmt.Errorf("invalid adventure guard action")
	}
	uins = append([]uint32(nil), uins...)
	sort.Slice(uins, func(i, j int) bool { return uins[i] < uins[j] })
	for i, uin := range uins {
		if uin == 0 || (i > 0 && uin == uins[i-1]) {
			return false, fmt.Errorf("invalid adventure guard target")
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	applied, err := applyAdventureGuardBanTx(ctx, tx, key, roomID, uins, reason, "adventure_guard_ban")
	if err != nil || !applied {
		return applied, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// Shared by the old explicit guard and the new single-account integrity rule.
// Callers validate their own evidence first and commit its audit in this same
// transaction; cleared tombstones and old-action replay semantics stay intact.
func applyAdventureGuardBanTx(ctx context.Context, tx *sql.Tx, key string, roomID uint16, uins []uint32, reason, moderationAction string) (bool, error) {
	var existing string
	err := tx.QueryRowContext(ctx, `SELECT action_key FROM adventure_guard_actions WHERE action_key=?`, key).Scan(&existing)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO adventure_guard_actions VALUES(?,?,?)`, key, reason, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return false, err
	}
	for _, uin := range uins {
		profile, loadErr := readProfileRecordTx(ctx, tx, uin)
		if loadErr != nil {
			return false, loadErr
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO adventure_guard_bans(uin,banned_until,reason) VALUES(?,?,?) ON CONFLICT(uin) DO UPDATE SET banned_until=excluded.banned_until,reason=excluded.reason,revision=revision+1`, uin, game.BannedUntilForever, reason); err != nil {
			return false, err
		}
		profile.BannedUntil, profile.BanReason = game.BannedUntilForever, reason
		if err = writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO adventure_guard_targets VALUES(?,?)`, key, uin); err != nil {
			return false, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_actions(actor_uin,actor_authority,action,target_uin,room_id,duration_seconds,reason,created_unix) VALUES(0,'system',?,?,?,0,?,?)`, moderationAction, uin, roomID, reason, time.Now().Unix()); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Called only from explicit GM ban editing/unbanning, never ordinary saves.
// It preserves a durable cleared row so a late offline profile cannot revive
// the just-lifted guard ban.
func (store *PlayerStore) OverrideAdventureGuardBan(ctx context.Context, uin uint32, until int64, reason string) error {
	if uin == 0 || utf8.RuneCountInString(reason) > 200 {
		return fmt.Errorf("invalid guard override")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	changed, err := tx.ExecContext(ctx, `UPDATE adventure_guard_bans SET banned_until=?,reason=?,revision=revision+1 WHERE uin=?`, until, reason, uin)
	if err != nil {
		return err
	}
	count, err := changed.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return err
	}
	profile.BannedUntil, profile.BanReason = until, reason
	if err = writeProfileRecordTx(ctx, tx, uin, profile); err != nil {
		return err
	}
	return tx.Commit()
}
