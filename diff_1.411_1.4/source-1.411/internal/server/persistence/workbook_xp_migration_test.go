package persistence

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// Build a legacy-shaped fixture without modifying a real player's database.
// Tracking existed before this Beijing day. Remove only the new empty marker;
// legacy source rows, profiles, ranking triggers and event APIs remain intact.
func workbookXPLegacyFixture(t *testing.T, at time.Time) (*PlayerStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "legacy-players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, uin := range []uint32{1, 2, 3} {
		saveRankingTestProfile(t, store, uin, 1_000, 77)
	}
	started := at.AddDate(0, 0, -2).UTC().Format(time.RFC3339Nano)
	if _, err := store.db.Exec(`UPDATE player_ranking_history SET started_utc=? WHERE id=1`, started); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE local_players SET created_utc=?`, started); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`DELETE FROM player_competitive_experience_migration`); err != nil {
		t.Fatal(err)
	}
	return store, path
}

func workbookXPLegacyPoints(t *testing.T, store *PlayerStore, uin uint32, at time.Time, points uint64) {
	t.Helper()
	if _, err := store.db.Exec(`INSERT INTO player_daily_increases(uin,day,points,courage) VALUES(?,?,?,77)
		ON CONFLICT(uin,day) DO UPDATE SET points=excluded.points`, uin, at.In(rankingLocation).Format("2006-01-02"), points); err != nil {
		t.Fatal(err)
	}
}

// The production entry point runs both steps inside normalizeRankings. Tests
// supply an exact cutover time without introducing a mutable production clock.
func workbookXPMigrateAt(ctx context.Context, store *PlayerStore, at time.Time) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureCompetitiveExperienceBuckets(ctx, tx); err != nil {
		return err
	}
	if err := migrateLegacyCompetitiveExperienceTx(ctx, tx, at); err != nil {
		return err
	}
	return tx.Commit()
}

func workbookXPUsage64(t *testing.T, store *PlayerStore, uin uint32, at time.Time, bucket string) uint64 {
	t.Helper()
	var got uint64
	if err := store.db.QueryRow(`SELECT COALESCE((SELECT points FROM player_competitive_experience_buckets WHERE uin=? AND day=? AND bucket=?),0)`,
		uin, at.In(rankingLocation).Format("2006-01-02"), bucket).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestWorkbookXPMigrationCarriesFinalSharedUsageAndPreservesBalances(t *testing.T) {
	at := time.Date(2026, 10, 8, 2, 0, 0, 0, time.UTC)
	store, _ := workbookXPLegacyFixture(t, at)
	// UIN 2 models repeated GM decreases/increases: the positive-increase
	// counter may exceed uint32 even though the profile balance cannot.
	const large = uint64(1)<<32 + 123
	workbookXPLegacyPoints(t, store, 1, at, 140)
	workbookXPLegacyPoints(t, store, 2, at, large)
	if _, err := store.db.Exec(`INSERT INTO player_daily_points(uin,day,points) VALUES(1,?,99999)`, at.In(rankingLocation).Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	before, revision, err := store.LoadCompetitiveSettlementProfile(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := workbookXPMigrateAt(t.Context(), store, at); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		uin  uint32
		used uint64
		left uint32
	}{{1, 140, 60}, {2, large, 0}, {3, 0, 200}} {
		ordinary := workbookXPAward(at, CompetitiveExperienceBucketOrdinary, 200)
		featured := workbookXPAward(at, CompetitiveExperienceBucketFeatured, 400)
		if got := workbookXPUsage64(t, store, test.uin, at, ordinary.Bucket); got != test.used {
			t.Fatalf("legacy final amount was reset or clamped for UIN %d: %d", test.uin, got)
		}
		if got, err := store.PreviewCompetitiveExperienceAward(t.Context(), test.uin, 1_000, ordinary); err != nil || got != test.left {
			t.Fatalf("ordinary allowance for UIN %d: %d %v", test.uin, got, err)
		}
		if got, err := store.PreviewCompetitiveExperienceAward(t.Context(), test.uin, 1_000, featured); err != nil || got != 400 {
			t.Fatalf("migration consumed new featured allowance for UIN %d: %d %v", test.uin, got, err)
		}
	}
	after, nextRevision, err := store.LoadCompetitiveSettlementProfile(t.Context(), 1)
	if err != nil || after.GameInfo != before.GameInfo || nextRevision != revision {
		t.Fatalf("migration changed a profile or settlement revision: %+v revision=%d %v", after.GameInfo, nextRevision, err)
	}
	var final, courage, reserved uint64
	if err := store.db.QueryRow(`SELECT points,courage FROM player_daily_increases WHERE uin=2 AND day='2026-10-08'`).Scan(&final, &courage); err != nil || final != large || courage != 77 {
		t.Fatalf("migration changed the legacy shared ledger: %d %d %v", final, courage, err)
	}
	if err := store.db.QueryRow(`SELECT points FROM player_daily_points WHERE uin=1 AND day='2026-10-08'`).Scan(&reserved); err != nil || reserved != 99999 {
		t.Fatalf("migration changed the legacy base reservation: %d %v", reserved, err)
	}
	// Capping today's ordinary award must not reclaim XP already on the
	// profile, even when inherited usage is above the new limit.
	if got := workbookXPGrant(t, store, 2, 1, 100, workbookXPAward(at, CompetitiveExperienceBucketOrdinary, 200)); got.GameInfo.Point != 1_000 {
		t.Fatalf("over-cap migration reclaimed or granted XP: %d", got.GameInfo.Point)
	}
}

func TestWorkbookXPMigrationStartupCopiesOnceAndFreshDatabaseStartsEmpty(t *testing.T) {
	at := time.Now()
	store, path := workbookXPLegacyFixture(t, at)
	workbookXPLegacyPoints(t, store, 1, at, 140)
	// A released old database contains neither of the new tables.
	for _, statement := range []string{
		`DROP TABLE player_competitive_experience_buckets`,
		`DROP TABLE player_competitive_experience_migration`,
	} {
		if _, err := store.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		reopened, err := OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := workbookXPUsage64(t, reopened, 1, at, CompetitiveExperienceBucketOrdinary); got != 140 {
			t.Fatalf("startup reset or reimported existing usage: %d", got)
		}
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
	fresh := newRankingTestStore(t)
	saveRankingTestProfile(t, fresh, 1, 1_000, 0)
	for _, bucket := range []string{CompetitiveExperienceBucketOrdinary, CompetitiveExperienceBucketFeatured} {
		award := workbookXPAward(at, bucket, 200)
		if got, err := fresh.PreviewCompetitiveExperienceAward(t.Context(), 1, 300, award); err != nil || got != 200 {
			t.Fatalf("fresh database did not start with empty %s bucket: %d %v", bucket, got, err)
		}
	}
}

func TestWorkbookXPMigrationAcceptsAccountsCreatedAfterTrackingStarted(t *testing.T) {
	at := time.Date(2026, 10, 8, 4, 0, 0, 0, time.UTC)
	store, _ := workbookXPLegacyFixture(t, at)
	if _, err := store.db.Exec(`UPDATE player_ranking_history SET started_utc=? WHERE id=1`, at.Add(-time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE local_players SET created_utc=?`, at.Add(-30*time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	workbookXPLegacyPoints(t, store, 1, at, 140)
	if err := workbookXPMigrateAt(t.Context(), store, at); err != nil {
		t.Fatalf("fully covered new accounts were treated as partial history: %v", err)
	}
	if got := workbookXPUsage64(t, store, 1, at, CompetitiveExperienceBucketOrdinary); got != 140 {
		t.Fatalf("new-account migration lost usage: %d", got)
	}
}

