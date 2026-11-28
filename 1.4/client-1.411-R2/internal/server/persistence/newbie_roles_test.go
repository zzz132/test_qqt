package persistence

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func newbieStore(t *testing.T) *PlayerStore {
	t.Helper()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "newbie.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func newbieSeed(t *testing.T, store *PlayerStore, uin uint32, experience int64) {
	t.Helper()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 0
	profile.GameInfo.ExtPoint = experience
	if err := store.Save(t.Context(), uin, profile); err != nil {
		t.Fatal(err)
	}
}

const newbieTestRun = "00112233445566778899aabbccddeeff"

// newbieCommitEntitlement runs the same transaction-scoped entitlement commit
// the real settlement uses, without a numeric-game final ledger shortcut.
func newbieCommitEntitlement(t *testing.T, store *PlayerStore, gameID, uin uint32) {
	t.Helper()
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var award NewbiePointAward
	if err := tx.QueryRowContext(t.Context(), `SELECT run_nonce,game_id,uin,week_start,points,newbie_count,staged_unix,staged_ns FROM player_newbie_award_staging WHERE run_nonce=? AND game_id=? AND uin=?`, newbieTestRun, gameID, uin).
		Scan(&award.RunNonce, &award.GameID, &award.UIN, &award.WeekStart, &award.Points, &award.NewbieCount, &award.AwardedUnix, &award.AwardedNS); err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	reward := AdventureReward{UIN: uin, GameID: gameID, Won: true, Ready: true, Final: true, WholeElapsedMS: 150001, AwardMultiplier: 1}
	if err := writeAdventureRewardTx(t.Context(), tx, newbieTestRun, reward); err != nil {
		t.Fatal(err)
	}
	var finalized, voided int
	if err := tx.QueryRowContext(t.Context(), "SELECT finalized,voided FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?", newbieTestRun, gameID, uin).Scan(&finalized, &voided); err != nil {
		t.Fatal(err)
	}
	if err := commitNewbieAwardEntitlementsTx(t.Context(), tx, newbieTestRun, []NewbiePointAward{award}, map[uint32]game.PlayerProfile{uin: profile}, []AdventureReward{reward}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func newbieInsertFinalLedger(t *testing.T, store *PlayerStore, gameID, uin uint32) {
	t.Helper()
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := writeAdventureRewardTx(t.Context(), tx, "0123456789abcdef0123456789abcdef", AdventureReward{
		UIN: uin, GameID: gameID, Won: true, Ready: true, Final: true,
		WholeElapsedMS: 150001, AwardMultiplier: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestNewbiePointLedgerRequiresFinalizedSettlementAndNeverDuplicates(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 3_000_000_000)
	award := NewbiePointAward{GameID: 7, UIN: 1, Points: 3, NewbieCount: 3, WeekStart: "2026-10-26", AwardedUnix: 100, RunNonce: newbieTestRun}
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{award}); err != nil {
		t.Fatal(err)
	}
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 7); err != nil || applied != 0 {
		t.Fatalf("award applied before final settlement: %d %v", applied, err)
	}
	newbieCommitEntitlement(t, store, 7, 1)
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 7); err != nil || applied != 1 {
		t.Fatalf("first apply = %d %v", applied, err)
	}
	if points, err := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); err != nil || points != 3 {
		t.Fatalf("points = %d %v", points, err)
	}
	// Re-staging and replaying the same settlement must not add points.
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{award}); err != nil {
		t.Fatal(err)
	}
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 7); err != nil || applied != 0 {
		t.Fatalf("replay applied = %d %v", applied, err)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); points != 3 {
		t.Fatalf("replay points = %d", points)
	}
	var count int
	if err := store.db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM player_newbie_point_ledger WHERE game_id=7 AND uin=1`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("ledger count = %d %v", count, err)
	}
}

func TestNewbieWeeklyEvaluationHighestTierGuardianTieBreakAndClearAtOneMinute(t *testing.T) {
	store := newbieStore(t)
	// The evaluated week is Monday 2026-10-26; appointments apply to 2026-11-02.
	week := "2026-10-26"
	for _, uin := range []uint32{1, 2, 3, 4, 5, 6, 7} {
		newbieSeed(t, store, uin, 3_000_000_000)
	}
	points := map[uint32]uint32{1: 201, 2: 201, 3: 151, 4: 101, 5: 51, 6: 50, 7: 200}
	first := map[uint32]int64{1: 200, 2: 100, 3: 1, 4: 1, 5: 1, 6: 1, 7: 1}
	for uin, value := range points {
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(?,?,?,?)`, uin, week, value, first[uin]); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_point_ledger
			(game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after) VALUES(?,?,?,?,?,?,?,?)`,
			uin+100, uin, week, value, 1, first[uin], first[uin]*1_000_000_000, value); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	result, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EvaluatedWeeks) != 1 || result.EvaluatedWeeks[0] != week || result.GuardianUIN != 2 || result.GuardianPoints != 201 {
		t.Fatalf("evaluation result = %+v", result)
	}
	wantRoles := map[uint32]game.NewbieRole{
		1: game.NewbieRoleMarshal, 2: game.NewbieRoleGuardian, 3: game.NewbieRoleMajor,
		4: game.NewbieRoleCaptain, 5: game.NewbieRoleSquadLeader, 6: game.NewbieRoleNone,
		7: game.NewbieRoleMajor,
	}
	for uin, want := range wantRoles {
		role, _, roleWeek, _, err := store.NewbieRole(t.Context(), uin)
		if err != nil || role != want {
			t.Fatalf("uin %d role=%s err=%v, want %s", uin, role.Label(), err, want.Label())
		}
		if want != game.NewbieRoleNone && roleWeek != "2026-11-02" {
			t.Fatalf("uin %d role week=%s, want 2026-11-02", uin, roleWeek)
		}
	}
	// A second run cannot duplicate appointments or revisions.
	before, _, _, _, _ := store.NewbieRole(t.Context(), 1)
	again, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil || len(again.EvaluatedWeeks) != 0 {
		t.Fatalf("second evaluation = %+v %v", again, err)
	}
	after, _, _, revision, _ := store.NewbieRole(t.Context(), 1)
	if before != after || revision != 1 {
		t.Fatalf("appointment duplicated: %s->%s revision=%d", before.Label(), after.Label(), revision)
	}
	// A new-week point arrives before 00:01 and must survive the old-week clear.
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-11-02',1,1)`); err != nil {
		t.Fatal(err)
	}
	if cleared, err := store.ClearSettledNewbieWeeks(t.Context(), at); err != nil || len(cleared.ClearedWeeks) != 0 {
		t.Fatalf("cleared before 00:01: %+v %v", cleared, err)
	}
	cleared, err := store.ClearSettledNewbieWeeks(t.Context(), at.Add(time.Minute))
	if err != nil || len(cleared.ClearedWeeks) != 1 {
		t.Fatalf("clear at 00:01 = %+v %v", cleared, err)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, week); points != 0 {
		t.Fatalf("old week points survived clear: %d", points)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-11-02"); points != 1 {
		t.Fatalf("new week points lost: %d", points)
	}
	// Roles remain in force until the next evaluation.
	if role, _, _, _, _ := store.NewbieRole(t.Context(), 2); role != game.NewbieRoleGuardian {
		t.Fatalf("guardian lost at clear: %s", role.Label())
	}
}

