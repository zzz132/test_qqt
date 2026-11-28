package persistence

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Auxiliary history retention covers exactly two write-mostly tables:
//
//   - match_money_receipts stores one settled money award per process nonce,
//     stage and account. No production query reads it. The durable replay
//     guards are player_match_reward_events (ordinary stage) and
//     adventure_reward_ledger (final/no-stage adventure), and both stay out of
//     this file. Removing an old receipt therefore loses audit convenience,
//     not idempotency.
//   - player_recent_base_changes feeds the 24h hourly base-ranking board. The
//     local_players profile trigger also prunes it at 48h, but an old deployed
//     trigger, an idle account or a database without a qualifying profile
//     update can leave expired rows behind.
//
// Nothing here deletes settlement guards, daily quota, wallets, inventory,
// competitive/room settlement receipts or batches. Deletion is a bounded
// batch inside one transaction per table, so a cancellation or error rolls
// back and a large legacy backlog drains over many rounds instead of one
// unbounded statement.
const (
	// AuxiliaryReceiptRetentionDays keeps the current Beijing business day and
	// the two preceding days. The day column is the award's business date, not
	// the insertion time, so this is a conservative window of at least 48h and
	// at most about 72h, never exactly 48h.
	AuxiliaryReceiptRetentionDays = 2
	// AuxiliaryRecentBaseChangeRetention matches the independent 48h window
	// already enforced by the profile trigger; the hourly board reads only 24h.
	AuxiliaryRecentBaseChangeRetention = 48 * time.Hour
	// AuxiliaryRetentionBatchLimit is the default per-table cap for one
	// maintenance round.
	AuxiliaryRetentionBatchLimit = 2000
	// AuxiliaryRetentionMaxBatch rejects callers that would remove an
	// effectively unbounded amount in one statement.
	AuxiliaryRetentionMaxBatch = 10000
)

// AuxiliaryRetentionResult reports one bounded maintenance round. The cutoff
// fields make the retention window observable in logs without row contents.
type AuxiliaryRetentionResult struct {
	MoneyReceiptsDeleted     int64
	RecentBaseChangesDeleted int64
	ReceiptCutoffDay         string
	RecentCutoffUnix         int64
}

// AuxiliaryReceiptCutoffDay returns the oldest Beijing business day retained
// for match_money_receipts. Rows with a valid day older than this are expired.
func AuxiliaryReceiptCutoffDay(now time.Time) string {
	return ChatTomeDayStart(now).AddDate(0, 0, -AuxiliaryReceiptRetentionDays).Format("2006-01-02")
}

// PruneAuxiliaryHistory removes one bounded batch from each auxiliary table.
// Each table has its own transaction: a failure or cancellation cannot leave a
// partially applied table, and a broken table does not block the other one.
func (store *PlayerStore) PruneAuxiliaryHistory(ctx context.Context, now time.Time, batchLimit int) (AuxiliaryRetentionResult, error) {
	if now.IsZero() {
		return AuxiliaryRetentionResult{}, fmt.Errorf("auxiliary retention requires a current time")
	}
	result := AuxiliaryRetentionResult{
		ReceiptCutoffDay: AuxiliaryReceiptCutoffDay(now),
		RecentCutoffUnix: now.UTC().Add(-AuxiliaryRecentBaseChangeRetention).Unix(),
	}
	var errs []error
	deleted, err := store.PruneAuxiliaryMatchMoneyReceipts(ctx, now, batchLimit)
	if err != nil {
		errs = append(errs, fmt.Errorf("match money receipts: %w", err))
	} else {
		result.MoneyReceiptsDeleted = deleted
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		// Do not start another statement on a canceled context.
		if len(errs) == 0 {
			errs = append(errs, ctxErr)
		}
		return result, errors.Join(errs...)
	}
	deleted, err = store.PruneAuxiliaryRecentBaseChanges(ctx, now, batchLimit)
	if err != nil {
		errs = append(errs, fmt.Errorf("recent base changes: %w", err))
	} else {
		result.RecentBaseChangesDeleted = deleted
	}
	return result, errors.Join(errs...)
}

// PruneAuxiliaryMatchMoneyReceipts removes at most batchLimit receipts whose
// Beijing business day is older than today minus AuxiliaryReceiptRetentionDays.
// Only canonical calendar days are eligible: malformed, unknown and future
// values are retained rather than guessed from insertion time.
func (store *PlayerStore) PruneAuxiliaryMatchMoneyReceipts(ctx context.Context, now time.Time, batchLimit int) (int64, error) {
	if err := store.validateAuxiliaryRetention(now, batchLimit); err != nil {
		return 0, err
	}
	return store.deleteAuxiliaryRows(ctx, `DELETE FROM match_money_receipts
		WHERE rowid IN (
			SELECT rowid FROM match_money_receipts
			WHERE day < ?
			  AND day GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]'
			  AND date(day) = day
			ORDER BY day
			LIMIT ?
		)`, AuxiliaryReceiptCutoffDay(now), batchLimit)
}

// PruneAuxiliaryRecentBaseChanges removes at most batchLimit recorded buckets
// older than AuxiliaryRecentBaseChangeRetention. Future and non-positive
// recorded_unix rows are left for investigation instead of being treated as
// clock-relative history.
func (store *PlayerStore) PruneAuxiliaryRecentBaseChanges(ctx context.Context, now time.Time, batchLimit int) (int64, error) {
	if err := store.validateAuxiliaryRetention(now, batchLimit); err != nil {
		return 0, err
	}
	return store.deleteAuxiliaryRows(ctx, `DELETE FROM player_recent_base_changes
		WHERE rowid IN (
			SELECT rowid FROM player_recent_base_changes
			WHERE recorded_unix > 0 AND recorded_unix < ?
			ORDER BY recorded_unix
			LIMIT ?
		)`, now.UTC().Add(-AuxiliaryRecentBaseChangeRetention).Unix(), batchLimit)
}

func (store *PlayerStore) validateAuxiliaryRetention(now time.Time, batchLimit int) error {
	if store == nil || store.db == nil {
		return fmt.Errorf("player store is nil")
	}
	if now.IsZero() {
		return fmt.Errorf("auxiliary retention requires a current time")
	}
	if batchLimit <= 0 || batchLimit > AuxiliaryRetentionMaxBatch {
		return fmt.Errorf("auxiliary retention batch limit %d is outside 1..%d", batchLimit, AuxiliaryRetentionMaxBatch)
	}
	return nil
}

func (store *PlayerStore) deleteAuxiliaryRows(ctx context.Context, statement string, args ...any) (int64, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin auxiliary retention: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, fmt.Errorf("delete expired auxiliary rows: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count deleted auxiliary rows: %w", err)
	}
	if err = tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit auxiliary retention: %w", err)
	}
	return deleted, nil
}