func TestWorkbookXPMigrationBeijingBoundaryReopenAndNextDay(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(2026, 10, 8, 15, 59, 59, 999_999_999, time.UTC),
		time.Date(2026, 10, 8, 16, 0, 0, 0, time.UTC),
	} {
		t.Run(at.Format(time.RFC3339Nano), func(t *testing.T) {
			store, path := workbookXPLegacyFixture(t, at)
			for _, offset := range []int{-1, 0, 1} {
				workbookXPLegacyPoints(t, store, 1, at.AddDate(0, 0, offset), uint64(140+offset))
			}
			if err := workbookXPMigrateAt(t.Context(), store, at); err != nil {
				t.Fatal(err)
			}
			ordinary := workbookXPAward(at, CompetitiveExperienceBucketOrdinary, 200)
			if got := workbookXPGrant(t, store, 1, 1, 40, ordinary); got.GameInfo.Point != 1_040 {
				t.Fatalf("post-migration award: %d", got.GameInfo.Point)
			}
			// Later legacy rewards stay only on the old ledger. Reopening or
			// running normalization tomorrow must never import them again.
			workbookXPLegacyPoints(t, store, 1, at, 999)
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := workbookXPMigrateAt(t.Context(), reopened, at.AddDate(0, 0, 1)); err != nil {
				t.Fatal(err)
			}
			if got := workbookXPUsage64(t, reopened, 1, at, ordinary.Bucket); got != 180 {
				t.Fatalf("restart or next day imported shared usage twice: %d", got)
			}
			for _, offset := range []int{-1, 1} {
				other := ordinary
				other.At = at.AddDate(0, 0, offset)
				if got := workbookXPUsage64(t, reopened, 1, other.At, other.Bucket); got != 0 {
					t.Fatalf("migration copied a different Beijing day: %d", got)
				}
				if got, err := reopened.PreviewCompetitiveExperienceAward(t.Context(), 1, 300, other); err != nil || got != 200 {
					t.Fatalf("different day did not get independent allowance: %d %v", got, err)
				}
			}
			var day, source string
			if err := reopened.db.QueryRow(`SELECT day,source FROM player_competitive_experience_migration WHERE id=1`).Scan(&day, &source); err != nil || day != at.In(rankingLocation).Format("2006-01-02") || source != "player_daily_increases.points" {
				t.Fatalf("durable cutover marker changed: %q %q %v", day, source, err)
			}
		})
	}
}