func TestNewbieMissedWeeksReplayOnceAndKeepLatestAppointment(t *testing.T) {
	store := newbieStore(t)
	for _, uin := range []uint32{1, 2} {
		newbieSeed(t, store, uin, 3_000_000_000)
	}
	// Two completed weeks are present and the server was down at both Mondays.
	for _, item := range []struct {
		week string
		uin  uint32
		pts  uint32
	}{{"2026-10-19", 1, 201}, {"2026-10-26", 2, 201}} {
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(?,?,?,1)`, item.uin, item.week, item.pts); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_point_ledger
			(game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after) VALUES(?,?,?,?,1,1,1000000000,?)`,
			item.uin+10, item.uin, item.week, item.pts, item.pts); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 2, 0, 5, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	result, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.EvaluatedWeeks) != 2 || result.EvaluatedWeeks[0] != "2026-10-19" || result.EvaluatedWeeks[1] != "2026-10-26" {
		t.Fatalf("missed weeks = %+v", result.EvaluatedWeeks)
	}
	// The latest completed week decides the appointment: UIN 2 is guardian,
	// UIN 1 is demoted even though it led the older week.
	if role, _, _, _, _ := store.NewbieRole(t.Context(), 2); role != game.NewbieRoleGuardian {
		t.Fatalf("latest guardian = %s", role.Label())
	}
	if role, _, _, _, _ := store.NewbieRole(t.Context(), 1); role != game.NewbieRoleNone {
		t.Fatalf("older leader kept role = %s", role.Label())
	}
	again, err := store.EvaluateNewbieWeeks(t.Context(), at.Add(time.Hour))
	if err != nil || len(again.EvaluatedWeeks) != 0 {
		t.Fatalf("replay duplicated: %+v %v", again, err)
	}
}

