package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"qqtang/internal/game/contests"
)

// ContestPersonalRecord returns the player's strongest valid performance for
// one mode and map. It is independent of today's published choice and the
// recording certification required by the official leaderboard. FinishContest
// already persists these candidates atomically with the original result.
// This read never scans recordings, changes eligibility, or issues rewards.
func (store *PlayerStore) ContestPersonalRecord(ctx context.Context, uin uint32, kind contests.Kind, mapID uint32) (*contests.Result, error) {
	if err := validateContestBestRequest(uin, kind, mapID, 0); err != nil {
		return nil, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT run_id FROM contest_best_candidates
		WHERE kind=? AND map_id=? AND uin=? ORDER BY score_key LIMIT 1`, string(kind), mapID, uin).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result, err := store.readContestBestProjection(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if result.UIN != uin || result.Kind != kind || result.MapID != mapID {
		return nil, fmt.Errorf("personal contest record identity disagrees with index")
	}
	if _, valid := contests.HistoricalScoreKey(result); !valid {
		return nil, fmt.Errorf("personal contest record has no valid performance")
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	store.projectContestReplay(&result)
	return &result, nil
}
