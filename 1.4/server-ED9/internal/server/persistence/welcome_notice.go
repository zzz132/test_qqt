package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const welcomeNoticeRetryInterval = 30 * time.Second

// ReserveWelcomeNotice returns a delivery nonce only for a committed,
// unacknowledged gift claim. A lost TCP push can be retried on a later lobby
// request or login; no notification marks the gift itself as delivered.
func (store *PlayerStore) ReserveWelcomeNotice(ctx context.Context, uin uint32, campaignID string, now time.Time) (string, bool, error) {
	if store == nil || store.db == nil || uin == 0 || campaignID == "" {
		return "", false, fmt.Errorf("welcome notice requires store, UIN and campaign")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return "", false, fmt.Errorf("begin welcome notice: %w", err)
	}
	defer tx.Rollback()
	var claimed int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM player_welcome_claims WHERE uin = ? AND campaign_id = ?`, uin, campaignID).Scan(&claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read welcome claim: %w", err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", false, fmt.Errorf("create welcome notice nonce: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_welcome_notices(uin, campaign_id, nonce)
		VALUES(?, ?, ?) ON CONFLICT(uin, campaign_id) DO NOTHING`, uin, campaignID, hex.EncodeToString(random[:])); err != nil {
		return "", false, fmt.Errorf("prepare welcome notice: %w", err)
	}
	var nonce string
	var lastSent int64
	var acknowledged sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT nonce, last_sent_unix, acknowledged_unix
		FROM player_welcome_notices WHERE uin = ? AND campaign_id = ?`, uin, campaignID).Scan(&nonce, &lastSent, &acknowledged); err != nil {
		return "", false, fmt.Errorf("read welcome notice: %w", err)
	}
	if acknowledged.Valid || lastSent != 0 && now.Unix()-lastSent < int64(welcomeNoticeRetryInterval/time.Second) {
		if err := tx.Commit(); err != nil {
			return "", false, err
		}
		return "", false, nil
	}
	updated, err := tx.ExecContext(ctx, `UPDATE player_welcome_notices SET last_sent_unix = ?
		WHERE uin = ? AND campaign_id = ? AND acknowledged_unix IS NULL
		AND (last_sent_unix = 0 OR last_sent_unix <= ?)`, now.Unix(), uin, campaignID, now.Add(-welcomeNoticeRetryInterval).Unix())
	if err != nil {
		return "", false, fmt.Errorf("reserve welcome notice: %w", err)
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return nonce, count == 1, nil
}

// AcknowledgeWelcomeNotice accepts only the nonce attached to this account's
// committed claim. Repeated acknowledgements are harmless.
func (store *PlayerStore) AcknowledgeWelcomeNotice(ctx context.Context, uin uint32, campaignID, nonce string, now time.Time) (bool, error) {
	if store == nil || store.db == nil || uin == 0 || campaignID == "" || len(nonce) != 32 {
		return false, nil
	}
	result, err := store.db.ExecContext(ctx, `UPDATE player_welcome_notices SET acknowledged_unix = ?
		WHERE uin = ? AND campaign_id = ? AND nonce = ? AND acknowledged_unix IS NULL`, now.Unix(), uin, campaignID, nonce)
	if err != nil {
		return false, fmt.Errorf("acknowledge welcome notice: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 1 {
		return true, nil
	}
	var acknowledged sql.NullInt64
	err = store.db.QueryRowContext(ctx, `SELECT acknowledged_unix FROM player_welcome_notices
		WHERE uin = ? AND campaign_id = ? AND nonce = ?`, uin, campaignID, nonce).Scan(&acknowledged)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return acknowledged.Valid, err
}