func TestNewbieSalarySharesDailyGateAndStopsAfterDemotion(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 3_000_000_000)
	newbieSeed(t, store, 2, 3_000_000_000)
	// UIN 1 is a patrol member and a marshal; UIN 2 is guardian only.
	staff, _ := store.Load(t.Context(), 1)
	staff.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityPatrol))
	if err := store.Save(t.Context(), 1, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,4,'2026-11-02',201,1),(2,5,'2026-11-02',201,1)`); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 0, 1, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 2, at); err != nil {
		t.Fatal(err)
	}
	one, _ := store.Load(t.Context(), 1)
	two, _ := store.Load(t.Context(), 2)
	if one.GameInfo.Money != 25000 || two.GameInfo.Money != 10000 {
		t.Fatalf("combined salary one=%d two=%d", one.GameInfo.Money, two.GameInfo.Money)
	}
	if one.NewbieRole != uint8(game.NewbieRoleMarshal) || one.Identity&game.NewbieColorIdentity(game.NewbieRoleMarshal) == 0 {
		t.Fatalf("marshal projection = role %d identity %#x", one.NewbieRole, one.Identity)
	}
	if one.Identity&uint32(game.IdentityPatrol) == 0 || game.StaffExperienceBonusPercent(one.Identity) != 20 {
		t.Fatalf("newbie colour overwrote patrol staff identity: %#x", one.Identity)
	}
	if two.NewbieRole != uint8(game.NewbieRoleGuardian) || two.Identity&game.NewbieColorIdentity(game.NewbieRoleGuardian) == 0 {
		t.Fatalf("guardian projection = role %d identity %#x", two.NewbieRole, two.Identity)
	}
	// Same day replay pays nothing.
	for _, uin := range []uint32{1, 2} {
		if changed, err := store.ReconcileStaffPolicyAccount(t.Context(), uin, at.Add(time.Hour)); err != nil || changed {
			t.Fatalf("same-day replay uin %d changed=%t err=%v", uin, changed, err)
		}
	}
	// Demotion stops the newbie salary on the next natural day; the already
	// paid day is not clawed back.
	if _, err := store.db.ExecContext(t.Context(), `UPDATE player_newbie_roles SET role=0,revision=revision+1 WHERE uin=2`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 2, at.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	two, _ = store.Load(t.Context(), 2)
	if two.GameInfo.Money != 10000 || two.NewbieRole != 0 || two.Identity&game.NewbieIdentityMask != 0 {
		t.Fatalf("demoted profile = money %d role %d identity %#x", two.GameInfo.Money, two.NewbieRole, two.Identity)
	}
	if accounts, err := store.StaffPolicyAccounts(t.Context()); err != nil || len(accounts) != 1 || accounts[0] != 1 {
		t.Fatalf("salary accounts = %v %v", accounts, err)
	}
}

func TestNewbieProfileCannotSelfAssignRole(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 0)
	profile, _ := store.Load(t.Context(), 1)
	profile.NewbieRole = uint8(game.NewbieRoleGuardian)
	profile.NewbiePoints = 999
	profile.NewbieWeekStart = "2026-11-02"
	profile.Identity |= game.NewbieColorIdentity(game.NewbieRoleGuardian)
	if err := store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	got, _ := store.Load(t.Context(), 1)
	if got.NewbieRole != 0 || got.NewbiePoints != 0 || got.NewbieWeekStart != "" || got.Identity&game.NewbieIdentityMask != 0 {
		t.Fatalf("client self-assigned role: %+v identity=%#x", got, got.Identity)
	}
}

func TestNewbieGuardianSingletonAcrossTransactions(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 0)
	newbieSeed(t, store, 2, 0)
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,5,'2026-11-02',201,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(2,5,'2026-11-02',201,1)`); err == nil {
		t.Fatal("second guardian accepted")
	}
}

