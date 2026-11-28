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

const staffRoleMask = uint32(game.IdentityStaffMask | game.IdentityStreamer | game.IdentityAntiCheatCaptain)

var staffCalendar = time.FixedZone("Asia/Shanghai", 8*60*60)

// Canonical titles survive stale full-profile saves. The partial unique index
// enforces the captain singleton across transactions and server processes.
func (store *PlayerStore) normalizeStaffPolicies(ctx context.Context) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS player_staff_roles (
		 uin INTEGER PRIMARY KEY REFERENCES local_players(uin) ON DELETE CASCADE,
		 identity INTEGER NOT NULL, streamer_month TEXT NOT NULL DEFAULT '', captain_week TEXT NOT NULL DEFAULT '',
		 revision INTEGER NOT NULL DEFAULT 1,
		 salary_total INTEGER NOT NULL DEFAULT 0 CHECK(salary_total >= 0))`,
		`CREATE TABLE IF NOT EXISTS player_staff_salary_days (
		 uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
		 day TEXT NOT NULL CHECK(length(day)=10), paid INTEGER NOT NULL CHECK(paid >= 0),
		 PRIMARY KEY(uin,day))`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := ensureNewbieColumn(ctx, tx, "player_staff_roles", "captain_week", "captain_week TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT uin, profile_json FROM local_players
	 WHERE (COALESCE(json_extract(profile_json,'$.identity'),0) & ?) != 0
	 AND NOT EXISTS(SELECT 1 FROM player_staff_roles r WHERE r.uin=local_players.uin) ORDER BY uin`, staffRoleMask)
	if err != nil {
		return err
	}
	type seed struct {
		uin     uint32
		profile game.PlayerProfile
	}
	var seeds []seed
	for rows.Next() {
		var entry seed
		var encoded string
		if err := rows.Scan(&entry.uin, &encoded); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal([]byte(encoded), &entry.profile); err != nil {
			rows.Close()
			return err
		}
		seeds = append(seeds, entry)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	now := time.Now()
	for _, entry := range seeds {
		identity := game.IdentityWithStaffPerks(game.StripNewbieIdentityBits(entry.profile.Identity))
		if identity&uint32(game.IdentityAntiCheatCaptain) != 0 {
			var occupied bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM player_staff_roles WHERE (identity & ?) != 0)`, uint32(game.IdentityAntiCheatCaptain)).Scan(&occupied); err != nil {
				return err
			}
			if occupied {
				identity &^= uint32(game.IdentityAntiCheatCaptain)
			}
		}
		month := ""
		if identity&uint32(game.IdentityStreamer) != 0 {
			month = now.In(staffCalendar).Format("2006-01")
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_staff_roles(uin,identity,streamer_month,captain_week,salary_total) VALUES(?,?,?,?,?)`, entry.uin, identity, month, staffCaptainWeek(identity, now), entry.profile.StaffSalaryTotal); err != nil {
			return err
		}
		entry.profile.Identity = identity
		if err := writeProfileRecordTx(ctx, tx, entry.uin, entry.profile); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS player_staff_one_captain
	 ON player_staff_roles((identity & 1048576)) WHERE (identity & 1048576) != 0`); err != nil {
		return err
	}
	// A captain granted before this column existed starts a full term in the
	// deployment week and expires at the following Beijing Monday. Re-running
	// this is a no-op: stamped rows keep their original week.
	if _, err := tx.ExecContext(ctx, `UPDATE player_staff_roles SET captain_week=? WHERE (identity & 1048576) != 0 AND captain_week=''`, staffWeekKey(now)); err != nil {
		return err
	}
	return tx.Commit()
}

// The weekly captain term stores the Beijing Monday that starts the week it was
// granted in, so a Monday promotion is not mistaken for last week's appointment.
func staffWeekKey(at time.Time) string {
	return game.NewbieWeekKey(at)
}

func staffCaptainWeek(identity uint32, at time.Time) string {
	if identity&uint32(game.IdentityAntiCheatCaptain) == 0 {
		return ""
	}
	return staffWeekKey(at)
}

// captainTermEnded reports whether the Beijing Monday 00:00 after the stored
// week has been reached. An unstamped row is never swept here; the migration
// stamps it instead.
func captainTermEnded(week string, at time.Time) bool {
	start, err := time.ParseInLocation("2006-01-02", week, staffCalendar)
	if err != nil {
		return false
	}
	return !at.Before(start.AddDate(0, 0, 7))
}

// expireStaffCaptainTx ends only the weekly appointment: the compatibility
// patrol bit, independently assigned streamer/diamond titles and the salary
// ledger stay untouched. The revision advance stops an older cached session
// from restoring the expired captain.
func expireStaffCaptainTx(ctx context.Context, tx *sql.Tx, uin uint32, identity uint32, week string, revision uint64, at time.Time) (uint32, string, uint64, error) {
	if identity&uint32(game.IdentityAntiCheatCaptain) == 0 || !captainTermEnded(week, at) {
		return identity, week, revision, nil
	}
	identity = game.IdentityWithStaffPerks((identity &^ uint32(game.IdentityAntiCheatCaptain)) | uint32(game.IdentityPatrol))
	if _, err := tx.ExecContext(ctx, `UPDATE player_staff_roles SET identity=?,captain_week='',revision=revision+1 WHERE uin=?`, identity, uin); err != nil {
		return identity, week, revision, err
	}
	return identity, "", revision + 1, nil
}

// Explicit reassignment demotes the previous captain inside the same write
// transaction, retaining independently assigned streamer and diamond bits.
func assignStaffIdentityTx(ctx context.Context, tx *sql.Tx, uin, identity uint32, at time.Time) error {
	identity = game.IdentityWithStaffPerks(game.StripNewbieIdentityBits(identity))
	if identity&uint32(game.IdentityAntiCheatCaptain) != 0 {
		rows, err := tx.QueryContext(ctx, `SELECT uin,identity FROM player_staff_roles WHERE (identity & ?) != 0 AND uin<>?`, uint32(game.IdentityAntiCheatCaptain), uin)
		if err != nil {
			return err
		}
		type prior struct{ uin, identity uint32 }
		var previous []prior
		for rows.Next() {
			var old prior
			if err := rows.Scan(&old.uin, &old.identity); err != nil {
				rows.Close()
				return err
			}
			previous = append(previous, old)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, old := range previous {
			next := game.IdentityWithStaffPerks((old.identity &^ uint32(game.IdentityAntiCheatCaptain)) | uint32(game.IdentityPatrol))
			if _, err := tx.ExecContext(ctx, `UPDATE player_staff_roles SET identity=?,captain_week='',revision=revision+1 WHERE uin=?`, next, old.uin); err != nil {
				return err
			}
			profile, err := readProfileRecordTx(ctx, tx, old.uin)
			if err != nil {
				return err
			}
			profile.Identity = next
			if err := writeProfileRecordTxAt(ctx, tx, old.uin, profile, at); err != nil {
				return err
			}
		}
	}
	month := ""
	if identity&uint32(game.IdentityStreamer) != 0 {
		month = at.In(staffCalendar).Format("2006-01")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO player_staff_roles(uin,identity,streamer_month,captain_week,salary_total) VALUES(?,?,?,?,0)
	 ON CONFLICT(uin) DO UPDATE SET identity=excluded.identity,streamer_month=excluded.streamer_month,captain_week=excluded.captain_week,revision=player_staff_roles.revision+1`, uin, identity, month, staffCaptainWeek(identity, at))
	return err
}

