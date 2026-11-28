package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"qqtang/internal/protocol/game"
)

var ErrCompetitiveBossBaseAllowanceChanged = errors.New("Boss base allowance changed; refresh the complete XP projection")

const (
	CompetitiveExperienceBucketOrdinary = "ordinary"
	CompetitiveExperienceBucketFeatured = "featured"
	// Non-featured Boss keeps the existing legacy ledger; no new SQL bucket.
	CompetitiveExperienceBucketBoss = "boss_legacy"
)

// CompetitiveExperienceAward is a trusted, server-generated policy snapshot
// for one competitive award. At fixes the Beijing calendar day for
// both preview and commit; Limit is the global final-XP budget for Bucket on
// that day, without any player identity, equipment, or population multiplier.
// A zero limit deliberately allows no XP. Nil snapshots on legacy settlement
// paths retain the legacy adventure/chat/task quota behavior, excluding XP
// already charged to the independent featured budget.
type CompetitiveExperienceAward struct {
	At             time.Time
	Bucket         string
	Limit          uint32
	Uncapped       bool // Explicit trusted exemption; zero Limit alone still denies XP.
	BossBaseEarned uint32
	BossBasePoints uint32
	BossBaseLimit  uint32
}

func (award CompetitiveExperienceAward) validate() error {
	if award.Uncapped && award.Bucket != CompetitiveExperienceBucketFeatured {
		return fmt.Errorf("only daily-mode non-Boss experience may be uncapped")
	}
	if award.At.IsZero() {
		return fmt.Errorf("competitive experience award requires a snapshot time")
	}
	if award.Bucket != CompetitiveExperienceBucketOrdinary && award.Bucket != CompetitiveExperienceBucketFeatured && award.Bucket != CompetitiveExperienceBucketBoss {
		return fmt.Errorf("unsupported competitive experience bucket %q", award.Bucket)
	}
	if award.Bucket != CompetitiveExperienceBucketBoss && (award.BossBaseEarned != 0 || award.BossBasePoints != 0 || award.BossBaseLimit != 0) {
		return fmt.Errorf("Boss base allowance requires a Boss award")
	}
	if award.BossBasePoints > 0 && (award.BossBaseLimit == 0 || uint64(award.BossBaseEarned)+uint64(award.BossBasePoints) > uint64(award.BossBaseLimit)) {
		return fmt.Errorf("Boss base allowance exceeds its frozen limit")
	}
	return nil
}

func ensureCompetitiveExperienceBuckets(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS player_competitive_experience_buckets (
		uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		day TEXT NOT NULL CHECK (length(day) = 10),
		bucket TEXT NOT NULL CHECK (bucket IN ('ordinary','featured')),
		points INTEGER NOT NULL DEFAULT 0 CHECK (typeof(points) = 'integer' AND points >= 0),
		PRIMARY KEY (uin, day, bucket)
	)`)
	if err != nil {
		return fmt.Errorf("create competitive experience buckets: %w", err)
	}
	return prepareCompetitiveExperienceMigrationTx(ctx, tx)
}

func competitiveExperienceBucketAllowanceTx(ctx context.Context, tx *sql.Tx, uin, requested uint32, award CompetitiveExperienceAward) (uint32, error) {
	if err := award.validate(); err != nil {
		return 0, err
	}
	if award.Bucket == CompetitiveExperienceBucketBoss {
		if award.Limit == 0 {
			return 0, nil
		}
		return competitiveExperienceAllowanceTx(ctx, tx, uin, requested, award.Limit, award.At)
	}
	// No new-bucket award may precede the atomic legacy cutover. In particular,
	// a missing marker must not make an empty bucket look like fresh allowance.
	var migrated bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_competitive_experience_migration WHERE id=1)`).Scan(&migrated); err != nil {
		return 0, fmt.Errorf("read competitive experience migration: %w", err)
	}
	if !migrated {
		return 0, ErrCompetitiveExperienceMigrationUnavailable
	}
	if err := award.validate(); err != nil {
		return 0, err
	}
	if award.Uncapped {
		return requested, nil
	}
	if requested == 0 || award.Limit == 0 {
		return 0, nil
	}
	if award.Bucket == CompetitiveExperienceBucketOrdinary {
		var held bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_competitive_experience_legacy_holds WHERE uin=? AND day=?)`,
			uin, award.At.In(rankingLocation).Format("2006-01-02")).Scan(&held); err != nil {
			return 0, fmt.Errorf("read legacy ordinary experience cutover hold: %w", err)
		}
		if held {
			return 0, nil
		}
	}
	var earned uint64
	err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT points FROM player_competitive_experience_buckets WHERE uin=? AND day=? AND bucket=?),0)`,
		uin, award.At.In(rankingLocation).Format("2006-01-02"), award.Bucket).Scan(&earned)
	if err != nil {
		return 0, fmt.Errorf("read competitive experience bucket UIN %d: %w", uin, err)
	}
	if earned >= uint64(award.Limit) {
		return 0, nil
	}
	return uint32(min(uint64(requested), uint64(award.Limit)-earned)), nil
}

