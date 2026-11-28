package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrCompetitiveExperienceMigrationUnavailable is fail-closed: the shared
// final-XP history could not establish a reliable new-bucket starting point.
// Current balances and player_daily_points reservations cannot substitute.
var ErrCompetitiveExperienceMigrationUnavailable = errors.New("competitive experience migration requires reliable legacy final-XP history")

// Called before ranking normalization creates its tables/triggers. The no-op
// UPDATE reserves SQLite's writer before inspecting any cutover state, even
// when the marker table is empty. Other store instances therefore observe the
// whole migration or none of it; they cannot commit an award during the copy.
func prepareCompetitiveExperienceMigrationTx(ctx context.Context, tx *sql.Tx) error {
	// Never-tracked legacy databases must remain loadable. Reserve ordinary
	// allowance only for their cutover day, without inventing earned history.
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS player_competitive_experience_legacy_holds (
		uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
		day TEXT NOT NULL CHECK (length(day) IN (0,10))
	)`); err != nil {
		return fmt.Errorf("create legacy experience cutover holds: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS player_competitive_experience_migration (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		day TEXT NOT NULL CHECK (length(day) = 10),
		migrated_utc TEXT NOT NULL,
		source TEXT NOT NULL CHECK (source = 'player_daily_increases.points')
	)`); err != nil {
		return fmt.Errorf("create competitive experience migration marker: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE player_competitive_experience_migration SET day=day WHERE id=1`); err != nil {
		return fmt.Errorf("reserve competitive experience migration: %w", err)
	}
	var migrated bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_competitive_experience_migration WHERE id=1)`).Scan(&migrated); err != nil {
		return err
	}
	if migrated {
		return nil
	}
	// An unmarked prerelease bucket database has no trustworthy cutover time.
	// Never combine its awards with a shared total that may already include
	// those same awards. Released legacy databases do not contain this table.
	var used bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_competitive_experience_buckets)`).Scan(&used); err != nil {
		return err
	}
	if used {
		return fmt.Errorf("unmarked competitive buckets already contain rows: %w", ErrCompetitiveExperienceMigrationUnavailable)
	}
	var players bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM local_players)`).Scan(&players); err != nil {
		return err
	}
	if !players {
		return nil
	}
	var sources int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE
		(type='table' AND name IN ('player_daily_increases','player_ranking_history')) OR
		(type='trigger' AND name='player_ranking_committed_increase')`).Scan(&sources); err != nil {
		return err
	}
	if sources != 3 {
		if sources == 0 {
			_, err := tx.ExecContext(ctx, `INSERT INTO player_competitive_experience_legacy_holds(uin,day)
			 SELECT uin,'' FROM local_players WHERE true ON CONFLICT(uin) DO NOTHING`)
			return err
		}
		return fmt.Errorf("existing accounts lack player_daily_increases, ranking coverage, or its committed-increase trigger: %w", ErrCompetitiveExperienceMigrationUnavailable)
	}
	var coverage bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_ranking_history WHERE id=1)`).Scan(&coverage); err != nil {
		return fmt.Errorf("read existing ranking coverage: %w: %v", ErrCompetitiveExperienceMigrationUnavailable, err)
	}
	if !coverage {
		return fmt.Errorf("existing accounts lack a ranking coverage record: %w", ErrCompetitiveExperienceMigrationUnavailable)
	}
	return nil
}

// Run after ranking normalization, in the SAME reserved write transaction.
// Only the Beijing day at this cutover is inherited, without clamping the
// old amount to any new cap. Boss/chat/task/GM portions cannot be separated,
// so they conservatively consume ordinary allowance on this one day only.
// Featured starts empty. Profiles and every legacy ledger remain untouched.
func migrateLegacyCompetitiveExperienceTx(ctx context.Context, tx *sql.Tx, at time.Time) error {
	if at.IsZero() {
		return fmt.Errorf("competitive experience migration requires a cutover time")
	}
	var migrated bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_competitive_experience_migration WHERE id=1)`).Scan(&migrated); err != nil {
		return err
	}
	if migrated {
		return nil
	}
	local := at.In(rankingLocation)
	day := local.Format("2006-01-02")
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, rankingLocation)
	var players bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM local_players)`).Scan(&players); err != nil {
		return err
	}
	if players {
		var startedText, timezone string
		if err := tx.QueryRowContext(ctx, `SELECT started_utc,timezone FROM player_ranking_history WHERE id=1`).Scan(&startedText, &timezone); err != nil {
			return fmt.Errorf("read legacy final-XP coverage: %w: %v", ErrCompetitiveExperienceMigrationUnavailable, err)
		}
		started, err := time.Parse(time.RFC3339Nano, startedText)
		if err != nil || timezone != RankingTimezone || started.After(at) {
			return fmt.Errorf("invalid legacy final-XP coverage: %w", ErrCompetitiveExperienceMigrationUnavailable)
		}
		if started.After(dayStart) {
			// A newly created legacy database is still complete for accounts
			// created after tracking began. Earlier accounts have a partial day;
			// do not guess their missing earnings from balances/reservations.
			if err := checkLegacyExperienceAccountCoverageTx(ctx, tx, started); err != nil {
				return err
			}
		}
	}
	var invalid bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_daily_increases AS d
		JOIN local_players AS p ON p.uin=d.uin
		WHERE d.day=? AND (typeof(d.points)<>'integer' OR d.points<0))`, day).Scan(&invalid); err != nil {
		return fmt.Errorf("read legacy final-XP values: %w: %v", ErrCompetitiveExperienceMigrationUnavailable, err)
	}
	if invalid {
		return fmt.Errorf("non-integer or negative legacy final-XP total on %s: %w", day, ErrCompetitiveExperienceMigrationUnavailable)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_competitive_experience_buckets(uin,day,bucket,points)
		SELECT d.uin,d.day,'ordinary',d.points FROM player_daily_increases AS d
		JOIN local_players AS p ON p.uin=d.uin WHERE d.day=? AND d.points>0`, day); err != nil {
		return fmt.Errorf("carry legacy final-XP into ordinary bucket: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE player_competitive_experience_legacy_holds SET day=? WHERE day=''`, day); err != nil {
		return fmt.Errorf("freeze legacy experience cutover holds: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO player_competitive_experience_migration(id,day,migrated_utc,source)
		VALUES(1,?,?,'player_daily_increases.points')`, day, at.UTC().Format(time.RFC3339Nano)); err != nil {
		return fmt.Errorf("record competitive experience cutover: %w", err)
	}
	return nil
}

func checkLegacyExperienceAccountCoverageTx(ctx context.Context, tx *sql.Tx, started time.Time) error {
	rows, err := tx.QueryContext(ctx, `SELECT uin,created_utc FROM local_players
	 WHERE uin NOT IN (SELECT uin FROM player_competitive_experience_legacy_holds WHERE day='')`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uin uint32
		var createdText string
		if err := rows.Scan(&uin, &createdText); err != nil {
			return err
		}
		created, err := time.Parse(time.RFC3339Nano, createdText)
		if err != nil || created.Before(started) {
			return fmt.Errorf("partial Beijing-day final-XP history for UIN %d: %w", uin, ErrCompetitiveExperienceMigrationUnavailable)
		}
	}
	return rows.Err()
}
