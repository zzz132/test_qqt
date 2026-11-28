package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrMatchSettlementAlreadyApplied = errors.New("match settlement already applied")

// The nonce is generated once per server-process PlayerService. Game IDs are
// allocated in memory and may repeat after a restart, so neither UIN nor game
// ID alone is a safe durable idempotency key.
func ensurePetCardRewardEvents(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS player_match_reward_events (
		uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		run_nonce TEXT NOT NULL CHECK (length(run_nonce) = 32),
		stage_game_id INTEGER NOT NULL CHECK (stage_game_id > 0 AND stage_game_id <= 4294967295),
		applied_utc TEXT NOT NULL,
		PRIMARY KEY (uin, run_nonce, stage_game_id)
	)`)
	if err != nil {
		return fmt.Errorf("create match reward event journal: %w", err)
	}
	return nil
}

func claimMatchRewardEventTx(ctx context.Context, tx *sql.Tx, uin, stageGameID uint32, runNonce string) error {
	if uin == 0 || stageGameID == 0 || len(runNonce) != 32 {
		return fmt.Errorf("match reward event requires UIN, stage game ID, and process nonce")
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO player_match_reward_events(uin,run_nonce,stage_game_id,applied_utc)
		VALUES(?,?,?,?) ON CONFLICT(uin,run_nonce,stage_game_id) DO NOTHING`,
		uin, runNonce, stageGameID, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("claim match reward event for UIN %d stage %d: %w", uin, stageGameID, err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return err
	} else if affected != 1 {
		return fmt.Errorf("UIN %d stage %d: %w", uin, stageGameID, ErrMatchSettlementAlreadyApplied)
	}
	return nil
}