func TestWorkbookXPMigrationRejectsUnreliableHistoryAndUnmarkedBuckets(t *testing.T) {
	for _, broken := range []string{"source_table", "source_trigger", "coverage_row", "partial_day", "bad_integer", "unmarked_bucket"} {
		t.Run(broken, func(t *testing.T) {
			at := time.Now()
			store, _ := workbookXPLegacyFixture(t, at)
			workbookXPLegacyPoints(t, store, 1, at, 140)
			var statement string
			switch broken {
			case "source_table":
				statement = `DROP TABLE player_daily_increases`
			case "source_trigger":
				statement = `DROP TRIGGER player_ranking_committed_increase`
			case "coverage_row":
				statement = `DELETE FROM player_ranking_history`
			case "partial_day":
				local := at.In(rankingLocation)
				partial := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 1, rankingLocation)
				if _, err := store.db.Exec(`UPDATE player_ranking_history SET started_utc=? WHERE id=1`, partial.UTC().Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
			case "bad_integer":
				statement = `UPDATE player_daily_increases SET points=1.5 WHERE uin=1`
			case "unmarked_bucket":
				statement = `INSERT INTO player_competitive_experience_buckets(uin,day,bucket,points) VALUES(1,'2026-10-08','ordinary',3)`
			}
			if statement != "" {
				if _, err := store.db.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			// Use the actual startup normalizer, including its IF NOT EXISTS
			// source creation, to ensure missing history cannot become zero.
			if err := store.normalizeRankings(t.Context()); !errors.Is(err, ErrCompetitiveExperienceMigrationUnavailable) {
				t.Fatalf("unreliable %s history silently enabled fresh allowance: %v", broken, err)
			}
			var markers int
			if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_competitive_experience_migration`).Scan(&markers); err != nil || markers != 0 {
				t.Fatalf("failed migration committed marker: %d %v", markers, err)
			}
		})
	}
}

func TestWorkbookXPMigrationRollsBackCopyWithMarkerFailure(t *testing.T) {
	at := time.Now()
	store, _ := workbookXPLegacyFixture(t, at)
	workbookXPLegacyPoints(t, store, 1, at, 140)
	if _, err := store.db.Exec(`CREATE TRIGGER workbook_xp_migration_fail BEFORE INSERT ON player_competitive_experience_migration BEGIN SELECT RAISE(ABORT,'marker fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := workbookXPMigrateAt(t.Context(), store, at); err == nil {
		t.Fatal("injected marker failure succeeded")
	}
	if got := workbookXPUsage64(t, store, 1, at, CompetitiveExperienceBucketOrdinary); got != 0 {
		t.Fatalf("failed migration leaked carryover without marker: %d", got)
	}
	if _, err := store.db.Exec(`DROP TRIGGER workbook_xp_migration_fail`); err != nil {
		t.Fatal(err)
	}
	if err := workbookXPMigrateAt(t.Context(), store, at); err != nil {
		t.Fatal(err)
	}
	if got := workbookXPUsage64(t, store, 1, at, CompetitiveExperienceBucketOrdinary); got != 140 {
		t.Fatalf("migration retry duplicated or lost usage: %d", got)
	}
}

func TestWorkbookXPMigrationSerializesNewSettlementAndFailsClosedBeforeCutover(t *testing.T) {
	at := time.Now()
	store, path := workbookXPLegacyFixture(t, at)
	workbookXPLegacyPoints(t, store, 1, at, 140)
	// Open the second connection directly so this fixture can hold the
	// pre-startup state; OpenPlayerStore would itself finish the migration.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		t.Fatal(err)
	}
	actor := &PlayerStore{db: db}
	profile, revision, err := store.LoadCompetitiveSettlementProfile(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Point += 100
	award := workbookXPAward(at, CompetitiveExperienceBucketOrdinary, 200)
	profiles := map[uint32]game.PlayerProfile{1: profile}
	stages := map[uint32]uint32{1: 1}
	awards := map[uint32]CompetitiveExperienceAward{1: award}
	revisions := map[uint32]uint64{1: revision}
	nonce := strings.Repeat("f", 32)
	for _, requested := range []uint32{0, 100} {
		if _, err := actor.PreviewCompetitiveExperienceAward(t.Context(), 1, requested, award); !errors.Is(err, ErrCompetitiveExperienceMigrationUnavailable) {
			t.Fatalf("unmigrated preview allowed a new bucket: %v", err)
		}
	}
	if _, err := actor.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, awards, revisions); !errors.Is(err, ErrCompetitiveExperienceMigrationUnavailable) {
		t.Fatalf("unmigrated settlement was accepted: %v", err)
	}
	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM player_match_reward_events`).Scan(&events); err != nil || events != 0 {
		t.Fatalf("pre-cutover failure consumed its event: %d %v", events, err)
	}
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := ensureCompetitiveExperienceBuckets(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	if err := migrateLegacyCompetitiveExperienceTx(t.Context(), tx, at); err != nil {
		t.Fatal(err)
	}
	// A WAL reader must not see a success marker before the copied amount is
	// committed. A writer started now must serialize after the same boundary.
	if _, err := actor.PreviewCompetitiveExperienceAward(t.Context(), 1, 100, award); !errors.Is(err, ErrCompetitiveExperienceMigrationUnavailable) {
		t.Fatalf("uncommitted migration became visible: %v", err)
	}
	started, finished := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		applied, err := actor.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, awards, revisions)
		if err == nil && applied[1] != 60 {
			err = errors.New("concurrent award ignored inherited usage")
		}
		finished <- err
	}()
	<-started
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if err := workbookXPMigrateAt(t.Context(), actor, at); err != nil {
		t.Fatal(err)
	}
	if got := workbookXPUsage64(t, store, 1, at, award.Bucket); got != 200 {
		t.Fatalf("serialized migration+award lost or duplicated usage: %d", got)
	}
	if _, err := actor.SaveCompetitiveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, awards, revisions); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("cutover weakened durable replay protection: %v", err)
	}
}