func applyStaffProfilePolicyTx(ctx context.Context, tx *sql.Tx, uin uint32, profile *game.PlayerProfile) error {
	var identity uint32
	var total uint64
	var revision uint64
	var captainWeek string
	err := tx.QueryRowContext(ctx, `SELECT identity,salary_total,revision,captain_week FROM player_staff_roles WHERE uin=?`, uin).Scan(&identity, &total, &revision, &captainWeek)
	staffMissing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !staffMissing {
		return err
	}
	var newbieRole uint8
	var newbiePoints uint32
	var newbieWeek string
	var newbieRevision uint64
	newbieErr := tx.QueryRowContext(ctx, `SELECT role,points,week_start,revision FROM player_newbie_roles WHERE uin=?`, uin).
		Scan(&newbieRole, &newbiePoints, &newbieWeek, &newbieRevision)
	if newbieErr != nil && !errors.Is(newbieErr, sql.ErrNoRows) {
		return newbieErr
	}
	// The colour bits may be present in a cached session. They are never
	// trusted as a staff identity or as a self-assigned role.
	profile.Identity = game.StripNewbieIdentityBits(profile.Identity)
	if staffMissing {
		if profile.Identity&staffRoleMask == 0 && newbieRole == 0 {
			profile.NewbieRole, profile.NewbiePoints, profile.NewbieWeekStart, profile.NewbieRevision = 0, 0, "", 0
			return nil
		}
		if profile.Identity&staffRoleMask != 0 {
			if err := assignStaffIdentityTx(ctx, tx, uin, profile.Identity, time.Now()); err != nil {
				return err
			}
			identity, total, revision = game.IdentityWithStaffPerks(profile.Identity), 0, 1
		} else {
			identity, total, revision = 0, 0, 0
			// A newbie-only account has no durable staff appointment; do not
			// let a stale/forged staff revision block its role projection.
			profile.StaffRoleRevision = 0
		}
	}
	if profile.StaffRoleRevision > revision {
		return fmt.Errorf("role revision ahead of durable account %d", uin)
	}
	// Expire before the trusted diff so a stale cached captain cannot revive
	// the appointment and a fresh save cannot extend an ended term.
	identity, _, revision, err = expireStaffCaptainTx(ctx, tx, uin, identity, captainWeek, revision, time.Now())
	if err != nil {
		return err
	}
	if profile.Identity != identity && profile.StaffRoleRevision == revision {
		// Preserve the existing trusted Load/edit/Save contract, while an older
		// session's revision cannot undo a GM transfer or monthly reset.
		if err := assignStaffIdentityTx(ctx, tx, uin, profile.Identity, time.Now()); err != nil {
			return err
		}
		identity = game.IdentityWithStaffPerks(profile.Identity)
		revision++
	}
	if profile.StaffSalaryTotal > total {
		return fmt.Errorf("salary stamp ahead of durable account %d", uin)
	}
	missing := total - profile.StaffSalaryTotal
	profile.GameInfo.Money = uint32(min(uint64(profile.GameInfo.Money)+missing, uint64(game.MaxGameMoney)))
	profile.StaffSalaryTotal = total
	profile.Identity = identity | game.NewbieColorIdentity(game.NewbieRole(newbieRole))
	profile.StaffRoleRevision = revision
	if newbieRevision != 0 && profile.NewbieRevision > newbieRevision {
		return fmt.Errorf("newbie role revision ahead of durable account %d", uin)
	}
	profile.NewbieRole = newbieRole
	profile.NewbiePoints = newbiePoints
	profile.NewbieWeekStart = newbieWeek
	profile.NewbieRevision = newbieRevision
	return nil
}