func TestNewbieLeaderboardOrdersPointsThenUIN(t *testing.T) {
	store := newbieStore(t)
	for _, uin := range []uint32{1, 2, 3} {
		newbieSeed(t, store, uin, 0)
	}
	for uin, points := range map[uint32]uint32{1: 10, 2: 10, 3: 3} {
		if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(?,?,?,1)`, uin, "2026-10-26", points); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := store.NewbieLeaderboard(context.Background(), "2026-10-26", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 || entries[0].UIN != 1 || entries[1].UIN != 2 || entries[2].UIN != 3 {
		t.Fatalf("leaderboard = %+v", entries)
	}
}

func newbieGuardianCandidate(t *testing.T, store *PlayerStore, uin uint32, ns int64) {
	t.Helper()
	newbieSeed(t, store, uin, 3_000_000_000)
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(?,?,201,100)`, uin, "2026-10-26"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_point_ledger
		(game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after) VALUES(?,?,?,201,1,100,?,201)`, uin+10, uin, "2026-10-26", ns); err != nil {
		t.Fatal(err)
	}
}

func TestNewbieGuardianUsesNanosecondsWithinSameSecond(t *testing.T) {
	store := newbieStore(t)
	// Lower UIN reached the score later in the same wall-clock second.
	newbieGuardianCandidate(t, store, 1, 200_000_000_000)
	newbieGuardianCandidate(t, store, 2, 100_000_000_000)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	result, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if result.GuardianUIN != 2 {
		t.Fatalf("same-second guardian = %d, want earlier nanosecond UIN 2 (%s)", result.GuardianUIN, result.TieBreak)
	}
}

func TestNewbieGuardianUsesPersistenceSequenceWhenNanosecondsMatch(t *testing.T) {
	store := newbieStore(t)
	// Same nanosecond is only distinguishable by actual ledger insertion order.
	newbieGuardianCandidate(t, store, 5, 100_000_000_000)
	newbieGuardianCandidate(t, store, 2, 100_000_000_000)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	result, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if result.GuardianUIN != 5 {
		t.Fatalf("same-ns guardian = %d, want first persisted UIN 5 (%s)", result.GuardianUIN, result.TieBreak)
	}
}

func TestNewbieGuardianOutOfOrderRetryKeepsOriginalAwardTime(t *testing.T) {
	store := newbieStore(t)
	// Later persistence order must not beat an earlier original award time.
	newbieGuardianCandidate(t, store, 1, 200_000_000_000)
	newbieGuardianCandidate(t, store, 2, 100_000_000_000)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	result, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if result.GuardianUIN != 2 {
		t.Fatalf("out-of-order guardian = %d, want original-time UIN 2 (%s)", result.GuardianUIN, result.TieBreak)
	}
}

func TestNewbieWeeklyRestartReplaysOnceAndKeepsNewWeekPoints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newbie-restart.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	newbieSeed(t, store, 1, 3_000_000_000)
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-10-26',201,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_point_ledger(game_id,uin,week_start,points,newbie_count,awarded_unix,awarded_ns,points_after) VALUES(700,1,'2026-10-26',201,1,1,1000000000,201)`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	first, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil || len(first.EvaluatedWeeks) != 1 || first.GuardianUIN != 1 {
		t.Fatalf("first restart evaluation = %+v %v", first, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	second, err := store.EvaluateNewbieWeeks(t.Context(), at.Add(time.Hour))
	if err != nil || len(second.EvaluatedWeeks) != 0 {
		t.Fatalf("restart duplicated appointment = %+v %v", second, err)
	}
	// A new-week point arrives before the old-week clear.
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-11-02',3,2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClearSettledNewbieWeeks(t.Context(), at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if old, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); old != 0 {
		t.Fatalf("old week points survived restart clear: %d", old)
	}
	if current, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-11-02"); current != 3 {
		t.Fatalf("new week points lost after restart clear: %d", current)
	}
	if role, _, _, _, _ := store.NewbieRole(t.Context(), 1); role != game.NewbieRoleGuardian {
		t.Fatalf("guardian lost after restart: %s", role.Label())
	}
}

func TestNewbieSalarySurvivesRestartWithoutDoublePayAndStopsOnDemotion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newbie-salary-restart.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	newbieSeed(t, store, 1, 3_000_000_000)
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,4,'2026-11-02',201,1)`); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 0, 1, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at); err != nil {
		t.Fatal(err)
	}
	if profile, _ := store.Load(t.Context(), 1); profile.GameInfo.Money != 5000 {
		t.Fatalf("first salary = %d", profile.GameInfo.Money)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if changed, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at.Add(time.Hour)); err != nil || changed {
		t.Fatalf("restart double pay changed=%t err=%v", changed, err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if profile, _ := store.Load(t.Context(), 1); profile.GameInfo.Money != 10000 {
		t.Fatalf("second day salary = %d", profile.GameInfo.Money)
	}
	if _, err := store.db.ExecContext(t.Context(), `UPDATE player_newbie_roles SET role=0,revision=revision+1 WHERE uin=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, at.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.GameInfo.Money != 10000 || profile.NewbieRole != 0 || profile.Identity&game.NewbieIdentityMask != 0 {
		t.Fatalf("demoted after restart = money %d role %d identity %#x", profile.GameInfo.Money, profile.NewbieRole, profile.Identity)
	}
}

