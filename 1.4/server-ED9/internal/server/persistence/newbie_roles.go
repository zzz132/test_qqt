package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"qqtang/internal/protocol/game"
)

// NewbiePointAward is the server-computed result of one valid adventure
// victory. Points are the number of actual newbies in the party, credited to
// one veteran. The row is staged before the profile settlement commits and is
// applied idempotently afterwards.
type NewbiePointAward struct {
	// RunNonce is the reward run that owns this potential award. It must never
	// be empty for a payable entitlement and is written by the same transaction
	// as the final adventure reward.
	RunNonce    string
	GameID      uint32
	UIN         uint32
	Points      uint32
	NewbieCount uint32
	WeekStart   string
	AwardedUnix int64
	AwardedNS   int64
}

type NewbieWeeklyResult struct {
	EvaluatedWeeks []string
	ClearedWeeks   []string
	ChangedUINs    []uint32
	GuardianUIN    uint32
	GuardianPoints uint32
	TieBreak       string
}

type NewbieLeaderboardEntry struct {
	UIN          uint32 `json:"uin"`
	Points       uint32 `json:"points"`
	Role         uint8  `json:"role"`
	RoleLabel    string `json:"role_label"`
	FirstReached int64  `json:"first_reached_unix"`
}

// normalizeNewbieRoles creates the durable weekly ledger. All timestamps are
// Beijing calendar values; SQLite stores the week as the Monday date and the
// award time as a Unix second.
func (store *PlayerStore) normalizeNewbieRoles(ctx context.Context) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS player_newbie_week_points (
		 uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 week_start TEXT NOT NULL CHECK(length(week_start)=10),
		 points INTEGER NOT NULL CHECK(points >= 0),
		 updated_unix INTEGER NOT NULL,
		 PRIMARY KEY(uin,week_start))`,
		`CREATE TABLE IF NOT EXISTS player_newbie_point_ledger (
		 seq INTEGER PRIMARY KEY AUTOINCREMENT,
		 run_nonce TEXT NOT NULL DEFAULT '',
		 game_id INTEGER NOT NULL,
		 uin INTEGER NOT NULL,
		 week_start TEXT NOT NULL,
		 points INTEGER NOT NULL CHECK(points > 0),
		 newbie_count INTEGER NOT NULL CHECK(newbie_count >= 0),
		 awarded_unix INTEGER NOT NULL,
		 awarded_ns INTEGER NOT NULL DEFAULT 0,
		 points_after INTEGER NOT NULL CHECK(points_after > 0),
		 UNIQUE(run_nonce,game_id,uin))`,
		`CREATE INDEX IF NOT EXISTS player_newbie_ledger_week
		 ON player_newbie_point_ledger(week_start,uin,awarded_unix)`,
		`CREATE TABLE IF NOT EXISTS player_newbie_roles (
		 uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
		 role INTEGER NOT NULL CHECK(role BETWEEN 0 AND 5),
		 week_start TEXT NOT NULL,
		 points INTEGER NOT NULL DEFAULT 0 CHECK(points >= 0),
		 revision INTEGER NOT NULL DEFAULT 1)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS player_newbie_one_guardian
		 ON player_newbie_roles(role) WHERE role=5`,
		`CREATE TABLE IF NOT EXISTS player_newbie_weekly_cycles (
		 week_start TEXT PRIMARY KEY CHECK(length(week_start)=10),
		 role_week_start TEXT NOT NULL CHECK(length(role_week_start)=10),
		 evaluated_unix INTEGER NOT NULL,
		 cleared_unix INTEGER NOT NULL DEFAULT 0,
		 guardian_uin INTEGER NOT NULL DEFAULT 0,
		 guardian_points INTEGER NOT NULL DEFAULT 0,
		 tie_break TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS player_newbie_award_staging (
		 run_nonce TEXT NOT NULL DEFAULT '',
		 game_id INTEGER NOT NULL,
		 uin INTEGER NOT NULL,
		 week_start TEXT NOT NULL,
		 points INTEGER NOT NULL CHECK(points > 0),
		 newbie_count INTEGER NOT NULL CHECK(newbie_count >= 0),
		 staged_unix INTEGER NOT NULL,
		 staged_ns INTEGER NOT NULL DEFAULT 0,
		 applied INTEGER NOT NULL DEFAULT 0,
		 committed INTEGER NOT NULL DEFAULT 0,
		 PRIMARY KEY(run_nonce,game_id,uin))`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	// Upgrade databases created by an earlier candidate. Legacy rows have no
	// reliable run identity and are retained unpayable (run_nonce='').
	if err := rebuildNewbieRunScope(ctx, tx); err != nil {
		return err
	}
	// Both timestamps are kept for display/audit; the nanosecond value is the
	// ordering authority.
	if err := ensureNewbieColumn(ctx, tx, "player_newbie_point_ledger", "awarded_ns", "awarded_ns INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := ensureNewbieColumn(ctx, tx, "player_newbie_award_staging", "staged_ns", "staged_ns INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	for _, statement := range []string{
		`UPDATE player_newbie_point_ledger SET awarded_ns=awarded_unix*1000000000 WHERE awarded_ns=0 AND awarded_unix>0`,
		`UPDATE player_newbie_award_staging SET staged_ns=staged_unix*1000000000 WHERE staged_ns=0 AND staged_unix>0`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func newbieColumnExists(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// rebuildNewbieRunScope upgrades the point ledger and staging tables to carry
// the reward run identity. The legacy UNIQUE(game_id,uin) swallowed a lawful
// second run that reused the in-memory game ID, and the old staging row had no
// committed authorization. Existing rows are copied with run_nonce='' and
// committed=0 so they stay visible for audit but can never pay automatically.
func rebuildNewbieRunScope(ctx context.Context, tx *sql.Tx) error {
	ledgerScoped, err := newbieColumnExists(ctx, tx, "player_newbie_point_ledger", "run_nonce")
	if err != nil {
		return err
	}
	ledgerNS, err := newbieColumnExists(ctx, tx, "player_newbie_point_ledger", "awarded_ns")
	if err != nil {
		return err
	}
	ledgerNSExpr := "awarded_unix*1000000000"
	if ledgerNS {
		ledgerNSExpr = "COALESCE(awarded_ns,awarded_unix*1000000000)"
	}
	if !ledgerScoped {
		for _, statement := range []string{
			`CREATE TABLE player_newbie_point_ledger_scope (
			 seq INTEGER PRIMARY KEY AUTOINCREMENT,
			 run_nonce TEXT NOT NULL DEFAULT '',
			 game_id INTEGER NOT NULL,
			 uin INTEGER NOT NULL,
			 week_start TEXT NOT NULL,
			 points INTEGER NOT NULL CHECK(points > 0),
			 newbie_count INTEGER NOT NULL CHECK(newbie_count >= 0),
			 awarded_unix INTEGER NOT NULL,
			 awarded_ns INTEGER NOT NULL DEFAULT 0,
			 points_after INTEGER NOT NULL CHECK(points_after > 0),
			 UNIQUE(run_nonce,game_id,uin))`,
			`INSERT INTO player_newbie_point_ledger_scope
			 (seq,run_nonce,game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after)
			 SELECT seq,'',game_id,uin,week_start,points,newbie_count,awarded_unix,
			        ` + ledgerNSExpr + `,points_after FROM player_newbie_point_ledger`,
			`DROP TABLE player_newbie_point_ledger`,
			`ALTER TABLE player_newbie_point_ledger_scope RENAME TO player_newbie_point_ledger`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	stagingScoped, err := newbieColumnExists(ctx, tx, "player_newbie_award_staging", "committed")
	if err != nil {
		return err
	}
	stagingNS, err := newbieColumnExists(ctx, tx, "player_newbie_award_staging", "staged_ns")
	if err != nil {
		return err
	}
	stagingNSExpr := "staged_unix*1000000000"
	if stagingNS {
		stagingNSExpr = "COALESCE(staged_ns,staged_unix*1000000000)"
	}
	if !stagingScoped {
		for _, statement := range []string{
			`CREATE TABLE player_newbie_award_staging_scope (
			 run_nonce TEXT NOT NULL DEFAULT '',
			 game_id INTEGER NOT NULL,
			 uin INTEGER NOT NULL,
			 week_start TEXT NOT NULL,
			 points INTEGER NOT NULL CHECK(points > 0),
			 newbie_count INTEGER NOT NULL CHECK(newbie_count >= 0),
			 staged_unix INTEGER NOT NULL,
			 staged_ns INTEGER NOT NULL DEFAULT 0,
			 applied INTEGER NOT NULL DEFAULT 0,
			 committed INTEGER NOT NULL DEFAULT 0,
			 PRIMARY KEY(run_nonce,game_id,uin))`,
			`INSERT INTO player_newbie_award_staging_scope
			 (run_nonce,game_id,uin,week_start,points,newbie_count,staged_unix,staged_ns,applied,committed)
			 SELECT '',game_id,uin,week_start,points,newbie_count,staged_unix,
			        ` + stagingNSExpr + `,applied,0 FROM player_newbie_award_staging`,
			`DROP TABLE player_newbie_award_staging`,
			`ALTER TABLE player_newbie_award_staging_scope RENAME TO player_newbie_award_staging`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
	}
	for _, statement := range []string{
		`CREATE INDEX IF NOT EXISTS player_newbie_ledger_week
		 ON player_newbie_point_ledger(week_start,uin,awarded_unix)`,
		`CREATE INDEX IF NOT EXISTS player_newbie_staging_pending
		 ON player_newbie_award_staging(committed,applied,run_nonce,game_id)`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func ensureNewbieColumn(ctx context.Context, tx *sql.Tx, table, column, definition string) error {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, kind string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		found = found || name == column
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = tx.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+definition)
	return err
}

func validateNewbieAward(award NewbiePointAward) error {
	if award.RunNonce == "" {
		return fmt.Errorf("newbie award requires the reward run identity")
	}
	if award.GameID == 0 || award.UIN == 0 || award.Points == 0 || award.NewbieCount == 0 {
		return fmt.Errorf("newbie award requires game, account, positive points and newbie count")
	}
	if award.AwardedUnix <= 0 {
		return fmt.Errorf("newbie award requires a positive award time")
	}
	if _, err := game.ParseNewbieWeekKey(award.WeekStart); err != nil {
		return err
	}
	return nil
}

// StageNewbiePointAwards persists the party snapshot before the profile
// transaction. These rows are deliberately unpayable (committed=0): only the
// final adventure transaction, using the same run nonce, may mark the exact
// entitlement committed. Re-staging is a no-op so a retry cannot duplicate it.
func (store *PlayerStore) StageNewbiePointAwards(ctx context.Context, awards []NewbiePointAward) error {
	if len(awards) == 0 {
		return nil
	}
	for index := range awards {
		if awards[index].AwardedNS <= 0 {
			awards[index].AwardedNS = awards[index].AwardedUnix * 1_000_000_000
		}
		if err := validateNewbieAward(awards[index]); err != nil {
			return err
		}
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, award := range awards {
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_award_staging
			(run_nonce,game_id,uin,week_start,points,newbie_count,staged_unix,staged_ns,applied,committed)
			VALUES(?,?,?,?,?,?,?,?,0,0) ON CONFLICT(run_nonce,game_id,uin) DO NOTHING`,
			award.RunNonce, award.GameID, award.UIN, award.WeekStart, award.Points, award.NewbieCount, award.AwardedUnix, award.AwardedNS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// commitNewbieAwardEntitlementsTx turns the exact server-computed staging rows
// into payable entitlements inside the same SQL transaction as the profiles and
// final adventure ledger. If that transaction rolls back, the committed flag
// and every reward row roll back together. The UIN must be one of the profiles
// actually being settled, and the run nonce must be this transaction's nonce.
func commitNewbieAwardEntitlementsTx(ctx context.Context, tx *sql.Tx, runNonce string, awards []NewbiePointAward, profiles map[uint32]game.PlayerProfile, adventureRewards []AdventureReward) error {
	if len(awards) == 0 {
		return nil
	}
	if runNonce == "" {
		return fmt.Errorf("newbie entitlement requires the current reward run")
	}
	for _, award := range awards {
		if award.RunNonce != runNonce {
			return fmt.Errorf("newbie entitlement run %q does not match settlement run", award.RunNonce)
		}
		if _, ok := profiles[award.UIN]; !ok {
			return fmt.Errorf("newbie entitlement account %d is not part of the settled batch", award.UIN)
		}
		if award.AwardedNS <= 0 {
			award.AwardedNS = award.AwardedUnix * 1_000_000_000
		}
		if err := validateNewbieAward(award); err != nil {
			return err
		}
		finalReward := false
		for _, reward := range adventureRewards {
			if reward.GameID == award.GameID && reward.UIN == award.UIN && reward.Final && reward.Ready {
				finalReward = true
				break
			}
		}
		if !finalReward {
			return fmt.Errorf("newbie entitlement account %d has no final adventure reward in this batch", award.UIN)
		}
		var finalized, voided int
		if err := tx.QueryRowContext(ctx, `SELECT finalized,voided FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?`, runNonce, award.GameID, award.UIN).Scan(&finalized, &voided); err != nil {
			return fmt.Errorf("newbie entitlement final ledger check: %w", err)
		}
		if finalized != 1 || voided != 0 {
			return fmt.Errorf("newbie entitlement requires a finalized, unvoided reward for UIN %d", award.UIN)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_award_staging
			(run_nonce,game_id,uin,week_start,points,newbie_count,staged_unix,staged_ns,applied,committed)
			VALUES(?,?,?,?,?,?,?,?,0,1) ON CONFLICT(run_nonce,game_id,uin) DO UPDATE SET
			week_start=excluded.week_start,points=excluded.points,newbie_count=excluded.newbie_count,
			staged_unix=excluded.staged_unix,staged_ns=excluded.staged_ns,committed=1`,
			award.RunNonce, award.GameID, award.UIN, award.WeekStart, award.Points, award.NewbieCount, award.AwardedUnix, award.AwardedNS); err != nil {
			return err
		}
	}
	return nil
}

// applyPendingNewbieAwardsTx credits every entitlement that was committed by
// its exact final adventure transaction. A staging row alone (committed=0) and
// another run's finalized ledger are never evidence. The ledger row includes
// the same run nonce, so one UIN can legitimately win twice in the same numeric
// game ID across two runs.
func applyPendingNewbieAwardsTx(ctx context.Context, tx *sql.Tx, runNonce string, gameID uint32) (int, error) {
	query := `SELECT s.run_nonce,s.game_id,s.uin,s.week_start,s.points,s.newbie_count,s.staged_unix,s.staged_ns
		FROM player_newbie_award_staging s
		WHERE s.committed=1 AND s.applied=0`
	args := []any{}
	if runNonce != "" {
		query += ` AND s.run_nonce=?`
		args = append(args, runNonce)
	}
	if gameID != 0 {
		query += ` AND s.game_id=?`
		args = append(args, gameID)
	}
	query += ` ORDER BY s.staged_ns,s.game_id,s.uin`
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	var awards []NewbiePointAward
	for rows.Next() {
		var award NewbiePointAward
		if err := rows.Scan(&award.RunNonce, &award.GameID, &award.UIN, &award.WeekStart, &award.Points, &award.NewbieCount, &award.AwardedUnix, &award.AwardedNS); err != nil {
			rows.Close()
			return 0, err
		}
		awards = append(awards, award)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	applied := 0
	for _, award := range awards {
		// A week that already has an evaluation cycle is frozen. A late
		// settlement must not silently change an appointment that is already
		// in force, and it must not be deleted by the 00:01 clear. Leave the
		// staged row pending for administrative review instead.
		var evaluated int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_newbie_weekly_cycles WHERE week_start=?`, award.WeekStart).Scan(&evaluated); err != nil {
			return applied, err
		}
		if evaluated != 0 {
			continue
		}
		var current uint32
		err := tx.QueryRowContext(ctx, `SELECT points FROM player_newbie_week_points WHERE uin=? AND week_start=?`, award.UIN, award.WeekStart).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return applied, err
		}
		after := current + award.Points
		result, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_point_ledger
			(run_nonce,game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(run_nonce,game_id,uin) DO NOTHING`,
			award.RunNonce, award.GameID, award.UIN, award.WeekStart, award.Points, award.NewbieCount, award.AwardedUnix, award.AwardedNS, after)
		if err != nil {
			return applied, err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return applied, err
		}
		if count != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix)
				VALUES(?,?,?,?) ON CONFLICT(uin,week_start) DO UPDATE SET
				points=player_newbie_week_points.points+excluded.points,updated_unix=excluded.updated_unix`,
				award.UIN, award.WeekStart, award.Points, award.AwardedUnix); err != nil {
				return applied, err
			}
			applied++
		}
		if _, err := tx.ExecContext(ctx, `UPDATE player_newbie_award_staging SET applied=1 WHERE run_nonce=? AND game_id=? AND uin=?`, award.RunNonce, award.GameID, award.UIN); err != nil {
			return applied, err
		}
	}
	return applied, nil
}

