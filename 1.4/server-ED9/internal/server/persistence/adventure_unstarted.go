package persistence

import (
	"context"
	"fmt"
)

// CancelUnstartedAdventureRewards removes only empty registration placeholders
// for a preparation that never entered a match. Any held or finalized reward
// protects the entire party; cancellation must never settle it as a loss.
func (store *PlayerStore) CancelUnstartedAdventureRewards(ctx context.Context, nonce string, gameID uint32) error {
	if len(nonce) != 32 || gameID == 0 {
		return fmt.Errorf("unstarted adventure cancellation requires process and game identity")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var held int
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND
		(ready<>0 OR finalized<>0 OR base_courage<>0 OR won<>0 OR whole_elapsed_ms<>0 OR shortest_stage_ms<>0 OR
		experience_multiplier<>0 OR courage_multiplier<>0 OR deducted_experience<>0 OR deducted_courage<>0 OR
		awarded_experience<>0 OR ranking_base_courage IS NOT NULL OR award_multiplier<>1 OR clear_time_violated<>0 OR victory_money<>0 OR
		item_use_rule_version<>0 OR item_use_count<>0 OR item_use_percent<>0 OR team_money_award_json<>'null')`, nonce, gameID).Scan(&held)
	if err != nil {
		return err
	}
	if held != 0 {
		return fmt.Errorf("adventure game %d contains held rewards; cannot cancel unstarted registration", gameID)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=?`, nonce, gameID); err != nil {
		return err
	}
	return tx.Commit()
}