func TestNewbieEffectiveIdentityPreservesColourAndStaffBits(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 0)
	newbieSeed(t, store, 2, 0)
	// UIN 1: guardian only (no staff identity). UIN 2: patrol + marshal.
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_roles(uin,role,week_start,points,revision) VALUES(1,5,'2026-11-02',201,1),(2,4,'2026-11-02',201,1)`); err != nil {
		t.Fatal(err)
	}
	staff, _ := store.Load(t.Context(), 2)
	staff.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityPatrol))
	if err := store.Save(t.Context(), 2, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReconcileStaffPolicyAccount(t.Context(), 2, time.Now()); err != nil {
		t.Fatal(err)
	}
	one, _ := store.Load(t.Context(), 1)
	two, _ := store.Load(t.Context(), 2)
	effective, err := store.EffectiveIdentity(t.Context(), 1, one.Identity, time.Now())
	if err != nil || effective != game.NewbieColorIdentity(game.NewbieRoleGuardian) {
		t.Fatalf("guardian effective identity = %#x %v", effective, err)
	}
	effective, err = store.EffectiveIdentity(t.Context(), 2, two.Identity, time.Now())
	if err != nil || effective&uint32(game.IdentityPatrol) == 0 || effective&game.NewbieColorIdentity(game.NewbieRoleMarshal) == 0 {
		t.Fatalf("staff+newbie effective identity = %#x %v", effective, err)
	}
}

func TestNewbieLateSettlementAfterEvaluationStaysPendingAndIsNotCleared(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 3_000_000_000)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	if result, err := store.EvaluateNewbieWeeks(t.Context(), at); err != nil || len(result.EvaluatedWeeks) != 1 {
		t.Fatalf("baseline evaluation = %+v %v", result, err)
	}
	award := NewbiePointAward{GameID: 42, UIN: 1, Points: 1, NewbieCount: 1, WeekStart: "2026-10-26", AwardedUnix: 1, RunNonce: newbieTestRun}
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{award}); err != nil {
		t.Fatal(err)
	}
	newbieCommitEntitlement(t, store, 42, 1)
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 42); err != nil || applied != 0 {
		t.Fatalf("late award applied = %d %v", applied, err)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); points != 0 {
		t.Fatalf("late award mutated frozen week: %d", points)
	}
	cleared, err := store.ClearSettledNewbieWeeks(t.Context(), at.Add(time.Minute))
	if err != nil || len(cleared.ClearedWeeks) != 0 {
		t.Fatalf("frozen week cleared with pending award: %+v %v", cleared, err)
	}
	var applied int
	if err := store.db.QueryRowContext(t.Context(), `SELECT applied FROM player_newbie_award_staging WHERE game_id=42 AND uin=1`).Scan(&applied); err != nil || applied != 0 {
		t.Fatalf("late staging state = %d %v", applied, err)
	}
}

func TestNewbieStagedAwardSurvivesRestartBeforeFinalize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newbie-staging-restart.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	newbieSeed(t, store, 1, 3_000_000_000)
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{{
		GameID: 81, UIN: 1, Points: 1, NewbieCount: 1, WeekStart: "2026-10-26", AwardedUnix: 100, AwardedNS: 100_000_000_000, RunNonce: newbieTestRun,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 81); err != nil || applied != 0 {
		t.Fatalf("restart applied before finalize: %d %v", applied, err)
	}
	newbieCommitEntitlement(t, store, 81, 1)
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 81); err != nil || applied != 1 {
		t.Fatalf("post-finalize apply = %d %v", applied, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 81); err != nil || applied != 0 {
		t.Fatalf("restart replay = %d %v", applied, err)
	}
	if points, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); points != 1 {
		t.Fatalf("restart points = %d", points)
	}
}

func TestNewbieCrossMidnightFinalizeBlocksEvaluationAndKeepsNewWeekPoints(t *testing.T) {
	store := newbieStore(t)
	newbieSeed(t, store, 1, 3_000_000_000)
	settled := time.Date(2026, 11, 1, 23, 59, 59, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{{
		GameID: 82, UIN: 1, Points: 1, NewbieCount: 1, WeekStart: "2026-10-26",
		AwardedUnix: settled.Unix(), AwardedNS: settled.UnixNano(), RunNonce: newbieTestRun,
	}}); err != nil {
		t.Fatal(err)
	}
	newbieCommitEntitlement(t, store, 82, 1)
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.FixedZone("Asia/Shanghai", 8*3600))
	blocked, err := store.EvaluateNewbieWeeks(t.Context(), at)
	if err != nil {
		t.Fatal(err)
	}
	if len(blocked.EvaluatedWeeks) != 0 {
		t.Fatalf("evaluated a week with an in-flight settlement: %+v", blocked)
	}
	if applied, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 82); err != nil || applied != 1 {
		t.Fatalf("cross-midnight apply = %d %v", applied, err)
	}
	evaluated, err := store.EvaluateNewbieWeeks(t.Context(), at.Add(30*time.Second))
	if err != nil || len(evaluated.EvaluatedWeeks) != 1 || evaluated.GuardianUIN != 1 {
		t.Fatalf("post-finalize evaluation = %+v %v", evaluated, err)
	}
	if _, err := store.db.ExecContext(t.Context(), `INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-11-02',3,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClearSettledNewbieWeeks(t.Context(), at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if old, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); old != 0 {
		t.Fatalf("old week points not cleared: %d", old)
	}
	if current, _ := store.NewbieWeekPoints(t.Context(), 1, "2026-11-02"); current != 3 {
		t.Fatalf("new week points lost: %d", current)
	}
	if role, _, _, _, _ := store.NewbieRole(t.Context(), 1); role != game.NewbieRoleGuardian {
		t.Fatalf("guardian lost after cross-midnight clear: %s", role.Label())
	}
}