// ApplyStagedNewbiePointAwards is the public recovery boundary. A non-empty
// runNonce limits the repair to that exact run; gameID zero applies every
// committed pending entitlement. The name is retained for existing callers.
func (store *PlayerStore) ApplyStagedNewbiePointAwards(ctx context.Context, runNonce string, gameID uint32) (int, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	applied, err := applyPendingNewbieAwardsTx(ctx, tx, runNonce, gameID)
	if err != nil {
		return applied, err
	}
	if err := tx.Commit(); err != nil {
		return applied, err
	}
	return applied, nil
}

// EvaluateNewbieWeeks closes every completed Beijing week exactly once and
// installs the resulting appointments for the following week. It is safe to
// call at any minute: missed Mondays are replayed in order, and a cycle row is
// inserted before any role is changed, so a second process/restart cannot
// duplicate an appointment.
func (store *PlayerStore) EvaluateNewbieWeeks(ctx context.Context, at time.Time) (NewbieWeeklyResult, error) {
	var result NewbieWeeklyResult
	current := game.NewbieWeekStart(at)
	due := current.AddDate(0, 0, -7)
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var latest sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT MAX(week_start) FROM player_newbie_weekly_cycles`).Scan(&latest); err != nil {
		return result, err
	}
	start := due
	if latest.Valid {
		parsed, err := game.ParseNewbieWeekKey(latest.String)
		if err != nil {
			return result, err
		}
		start = parsed.AddDate(0, 0, 7)
	} else {
		var earliest sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT MIN(week_start) FROM player_newbie_week_points`).Scan(&earliest); err != nil {
			return result, err
		}
		if earliest.Valid {
			parsed, err := game.ParseNewbieWeekKey(earliest.String)
			if err != nil {
				return result, err
			}
			start = parsed
		}
	}
	if start.After(due) {
		return result, nil
	}
	changed := make(map[uint32]struct{})
	for week := start; !week.After(due); week = week.AddDate(0, 0, 7) {
		weekKey := game.NewbieWeekKey(week)
		roleWeekKey := game.NewbieWeekKey(week.AddDate(0, 0, 7))
		// If a settlement for this week is still staged, wait for its reward
		// ledger to finalize before evaluating. The next minute retries, so a
		// stable week cannot silently omit a committed award.
		var pending int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_newbie_award_staging WHERE week_start=? AND committed=1 AND applied=0`, weekKey).Scan(&pending); err != nil {
			return result, err
		}
		if pending != 0 {
			break
		}
		// Claim this week first. A concurrent evaluator sees zero rows and
		// performs no role updates.
		claim, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_weekly_cycles
			(week_start,role_week_start,evaluated_unix,cleared_unix,guardian_uin,guardian_points,tie_break)
			VALUES(?,?,?,0,0,0,'') ON CONFLICT(week_start) DO NOTHING`, weekKey, roleWeekKey, at.Unix())
		if err != nil {
			return result, err
		}
		count, err := claim.RowsAffected()
		if err != nil {
			return result, err
		}
		if count == 0 {
			continue
		}
		guardian, guardianPoints, tieBreak, weekChanged, err := evaluateNewbieWeekTx(ctx, tx, week, roleWeekKey)
		if err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE player_newbie_weekly_cycles
			SET guardian_uin=?,guardian_points=?,tie_break=? WHERE week_start=?`,
			guardian, guardianPoints, tieBreak, weekKey); err != nil {
			return result, err
		}
		for _, uin := range weekChanged {
			changed[uin] = struct{}{}
		}
		result.EvaluatedWeeks = append(result.EvaluatedWeeks, weekKey)
		result.GuardianUIN, result.GuardianPoints, result.TieBreak = guardian, guardianPoints, tieBreak
	}
	for uin := range changed {
		result.ChangedUINs = append(result.ChangedUINs, uin)
	}
	sort.Slice(result.ChangedUINs, func(i, j int) bool { return result.ChangedUINs[i] < result.ChangedUINs[j] })
	return result, tx.Commit()
}

func evaluateNewbieWeekTx(ctx context.Context, tx *sql.Tx, week time.Time, roleWeekKey string) (uint32, uint32, string, []uint32, error) {
	weekKey := game.NewbieWeekKey(week)
	rows, err := tx.QueryContext(ctx, `SELECT uin,points FROM player_newbie_week_points
		WHERE week_start=? AND points>0 ORDER BY uin`, weekKey)
	if err != nil {
		return 0, 0, "", nil, err
	}
	type entry struct {
		uin, points uint32
	}
	var entries []entry
	var highest uint32
	for rows.Next() {
		var item entry
		if err := rows.Scan(&item.uin, &item.points); err != nil {
			rows.Close()
			return 0, 0, "", nil, err
		}
		entries = append(entries, item)
		if item.points > highest {
			highest = item.points
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, "", nil, err
	}
	rows.Close()
	guardian, guardianPoints, tieBreak := uint32(0), uint32(0), ""
	if highest != 0 {
		type candidate struct {
			uin    uint32
			points uint32
			first  int64
			seq    int64
		}
		var candidates []candidate
		for _, item := range entries {
			if item.points != highest {
				continue
			}
			var first sql.NullInt64
			var seq sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT awarded_ns,seq FROM player_newbie_point_ledger
				WHERE uin=? AND week_start=? AND points_after>=?
				ORDER BY awarded_ns ASC,seq ASC LIMIT 1`, item.uin, weekKey, highest).Scan(&first, &seq); err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					return 0, 0, "", nil, err
				}
			}
			firstNS := int64(1 << 62)
			firstSeq := int64(1 << 62)
			if first.Valid {
				firstNS = first.Int64
			}
			if seq.Valid {
				firstSeq = seq.Int64
			}
			candidates = append(candidates, candidate{uin: item.uin, points: item.points, first: firstNS, seq: firstSeq})
		}
		sort.Slice(candidates, func(i, j int) bool {
			return game.NewbieGuardianTieBreakLess(candidates[i].first, candidates[j].first, candidates[i].seq, candidates[j].seq, candidates[i].uin, candidates[j].uin)
		})
		if len(candidates) != 0 {
			guardian, guardianPoints = candidates[0].uin, candidates[0].points
			tieBreak = fmt.Sprintf("earliest_awarded_ns_then_persistence_seq_then_lowest_uin; winner=%d; ns=%d; seq=%d; top=%d",
				guardian, candidates[0].first, candidates[0].seq, highest)
		}
	}
	// Every role from this week or older is re-evaluated. The update is the
	// demotion path: a player with no points this week loses the appointment.
	oldRows, err := tx.QueryContext(ctx, `SELECT uin FROM player_newbie_roles WHERE week_start<=?`, weekKey)
	if err != nil {
		return 0, 0, "", nil, err
	}
	var changed []uint32
	for oldRows.Next() {
		var uin uint32
		if err := oldRows.Scan(&uin); err != nil {
			oldRows.Close()
			return 0, 0, "", nil, err
		}
		changed = append(changed, uin)
	}
	if err := oldRows.Err(); err != nil {
		oldRows.Close()
		return 0, 0, "", nil, err
	}
	oldRows.Close()
	if _, err := tx.ExecContext(ctx, `UPDATE player_newbie_roles SET role=0,points=0,week_start=?,revision=revision+1 WHERE week_start<=?`, roleWeekKey, weekKey); err != nil {
		return 0, 0, "", nil, err
	}
	seen := make(map[uint32]struct{}, len(changed))
	for _, uin := range changed {
		seen[uin] = struct{}{}
	}
	for _, item := range entries {
		role := game.NewbieRoleForPoints(item.points)
		if item.uin == guardian {
			role = game.NewbieRoleGuardian
		}
		if role == game.NewbieRoleNone {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision)
			VALUES(?,?,?,?,1) ON CONFLICT(uin) DO UPDATE SET
			role=excluded.role,week_start=excluded.week_start,points=excluded.points,
			revision=player_newbie_roles.revision+1`, item.uin, role, roleWeekKey, item.points); err != nil {
			return 0, 0, "", nil, err
		}
		if _, exists := seen[item.uin]; !exists {
			changed = append(changed, item.uin)
			seen[item.uin] = struct{}{}
		}
	}
	return guardian, guardianPoints, tieBreak, changed, nil
}

// ClearSettledNewbieWeeks removes the points of evaluated weeks once Beijing
// Monday 00:01 has passed. The ledger and role rows remain as audit evidence.
func (store *PlayerStore) ClearSettledNewbieWeeks(ctx context.Context, at time.Time) (NewbieWeeklyResult, error) {
	var result NewbieWeeklyResult
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	// Repair any staged award whose settlement committed before clearing.
	if _, err := applyPendingNewbieAwardsTx(ctx, tx, "", 0); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT week_start,role_week_start FROM player_newbie_weekly_cycles WHERE cleared_unix=0`)
	if err != nil {
		return result, err
	}
	type cycle struct{ week, roleWeek string }
	var cycles []cycle
	for rows.Next() {
		var item cycle
		if err := rows.Scan(&item.week, &item.roleWeek); err != nil {
			rows.Close()
			return result, err
		}
		cycles = append(cycles, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()
	for _, item := range cycles {
		roleWeek, err := game.ParseNewbieWeekKey(item.roleWeek)
		if err != nil {
			return result, err
		}
		if at.Before(roleWeek.Add(time.Minute)) {
			continue
		}
		// Never discard a week while a committed settlement is still waiting
		// for its reward ledger to become finalized. The next minute retries.
		var pending int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM player_newbie_award_staging WHERE week_start=? AND committed=1 AND applied=0`, item.week).Scan(&pending); err != nil {
			return result, err
		}
		if pending != 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM player_newbie_week_points WHERE week_start=?`, item.week); err != nil {
			return result, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE player_newbie_weekly_cycles SET cleared_unix=? WHERE week_start=?`, at.Unix(), item.week); err != nil {
			return result, err
		}
		result.ClearedWeeks = append(result.ClearedWeeks, item.week)
	}
	return result, tx.Commit()
}

type NewbieRoleRecord struct {
	UIN       uint32 `json:"uin"`
	Role      uint8  `json:"role"`
	RoleLabel string `json:"role_label"`
	Points    uint32 `json:"points"`
	WeekStart string `json:"week_start"`
	Revision  uint64 `json:"revision"`
}

// NewbieRoles lists every durable appointment for the read-only GM view.
func (store *PlayerStore) NewbieRoles(ctx context.Context) ([]NewbieRoleRecord, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT uin,role,points,week_start,revision FROM player_newbie_roles ORDER BY uin`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []NewbieRoleRecord
	for rows.Next() {
		var record NewbieRoleRecord
		if err := rows.Scan(&record.UIN, &record.Role, &record.Points, &record.WeekStart, &record.Revision); err != nil {
			return nil, err
		}
		record.RoleLabel = game.NewbieRole(record.Role).Label()
		result = append(result, record)
	}
	return result, rows.Err()
}

// NewbieRole returns the current durable appointment for one account.
func (store *PlayerStore) NewbieRole(ctx context.Context, uin uint32) (game.NewbieRole, uint32, string, uint64, error) {
	if uin == 0 {
		return game.NewbieRoleNone, 0, "", 0, fmt.Errorf("newbie role requires a UIN")
	}
	var role uint8
	var points uint32
	var week string
	var revision uint64
	err := store.db.QueryRowContext(ctx, `SELECT role,points,week_start,revision FROM player_newbie_roles WHERE uin=?`, uin).
		Scan(&role, &points, &week, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return game.NewbieRoleNone, 0, "", 0, nil
	}
	if err != nil {
		return game.NewbieRoleNone, 0, "", 0, err
	}
	return game.NewbieRole(role), points, week, revision, nil
}

// NewbieWeekPoints returns one account's current-week points.
func (store *PlayerStore) NewbieWeekPoints(ctx context.Context, uin uint32, weekStart string) (uint32, error) {
	if uin == 0 {
		return 0, fmt.Errorf("newbie week points require a UIN")
	}
	if _, err := game.ParseNewbieWeekKey(weekStart); err != nil {
		return 0, err
	}
	var points uint32
	err := store.db.QueryRowContext(ctx, `SELECT points FROM player_newbie_week_points WHERE uin=? AND week_start=?`, uin, weekStart).Scan(&points)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return points, err
}

// NewbieLeaderboard returns the current week's ranking, highest first. The
// role column is the appointment that applies to the same week.
func (store *PlayerStore) NewbieLeaderboard(ctx context.Context, weekStart string, limit int) ([]NewbieLeaderboardEntry, error) {
	if _, err := game.ParseNewbieWeekKey(weekStart); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := store.db.QueryContext(ctx, `SELECT p.uin,p.points,COALESCE(r.role,0),
		COALESCE((SELECT MIN(l.awarded_unix) FROM player_newbie_point_ledger l
		 WHERE l.uin=p.uin AND l.week_start=p.week_start AND l.points_after>=p.points),0)
		FROM player_newbie_week_points p LEFT JOIN player_newbie_roles r ON r.uin=p.uin
		WHERE p.week_start=? AND p.points>0 ORDER BY p.points DESC,p.uin ASC LIMIT ?`, weekStart, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []NewbieLeaderboardEntry
	for rows.Next() {
		var entry NewbieLeaderboardEntry
		if err := rows.Scan(&entry.UIN, &entry.Points, &entry.Role, &entry.FirstReached); err != nil {
			return nil, err
		}
		entry.RoleLabel = game.NewbieRole(entry.Role).Label()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// newbieAwardsFromGrowth returns the single prepared entitlement set carried by
// the settlement scope. Duplicate conflicting accounts abort the transaction in
// commitNewbieAwardEntitlementsTx.
func newbieAwardsFromGrowth(growth map[uint32]PetGrowth) []NewbiePointAward {
	var awards []NewbiePointAward
	for _, entry := range growth {
		if entry.NewbieAward != nil {
			awards = append(awards, *entry.NewbieAward)
		}
	}
	return awards
}
