package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

type competitiveDailyExperiencePolicy struct {
	limit func() uint32
}

// SetCompetitiveDailyExperienceLimit binds the shared live GM settings once.
// A nil provider leaves offline stores/maintenance operations unrestricted.
func (store *PlayerStore) SetCompetitiveDailyExperienceLimit(provider func() uint32) {
	if provider == nil {
		store.dailyExperiencePolicy.Store(nil)
		return
	}
	store.dailyExperiencePolicy.Store(&competitiveDailyExperiencePolicy{limit: provider})
}

func (store *PlayerStore) CompetitiveDailyExperienceLimit() uint32 {
	if store == nil {
		return 0
	}
	if policy := store.dailyExperiencePolicy.Load(); policy != nil {
		return policy.limit()
	}
	return 0
}

// Count committed positive EXP increases after all bonuses on the existing
// UTC+8 ranking day, excluding the independent featured-mode budget. Failed
// transactions and replays consume no allowance.
func competitiveExperienceAllowanceTx(ctx context.Context, tx *sql.Tx, uin, requested, limit uint32, at time.Time) (uint32, error) {
	if requested == 0 || limit == 0 {
		return requested, nil
	}
	var earned, featured uint64
	day := at.In(rankingLocation).Format("2006-01-02")
	err := tx.QueryRowContext(ctx, `SELECT
		COALESCE((SELECT points FROM player_daily_increases WHERE uin=? AND day=?),0),
		COALESCE((SELECT points FROM player_competitive_experience_buckets WHERE uin=? AND day=? AND bucket=?),0)`,
		uin, day, uin, day, CompetitiveExperienceBucketFeatured).Scan(&earned, &featured)
	if err != nil {
		return 0, fmt.Errorf("read actual daily EXP UIN %d: %w", uin, err)
	}
	earned -= min(earned, featured)
	if earned >= uint64(limit) {
		return 0, nil
	}
	return uint32(min(uint64(requested), uint64(limit)-earned)), nil
}

func capCompetitiveRewardProfileTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, limit uint32, at time.Time) (game.PlayerProfile, error) {
	var encoded string
	if err := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&encoded); err != nil {
		return game.PlayerProfile{}, err
	}
	var current game.PlayerProfile
	if err := json.Unmarshal([]byte(encoded), &current); err != nil {
		return game.PlayerProfile{}, err
	}
	if profile.GameInfo.Point < current.GameInfo.Point {
		return game.PlayerProfile{}, fmt.Errorf("match reward cannot reduce competitive EXP")
	}
	requested := profile.GameInfo.Point - current.GameInfo.Point
	if requested == 0 {
		// In particular, adventure has no competitive EXP change to limit.
		return profile, nil
	}
	allowed, err := competitiveExperienceAllowanceTx(ctx, tx, uin, requested, limit, at)
	if err != nil {
		return game.PlayerProfile{}, err
	}
	info, _ := game.ApplyCompetitiveExperience(current.GameInfo, allowed)
	profile.GameInfo.Point, profile.GameInfo.Degree = info.Point, info.Degree
	return profile, nil
}

// PreviewCompetitiveExperience consumes nothing. Commit rechecks atomically;
// its actual delta is authoritative if another award or live settings change
// alters the remaining quota before persistence.
func (store *PlayerStore) PreviewCompetitiveExperience(ctx context.Context, uin, requested uint32, at time.Time) (uint32, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var encoded string
	if err = tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&encoded); err != nil {
		return 0, err
	}
	var profile game.PlayerProfile
	if err = json.Unmarshal([]byte(encoded), &profile); err != nil {
		return 0, err
	}
	allowed, err := competitiveExperienceAllowanceTx(ctx, tx, uin, requested, store.CompetitiveDailyExperienceLimit(), at)
	if err != nil {
		return 0, err
	}
	_, change := game.ApplyCompetitiveExperience(profile.GameInfo, allowed)
	return change.AppliedPoints, nil
}