// Called only after claiming the durable match event, in the same write
// transaction as the profile, inventory, ranking, and pet-growth updates.
func capCompetitiveExperienceBucketTx(ctx context.Context, tx *sql.Tx, uin uint32, profile game.PlayerProfile, award CompetitiveExperienceAward) (game.PlayerProfile, uint32, error) {
	var encoded string
	if err := tx.QueryRowContext(ctx, `SELECT profile_json FROM local_players WHERE uin=?`, uin).Scan(&encoded); err != nil {
		return game.PlayerProfile{}, 0, err
	}
	var current game.PlayerProfile
	if err := json.Unmarshal([]byte(encoded), &current); err != nil {
		return game.PlayerProfile{}, 0, err
	}
	if profile.GameInfo.Point < current.GameInfo.Point {
		return game.PlayerProfile{}, 0, fmt.Errorf("match reward cannot reduce competitive EXP")
	}
	allowed, err := competitiveExperienceBucketAllowanceTx(ctx, tx, uin, profile.GameInfo.Point-current.GameInfo.Point, award)
	if err != nil {
		return game.PlayerProfile{}, 0, err
	}
	info, change := game.ApplyCompetitiveExperience(current.GameInfo, allowed)
	profile.GameInfo.Point, profile.GameInfo.Degree = info.Point, info.Degree
	if award.Bucket == CompetitiveExperienceBucketBoss {
		if award.BossBasePoints > 0 {
			var earned uint64
			day := award.At.In(rankingLocation).Format("2006-01-02")
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT points FROM player_daily_points WHERE uin=? AND day=?),0)`, uin, day).Scan(&earned); err != nil {
				return game.PlayerProfile{}, 0, err
			}
			if earned != uint64(award.BossBaseEarned) {
				return game.PlayerProfile{}, 0, ErrCompetitiveBossBaseAllowanceChanged
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO player_daily_points(uin,day,points) VALUES(?,?,?) ON CONFLICT(uin,day) DO UPDATE SET points=points+excluded.points`, uin, day, award.BossBasePoints); err != nil {
				return game.PlayerProfile{}, 0, err
			}
		}
		return profile, change.AppliedPoints, nil
	}
	if change.AppliedPoints == 0 {
		return profile, change.AppliedPoints, nil
	}
	// Debit only XP that actually fits the profile's lifetime cap. Unlike the
	// legacy ranking counter, after the one-time ordinary-bucket carryover this
	// table cannot be affected by GM edits, chat, task rewards, non-featured
	// Boss rewards, or the other competitive bucket.
	if _, err = tx.ExecContext(ctx, `INSERT INTO player_competitive_experience_buckets(uin,day,bucket,points)
		VALUES(?,?,?,?) ON CONFLICT(uin,day,bucket) DO UPDATE SET points=points+excluded.points`,
		uin, award.At.In(rankingLocation).Format("2006-01-02"), award.Bucket, change.AppliedPoints); err != nil {
		return game.PlayerProfile{}, 0, fmt.Errorf("debit competitive experience bucket UIN %d: %w", uin, err)
	}
	return profile, change.AppliedPoints, nil
}

// PreviewCompetitiveExperienceAward consumes nothing and uses exactly the
// supplied award's day, bucket, and limit. Commit rechecks the remaining
// allowance atomically; its persisted profile delta remains authoritative.
func (store *PlayerStore) PreviewCompetitiveExperienceAward(ctx context.Context, uin, requested uint32, award CompetitiveExperienceAward) (uint32, error) {
	if store == nil || store.db == nil || uin == 0 {
		return 0, fmt.Errorf("competitive experience preview requires a player store and non-zero UIN")
	}
	if err := award.validate(); err != nil {
		return 0, err
	}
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
	allowed, err := competitiveExperienceBucketAllowanceTx(ctx, tx, uin, requested, award)
	if err != nil {
		return 0, err
	}
	_, change := game.ApplyCompetitiveExperience(profile.GameInfo, allowed)
	return change.AppliedPoints, nil
}

type competitiveExperienceCommit struct {
	money         map[uint32]MoneyAward
	credits       map[uint32]MoneyCredit
	moneyEventIDs map[uint32]uint32
	awards        map[uint32]CompetitiveExperienceAward
	revisions     map[uint32]uint64
	applied       map[uint32]uint32
}

// SaveCompetitiveMatchProfilesWithPetGrowth adds explicit non-Boss XP policy
// snapshots without changing the legacy public settlement signature. Entries
// without a snapshot retain the old quota path (for example Boss rewards).
// Expected revisions must come from LoadCompetitiveSettlementProfile before
// projection. Returned deltas are this transaction only, even if another
// service commits between this save and a later profile reload.
func (store *PlayerStore) SaveCompetitiveMatchProfilesWithPetGrowth(ctx context.Context, profiles map[uint32]game.PlayerProfile, growth map[uint32]PetGrowth, stageGameIDs map[uint32]uint32, runNonce string, awards map[uint32]CompetitiveExperienceAward, expectedRevisions map[uint32]uint64, baseRankings ...map[uint32]BaseRankingChange) (map[uint32]uint32, error) {
	if len(runNonce) != 32 {
		return nil, fmt.Errorf("match settlement requires a 128-bit process nonce")
	}
	applied := make(map[uint32]uint32, len(profiles))
	err := store.saveProfilesWithPetGrowth(ctx, profiles, growth, stageGameIDs, runNonce, nil, baseRankings, competitiveExperienceCommit{awards: awards, revisions: expectedRevisions, applied: applied})
	if err != nil {
		return nil, err
	}
	return applied, nil
}

// HasCompetitiveExperienceAllowance checks only the daily budget, without
// mistaking the lifetime level/point ceiling for a daily pickup cap.
func (store *PlayerStore) HasCompetitiveExperienceAllowance(ctx context.Context, uin uint32, award CompetitiveExperienceAward) (bool, error) {
	if store == nil || store.db == nil || uin == 0 {
		return false, fmt.Errorf("daily experience lookup requires store and UIN")
	}
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	allowed, err := competitiveExperienceBucketAllowanceTx(ctx, tx, uin, 1, award)
	return allowed > 0, err
}
