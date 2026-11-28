package persistence

import (
	"context"
	"database/sql"
	"fmt"
)

// DirectMoneyReceipt is the direct portion of one committed event, never a
// difference between current balances. Historical untracked rows remain zero.
type DirectMoneyReceipt struct{ Requested, Awarded uint32 }

func (s *PlayerStore) MatchDirectMoneyReceipt(ctx context.Context, nonce string, eventGameID, uin uint32) (DirectMoneyReceipt, bool, error) {
	var receipt DirectMoneyReceipt
	if s == nil || s.db == nil || len(nonce) != 32 || eventGameID == 0 || uin == 0 {
		return receipt, false, fmt.Errorf("direct money receipt requires process, event and account")
	}
	err := s.db.QueryRowContext(ctx, `SELECT direct_requested,direct_awarded FROM match_money_receipts WHERE run_nonce=? AND stage_game_id=? AND uin=?`, nonce, eventGameID, uin).Scan(&receipt.Requested, &receipt.Awarded)
	if err == sql.ErrNoRows {
		return receipt, false, nil
	}
	if err == nil && receipt.Awarded > receipt.Requested {
		return DirectMoneyReceipt{}, false, fmt.Errorf("invalid committed direct money receipt")
	}
	return receipt, err == nil, err
}

func normalizeMatchDirectMoneyColumnsTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(match_money_receipts)`)
	if err != nil {
		return err
	}
	found := make(map[string]bool)
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var value any
		if err = rows.Scan(&cid, &name, &kind, &notnull, &value, &pk); err != nil {
			rows.Close()
			return err
		}
		found[name] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, name := range []string{"direct_requested", "direct_awarded"} {
		if !found[name] {
			if _, err = tx.ExecContext(ctx, `ALTER TABLE match_money_receipts ADD COLUMN `+name+` INTEGER NOT NULL DEFAULT 0 CHECK (`+name+` BETWEEN 0 AND 4294967295)`); err != nil {
				return err
			}
		}
	}
	return nil
}