// An old database has neither run scoping nor the nanosecond columns. Opening
// it must migrate without referencing missing columns, retain the existing
// awarded ledger/week total, and leave the legacy pending row unpayable while a
// new run can still earn the same numeric game/account.
func TestNewbieLegacySchemaMigrationPreservesRowsAndIsolatesPending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-newbie.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE local_players (uin INTEGER PRIMARY KEY, profile_json TEXT NOT NULL, created_utc TEXT NOT NULL, updated_utc TEXT NOT NULL)",
		"CREATE TABLE player_newbie_point_ledger (seq INTEGER PRIMARY KEY AUTOINCREMENT, game_id INTEGER NOT NULL, uin INTEGER NOT NULL, week_start TEXT NOT NULL, points INTEGER NOT NULL, newbie_count INTEGER NOT NULL, awarded_unix INTEGER NOT NULL, points_after INTEGER NOT NULL, UNIQUE(game_id,uin))",
		"CREATE TABLE player_newbie_award_staging (game_id INTEGER NOT NULL, uin INTEGER NOT NULL, week_start TEXT NOT NULL, points INTEGER NOT NULL, newbie_count INTEGER NOT NULL, staged_unix INTEGER NOT NULL, applied INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(game_id,uin))",
		"CREATE TABLE player_newbie_week_points (uin INTEGER NOT NULL, week_start TEXT NOT NULL, points INTEGER NOT NULL, updated_unix INTEGER NOT NULL, PRIMARY KEY(uin,week_start))",
		"INSERT INTO player_newbie_point_ledger(seq,game_id,uin,week_start,points,newbie_count,awarded_unix,points_after) VALUES(5,7,1,'2026-10-26',3,2,100,3)",
		"INSERT INTO player_newbie_award_staging(game_id,uin,week_start,points,newbie_count,staged_unix,applied) VALUES(8,1,'2026-10-26',1,1,101,0)",
		"INSERT INTO player_newbie_week_points(uin,week_start,points,updated_unix) VALUES(1,'2026-10-26',3,100)",
	} {
		if _, err := db.Exec(statement); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var seq int
	var awardedNS int64
	if err := store.db.QueryRow("SELECT seq,awarded_ns FROM player_newbie_point_ledger WHERE game_id=7 AND uin=1").Scan(&seq, &awardedNS); err != nil || seq != 5 || awardedNS != 100_000_000_000 {
		t.Fatalf("migrated ledger row = seq %d ns %d %v", seq, awardedNS, err)
	}
	if points, err := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); err != nil || points != 3 {
		t.Fatalf("migrated week points = %d %v", points, err)
	}
	var runNonce string
	var committed, applied int
	if err := store.db.QueryRow("SELECT run_nonce,committed,applied FROM player_newbie_award_staging WHERE game_id=8 AND uin=1").Scan(&runNonce, &committed, &applied); err != nil || runNonce != "" || committed != 0 {
		t.Fatalf("legacy staging scope = %q committed=%d applied=%d %v", runNonce, committed, applied, err)
	}
	if count, err := store.ApplyStagedNewbiePointAwards(t.Context(), "", 0); err != nil || count != 0 {
		t.Fatalf("legacy pending row was auto-authorized: %d %v", count, err)
	}
	newbieSeed(t, store, 1, 3_000_000_000)
	if err := store.StageNewbiePointAwards(t.Context(), []NewbiePointAward{{RunNonce: newbieTestRun, GameID: 8, UIN: 1, Points: 1, NewbieCount: 1, WeekStart: "2026-10-26", AwardedUnix: 200}}); err != nil {
		t.Fatal(err)
	}
	newbieCommitEntitlement(t, store, 8, 1)
	if count, err := store.ApplyStagedNewbiePointAwards(t.Context(), newbieTestRun, 8); err != nil || count != 1 {
		t.Fatalf("new run after migration applied %d %v", count, err)
	}
	if points, err := store.NewbieWeekPoints(t.Context(), 1, "2026-10-26"); err != nil || points != 4 {
		t.Fatalf("new run points = %d %v", points, err)
	}
}
