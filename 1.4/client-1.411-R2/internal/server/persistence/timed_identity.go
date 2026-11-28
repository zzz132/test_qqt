package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

// grantTimedPurpleDiamondTx stores a temporary purple-diamond entitlement in
// the caller's transaction. It deliberately leaves profile_json.Identity
// untouched: that field is the permanent identity granted through GM tools.
// The welcome-claim record and the entitlement should be committed together.
func grantTimedPurpleDiamondTx(ctx context.Context, tx *sql.Tx, uin uint32, now time.Time, duration time.Duration) error {
	if tx == nil || uin == 0 || now.IsZero() || now.Unix() < 0 || duration <= 0 || duration%time.Second != 0 {
		return fmt.Errorf("invalid timed purple-diamond grant")
	}
	expires := now.Add(duration)
	expiresUnix := expires.Unix()
	if expires.Nanosecond() > 0 {
		// The storage granularity is one second; round up so a fractional
		// grant timestamp never shortens the promised duration.
		expiresUnix++
	}
	if expiresUnix <= now.Unix() {
		return fmt.Errorf("timed purple-diamond expiry must follow grant time")
	}
	// A repeated grant may not shorten an already longer entitlement. The
	// campaign's unique claim row, not this upsert, prevents duplicate claims.
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_timed_purple_diamond(uin, expires_unix) VALUES(?, ?)
		ON CONFLICT(uin) DO UPDATE SET expires_unix = MAX(expires_unix, excluded.expires_unix)`, uin, expiresUnix); err != nil {
		return fmt.Errorf("grant timed purple diamond to UIN %d: %w", uin, err)
	}
	return nil
}

// EffectiveIdentity projects the active temporary purple-diamond bit over a
// stored permanent identity. It does not write profile_json, and an expired
// entitlement never removes any bit already present in storedIdentity.
func (store *PlayerStore) EffectiveIdentity(ctx context.Context, uin uint32, storedIdentity uint32, now time.Time) (uint32, error) {
	if store == nil {
		return 0, fmt.Errorf("timed identity lookup requires a store, UIN, and current time")
	}
	return effectiveIdentityFrom(ctx, store.db, uin, storedIdentity, now)
}

func effectiveIdentityFrom(ctx context.Context, db *sql.DB, uin uint32, storedIdentity uint32, now time.Time) (uint32, error) {
	if db == nil || uin == 0 || now.IsZero() {
		return 0, fmt.Errorf("timed identity lookup requires a store, UIN, and current time")
	}
	var managedIdentity uint32
	managedErr := db.QueryRowContext(ctx, `SELECT identity FROM player_staff_roles WHERE uin=?`, uin).Scan(&managedIdentity)
	if managedErr != nil && !errors.Is(managedErr, sql.ErrNoRows) {
		return 0, managedErr
	}
	var newbieRole uint8
	newbieErr := db.QueryRowContext(ctx, `SELECT role FROM player_newbie_roles WHERE uin=?`, uin).Scan(&newbieRole)
	if newbieErr != nil && !errors.Is(newbieErr, sql.ErrNoRows) {
		return 0, newbieErr
	}
	expiresUnix, err := activePurpleDiamondExpiryFrom(ctx, db, uin, now)
	if err != nil {
		return 0, err
	}
	return projectEffectiveIdentity(storedIdentity, managedIdentity, managedErr == nil, newbieRole, expiresUnix != 0), nil
}

// Shared by single-player and batched display projections. A staff override
// replaces stored bits, then the authoritative weekly colour and active timed
// entitlement are applied. This function never persists the projected value.
func projectEffectiveIdentity(stored, managed uint32, hasManaged bool, newbie uint8, timedPurple bool) uint32 {
	stored = game.StripNewbieIdentityBits(stored)
	if hasManaged {
		stored = game.StripNewbieIdentityBits(managed)
	}
	stored |= game.NewbieColorIdentity(game.NewbieRole(newbie))
	if timedPurple {
		stored |= uint32(game.IdentityPurpleDiamond)
	}
	return stored
}

// ActivePurpleDiamondExpiry returns zero when the account has no current timed entitlement.
func (store *PlayerStore) ActivePurpleDiamondExpiry(ctx context.Context, uin uint32, now time.Time) (int64, error) {
	return activePurpleDiamondExpiryFrom(ctx, store.db, uin, now)
}

func activePurpleDiamondExpiryFrom(ctx context.Context, db *sql.DB, uin uint32, now time.Time) (int64, error) {
	var expiresUnix int64
	err := db.QueryRowContext(ctx, `SELECT expires_unix FROM player_timed_purple_diamond WHERE uin = ? AND expires_unix > ?`, uin, now.Unix()).Scan(&expiresUnix)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load timed purple diamond for UIN %d: %w", uin, err)
	}
	return expiresUnix, nil
}