// Ordinary cached saves cannot restore a demoted captain or an expired term.
// Explicit GM profile edits use this separate boundary to replace a title.
func (store *PlayerStore) SaveWithManagedIdentity(ctx context.Context, uin uint32, profile game.PlayerProfile) error {
	profile.Identity = game.IdentityWithStaffPerks(game.StripNewbieIdentityBits(profile.Identity))
	if !game.ValidManagedIdentity(profile.Identity) {
		return fmt.Errorf("unsupported managed identity: %w", ErrInvalidIdentityBatch)
	}
	if err := profile.Validate(); err != nil {
		return err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := readProfileRecordTx(ctx, tx, uin); err != nil {
		return err
	}
	if err := assignStaffIdentityTx(ctx, tx, uin, profile.Identity, time.Now()); err != nil {
		return err
	}
	if err := saveProfileTx(ctx, tx, uin, profile); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM player_timed_purple_diamond WHERE uin=?`, uin); err != nil {
		return err
	}
	return tx.Commit()
}

func (store *PlayerStore) StaffPolicyAccounts(ctx context.Context) ([]uint32, error) {
	rows, err := store.db.QueryContext(ctx, `SELECT uin FROM player_staff_roles WHERE (identity & ?) != 0
		UNION SELECT uin FROM player_newbie_roles WHERE role != 0 ORDER BY uin`, staffRoleMask)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var uins []uint32
	for rows.Next() {
		var uin uint32
		if err := rows.Scan(&uin); err != nil {
			return nil, err
		}
		uins = append(uins, uin)
	}
	return uins, rows.Err()
}

// Pay today's entitlement once (only the increase after a promotion), offline
// staff included. Do not accrue missed past days. Monthly expiry precedes pay.
func (store *PlayerStore) ReconcileStaffPolicyAccount(ctx context.Context, uin uint32, at time.Time) (bool, error) {
	if uin == 0 || at.IsZero() {
		return false, fmt.Errorf("staff policy requires account and time")
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var identity uint32
	var month string
	var total uint64
	var revision uint64
	var captainWeek string
	err = tx.QueryRowContext(ctx, `SELECT identity,streamer_month,salary_total,revision,captain_week FROM player_staff_roles WHERE uin=?`, uin).Scan(&identity, &month, &total, &revision, &captainWeek)
	staffMissing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !staffMissing {
		return false, err
	}
	var newbieRole uint8
	var newbiePoints uint32
	var newbieWeek string
	var newbieRevision uint64
	newbieErr := tx.QueryRowContext(ctx, `SELECT role,points,week_start,revision FROM player_newbie_roles WHERE uin=?`, uin).
		Scan(&newbieRole, &newbiePoints, &newbieWeek, &newbieRevision)
	if newbieErr != nil && !errors.Is(newbieErr, sql.ErrNoRows) {
		return false, newbieErr
	}
	if staffMissing && newbieRole == 0 {
		return false, nil
	}
	if staffMissing {
		if _, err := tx.ExecContext(ctx, `INSERT INTO player_staff_roles(uin,identity,streamer_month,salary_total) VALUES(?,0,'',0) ON CONFLICT(uin) DO NOTHING`, uin); err != nil {
			return false, err
		}
	}
	profile, err := readProfileRecordTx(ctx, tx, uin)
	if err != nil {
		return false, err
	}
	// The weekly captain term ends before today's salary is computed, so the
	// same reconciliation pays the surviving patrol entitlement.
	if !staffMissing {
		identity, _, revision, err = expireStaffCaptainTx(ctx, tx, uin, identity, captainWeek, revision, at)
		if err != nil {
			return false, err
		}
	}
	if !staffMissing && identity&uint32(game.IdentityStreamer) != 0 && month != "" && month < at.In(staffCalendar).Format("2006-01") {
		identity = (identity &^ uint32(game.IdentityStreamer)) | uint32(game.IdentityPurpleDiamond)
		if _, err := tx.ExecContext(ctx, `UPDATE player_staff_roles SET identity=?,streamer_month='',revision=revision+1 WHERE uin=?`, identity, uin); err != nil {
			return false, err
		}
		revision++
	}
	desiredIdentity := identity | game.NewbieColorIdentity(game.NewbieRole(newbieRole))
	changed := profile.Identity != desiredIdentity || profile.NewbieRole != newbieRole ||
		profile.NewbiePoints != newbiePoints || profile.NewbieWeekStart != newbieWeek ||
		profile.NewbieRevision != newbieRevision || profile.StaffSalaryTotal != total ||
		profile.StaffRoleRevision != revision
	want := game.StaffDailySalary(identity) + game.NewbieDailySalary(game.NewbieRole(newbieRole))
	if want != 0 {
		day := at.In(staffCalendar).Format("2006-01-02")
		var paid uint32
		err = tx.QueryRowContext(ctx, `SELECT paid FROM player_staff_salary_days WHERE uin=? AND day=?`, uin, day).Scan(&paid)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if paid < want {
			available := uint64(game.MaxGameMoney) - min(uint64(profile.GameInfo.Money), uint64(game.MaxGameMoney))
			amount := min(uint64(want-paid), available)
			if amount != 0 {
				profile.GameInfo.Money += uint32(amount)
				total += amount
				if _, err := tx.ExecContext(ctx, `UPDATE player_staff_roles SET salary_total=? WHERE uin=?`, total, uin); err != nil {
					return false, err
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO player_staff_salary_days(uin,day,paid) VALUES(?,?,?) ON CONFLICT(uin,day) DO UPDATE SET paid=excluded.paid`, uin, day, paid+uint32(amount)); err != nil {
					return false, err
				}
				changed = true
			}
		}
	}
	profile.Identity = desiredIdentity
	profile.NewbieRole = newbieRole
	profile.NewbiePoints = newbiePoints
	profile.NewbieWeekStart = newbieWeek
	profile.NewbieRevision = newbieRevision
	profile.StaffSalaryTotal = total
	profile.StaffRoleRevision = revision
	if !changed {
		return false, nil
	}
	if err := writeProfileRecordTxAt(ctx, tx, uin, profile, at); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}
