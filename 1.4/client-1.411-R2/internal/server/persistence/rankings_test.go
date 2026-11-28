package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func newRankingTestStore(t *testing.T) *PlayerStore {
	t.Helper()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func saveRankingTestProfile(t *testing.T, store *PlayerStore, uin uint32, points, courage uint32) game.PlayerProfile {
	t.Helper()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point = points
	profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
	profile.GameInfo.ExtPoint = int64(courage)
	if err := store.Save(context.Background(), uin, profile); err != nil {
		t.Fatal(err)
	}
	return profile
}

func rankingTomorrow(t *testing.T, store *PlayerStore) PlayerRankings {
	t.Helper()
	result, err := store.PlayerRankings(context.Background(), time.Now().AddDate(0, 0, 1), 100)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPlayerRankingsUsesAdventureProgressAndCommittedPositiveIncreases(t *testing.T) {
	store := newRankingTestStore(t)
	// Registration/seed values affect the current adventure board, but do not
	// earn daily credit. Competitive Degree must not order the adventure board.
	saveRankingTestProfile(t, store, 1000003, 1_000_000, 572)
	saveRankingTestProfile(t, store, 1000002, 10, 573)
	saveRankingTestProfile(t, store, 1000001, 10, 573)
	initial := rankingTomorrow(t, store)
	if len(initial.YesterdayPoints) != 0 || len(initial.YesterdayCourage) != 0 {
		t.Fatalf("initial balances appeared as earnings: %+v", initial)
	}
	if len(initial.Adventure) != 3 || initial.Adventure[0].UIN != 1000001 || initial.Adventure[0].AdventureLevel != 1 || initial.Adventure[1].UIN != 1000002 || initial.Adventure[2].AdventureLevel != 0 {
		t.Fatalf("adventure ordering/levels = %+v", initial.Adventure)
	}
	// Absolute saves, including GM increases, use the same transaction boundary.
	saveRankingTestProfile(t, store, 1000001, 30, 603) // +20/+30
	saveRankingTestProfile(t, store, 1000001, 30, 603) // repeat: +0/+0
	saveRankingTestProfile(t, store, 1000001, 5, 500)  // decreases do not subtract
	saveRankingTestProfile(t, store, 1000001, 15, 510) // +10/+10, cumulative +30/+40
	saveRankingTestProfile(t, store, 1000002, 40, 613) // +30/+40: deterministic tie
	for range 2 {
		result := rankingTomorrow(t, store)
		if len(result.YesterdayPoints) != 2 || len(result.YesterdayCourage) != 2 || result.YesterdayPoints[0].UIN != 1000001 || result.YesterdayPoints[1].UIN != 1000002 || result.YesterdayPoints[0].Increase != 30 || result.YesterdayCourage[0].Increase != 40 {
			t.Fatalf("positive earnings/order = %+v", result)
		}
		if result.YesterdayPoints[0].Points != 15 || result.YesterdayCourage[0].AdventurePoints != 510 {
			t.Fatal("daily earnings were replaced by the current balance")
		}
	}
	deleted, err := store.Delete(context.Background(), 1000001)
	if err != nil || !deleted {
		t.Fatalf("delete account = %t, %v", deleted, err)
	}
	result := rankingTomorrow(t, store)
	if len(result.YesterdayPoints) != 1 || result.YesterdayPoints[0].UIN != 1000002 || result.YesterdayPoints[0].Rank != 1 {
		t.Fatalf("deleted account remained in board: %+v", result.YesterdayPoints)
	}
	var remaining int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_daily_increases WHERE uin = 1000001`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("deleted daily rows = %d, %v", remaining, err)
	}
}

func TestPlayerRankingsFollowsUTC8MidnightAndDistinguishesCoverage(t *testing.T) {
	store := newRankingTestStore(t)
	profile := saveRankingTestProfile(t, store, 1000001, 0, 0)
	ctx := context.Background()
	// Exercise the real SQLite trigger with precise timestamp fixtures. 16:00
	// UTC is the task/calendar boundary even on a host using a different zone.
	at := time.Date(2026, 9, 30, 15, 59, 59, 999999999, time.UTC)
	writeAt := func(points, courage uint32, when time.Time) {
		t.Helper()
		profile.GameInfo.Point, profile.GameInfo.ExtPoint = points, int64(courage)
		profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
		encoded, err := json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.db.ExecContext(ctx, `UPDATE local_players SET profile_json = ?, updated_utc = ? WHERE uin = ?`, string(encoded), when.UTC().Format(time.RFC3339Nano), 1000001); err != nil {
			t.Fatal(err)
		}
	}
	writeAt(10, 20, at)
	writeAt(40, 60, at.Add(time.Nanosecond))
	// Before UTC+8 midnight, yesterday is Sep 29; after it, Sep 30.
	before, err := store.PlayerRankings(ctx, at, 10)
	if err != nil || before.Date != "2026-09-29" || len(before.YesterdayPoints) != 0 {
		t.Fatalf("pre-midnight board = %+v, %v", before, err)
	}
	if _, err := store.db.Exec(`UPDATE player_ranking_history SET started_utc = ? WHERE id = 1`, "2026-09-29T16:00:00Z"); err != nil {
		t.Fatal(err)
	}
	after, err := store.PlayerRankings(ctx, at.Add(time.Nanosecond), 10)
	if err != nil || after.Date != "2026-09-30" || after.Timezone != RankingTimezone || !after.HistoryAvailable || len(after.YesterdayPoints) != 1 || after.YesterdayPoints[0].Increase != 10 || after.YesterdayCourage[0].Increase != 20 {
		t.Fatalf("post-midnight board = %+v, %v", after, err)
	}
	// Starting one nanosecond after a day's beginning is explicitly partial.
	if _, err := store.db.Exec(`UPDATE player_ranking_history SET started_utc = ? WHERE id = 1`, "2026-09-29T16:00:00.000000001Z"); err != nil {
		t.Fatal(err)
	}
	partial, err := store.PlayerRankings(ctx, at.Add(time.Nanosecond), 10)
	if err != nil || partial.HistoryAvailable || len(partial.YesterdayPoints) != 1 {
		t.Fatalf("partial coverage = %+v, %v", partial, err)
	}
	nextDay, err := store.PlayerRankings(ctx, at.AddDate(0, 0, 1).Add(time.Nanosecond), 10)
	if err != nil || nextDay.Date != "2026-10-01" || !nextDay.HistoryAvailable || nextDay.YesterdayPoints[0].Increase != 30 || nextDay.YesterdayCourage[0].Increase != 40 {
		t.Fatalf("next day board = %+v, %v", nextDay, err)
	}
}

func TestPlayerRankingsRollsBackFailedBatchAndDeduplicatesMatchSettlement(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := context.Background()
	first := saveRankingTestProfile(t, store, 1000001, 0, 0)
	second := saveRankingTestProfile(t, store, 1000002, 0, 0)
	// The first UPDATE fires the trigger, then the second profile is rejected
	// inside the same transaction. Neither profile nor earnings may leak.
	if _, err := store.db.Exec(`CREATE TRIGGER ranking_test_reject_second BEFORE UPDATE ON local_players
		WHEN NEW.uin = 1000002 BEGIN SELECT RAISE(ABORT, 'test batch failure'); END`); err != nil {
		t.Fatal(err)
	}
	first.GameInfo.Point, first.GameInfo.ExtPoint = 100, 200
	second.GameInfo.Point, second.GameInfo.ExtPoint = 300, 400
	profiles := map[uint32]game.PlayerProfile{1000001: first, 1000002: second}
	stages := map[uint32]uint32{1000001: 42, 1000002: 42}
	const nonce = "00112233445566778899aabbccddeeff"
	if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, nil, stages, nonce); err == nil {
		t.Fatal("failed batch was accepted")
	}
	if result := rankingTomorrow(t, store); len(result.YesterdayPoints) != 0 || len(result.YesterdayCourage) != 0 {
		t.Fatalf("rolled-back batch credited rankings: %+v", result)
	}
	if persisted, err := store.Load(ctx, 1000001); err != nil || persisted.GameInfo.Point != 0 {
		t.Fatalf("rolled-back first profile points = %d, %v", persisted.GameInfo.Point, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER ranking_test_reject_second`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, nil, stages, nonce); err != nil {
		t.Fatal(err)
	}
	// A retry after a successful settlement must not change ranking totals.
	if err := store.SaveMatchProfilesWithPetGrowth(ctx, profiles, nil, stages, nonce); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("match retry = %v", err)
	}
	result := rankingTomorrow(t, store)
	if len(result.YesterdayPoints) != 2 || result.YesterdayPoints[0].Increase != 300 || result.YesterdayPoints[1].Increase != 100 || result.YesterdayCourage[0].Increase != 400 {
		t.Fatalf("successful batch/retry totals = %+v", result)
	}
}

func TestPlayerRankingsIncludesTaskRewardsOnceAndUsesAppliedCap(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := context.Background()
	const uin = 1000001
	saveRankingTestProfile(t, store, uin, game.MaxPlayerExperience-7, 0)
	day := time.Now().In(rankingLocation).Format("2006-01-02")
	if _, err := store.EnsureDailyTasks(ctx, uin, day, []TaskSeed{{TaskID: 1, ProgressSlots: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateDailyTasks(ctx, uin, day, func(rows []TaskRecord) error { rows[0].State = TaskStateCompleted; return nil }); err != nil {
		t.Fatal(err)
	}
	if profile, err := store.ClaimTask(ctx, uin, day, 1, TaskReward{Points: 100}); err != nil || profile.GameInfo.Point != game.MaxPlayerExperience {
		t.Fatalf("task reward = %d, %v", profile.GameInfo.Point, err)
	}
	if _, err := store.ClaimTask(ctx, uin, day, 1, TaskReward{Points: 100}); err == nil {
		t.Fatal("task retry was accepted")
	}
	result := rankingTomorrow(t, store)
	if len(result.YesterdayPoints) != 1 || result.YesterdayPoints[0].Increase != 7 || len(result.YesterdayCourage) != 0 {
		t.Fatalf("task applied increase/cap = %+v", result)
	}
}

func TestPlayerRankingsKeeps64BitDailyTotals(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 0, 0)
	for range 20 {
		saveRankingTestProfile(t, store, 1000001, 300_000_000, 300_000_000)
		saveRankingTestProfile(t, store, 1000001, 0, 0)
	}
	result := rankingTomorrow(t, store)
	if result.YesterdayPoints[0].Increase != 6_000_000_000 || result.YesterdayCourage[0].Increase != 6_000_000_000 {
		t.Fatalf("64-bit daily totals = %+v", result)
	}
}

func TestPlayerRankingsMigrationDoesNotInventLegacyHistoryAndSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point, profile.GameInfo.ExtPoint = 1000, 5200000
	encoded, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`CREATE TABLE local_players(uin INTEGER PRIMARY KEY, profile_json TEXT NOT NULL, created_utc TEXT NOT NULL, updated_utc TEXT NOT NULL)`,
		`CREATE TABLE player_daily_points(uin INTEGER NOT NULL, day TEXT NOT NULL, points INTEGER NOT NULL, PRIMARY KEY(uin, day))`,
	} {
		if _, err = db.Exec(statement); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(`INSERT INTO local_players VALUES(1000001, ?, ?, ?)`, string(encoded), "2026-09-01T00:00:00Z", "2026-09-01T00:00:00Z"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	day := time.Now().In(rankingLocation).AddDate(0, 0, -1).Format("2006-01-02")
	if _, err = db.Exec(`INSERT INTO player_daily_points VALUES(1000001, ?, 99999)`, day); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	old, err := store.PlayerRankings(ctx, time.Now(), 100)
	if err != nil || old.HistoryAvailable || len(old.YesterdayPoints) != 0 || len(old.YesterdayCourage) != 0 || old.Adventure[0].AdventurePoints != 5200000 {
		store.Close()
		t.Fatalf("legacy history was invented: %+v, %v", old, err)
	}
	var cutoverDay string
	if err := store.db.QueryRow(`SELECT day FROM player_competitive_experience_migration WHERE id=1`).Scan(&cutoverDay); err != nil {
		t.Fatal(err)
	}
	cutoverAt, err := time.ParseInLocation("2006-01-02", cutoverDay, rankingLocation)
	if err != nil {
		t.Fatal(err)
	}
	award := CompetitiveExperienceAward{At: cutoverAt, Bucket: CompetitiveExperienceBucketOrdinary, Limit: 200_000}
	if got, err := store.PreviewCompetitiveExperienceAward(ctx, 1000001, 100, award); err != nil || got != 0 {
		t.Fatalf("unknown legacy earnings must reserve only the cutover ordinary allowance: %d %v", got, err)
	}
	award.Bucket = CompetitiveExperienceBucketFeatured
	if got, err := store.PreviewCompetitiveExperienceAward(ctx, 1000001, 100, award); err != nil || got != 100 {
		t.Fatalf("ordinary legacy hold consumed the independent featured allowance: %d %v", got, err)
	}
	award.Bucket, award.At = CompetitiveExperienceBucketOrdinary, cutoverAt.AddDate(0, 0, 1)
	if got, err := store.PreviewCompetitiveExperienceAward(ctx, 1000001, 100, award); err != nil || got != 100 {
		t.Fatalf("legacy hold persisted beyond the cutover day: %d %v", got, err)
	}
	profile.GameInfo.Point += 50
	profile.GameInfo.ExtPoint += 70
	if err = store.Save(ctx, 1000001, profile); err != nil {
		store.Close()
		t.Fatal(err)
	}
	// Compare the same rolling window across the restart, even if the wall
	// clock crosses a second (or calendar) boundary while reopening the store.
	queryTime := time.Now().AddDate(0, 0, 1)
	partial, err := store.PlayerRankings(ctx, queryTime, 100)
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	if partial.HistoryAvailable || len(partial.YesterdayPoints) != 1 || len(partial.YesterdayCourage) != 1 || partial.YesterdayPoints[0].Increase != 50 || partial.YesterdayCourage[0].Increase != 70 {
		store.Close()
		t.Fatalf("first recording day = %+v", partial)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reopened, err := store.PlayerRankings(ctx, queryTime, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reopened, partial) {
		t.Fatalf("restart changed marker/totals: before=%+v after=%+v", partial, reopened)
	}
	// A fully recorded subsequent day may be empty without lacking coverage.
	complete, err := store.PlayerRankings(ctx, queryTime.AddDate(0, 0, 1), 100)
	if err != nil || !complete.HistoryAvailable || len(complete.YesterdayPoints) != 0 {
		t.Fatalf("complete empty day = %+v, %v", complete, err)
	}
}

func TestPlayerRankingsFixedQuerySurvivesRestartAcrossRollingSecondBoundary(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	saveRankingTestProfile(t, store, 1000001, 1000, 2000)
	start := time.Date(2026, 10, 2, 12, 30, 0, 0, time.UTC)
	started := start.Add(500 * time.Millisecond).Format(time.RFC3339Nano)
	if _, err := store.db.ExecContext(ctx, `UPDATE player_ranking_history SET started_utc = ? WHERE id = 1`, started); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE player_recent_base_history SET started_utc = ?, last_pruned_unix = ? WHERE id = 1`, started, start.Unix()); err != nil {
		t.Fatal(err)
	}
	updateRankingAt(t, store, nil, 1000001, 50, 70, start.Add(750*time.Millisecond))
	// One nanosecond advances the truncated rolling start by a full second:
	// the recorded change drops out and the partial history becomes complete.
	// Use fixed instants rather than sleeps or the host's current clock.
	boundary := start.Add(24*time.Hour + time.Second)
	queries := []struct {
		name     string
		at       time.Time
		complete bool
	}{
		{"before second boundary", boundary.Add(-time.Nanosecond), false},
		{"at second boundary", boundary, true},
	}
	beforeRestart := make([]PlayerRankings, len(queries))
	for index, query := range queries {
		result, err := store.PlayerRankings(ctx, query.at, 100)
		if err != nil {
			t.Fatal(err)
		}
		end := query.at.Truncate(time.Second)
		if result.RecentStartUTC != end.Add(-24*time.Hour).Format(time.RFC3339) || result.RecentEndUTC != end.Format(time.RFC3339) || result.RecentHistoryAvailable != query.complete || len(result.Hourly) != 25 {
			t.Fatalf("%s: rolling window/coverage = %+v", query.name, result)
		}
		if result.Date != "2026-10-02" || result.HistoryAvailable || result.HistoryStartedUTC != started || result.RecentHistoryStartedUTC != started || len(result.YesterdayPoints) != 1 || len(result.YesterdayCourage) != 1 || result.YesterdayPoints[0].Increase != 50 || result.YesterdayCourage[0].Increase != 70 {
			t.Fatalf("%s: daily history/totals = %+v", query.name, result)
		}
		first := result.Hourly[0]
		if first.StartUTC != result.RecentStartUTC || first.HistoryAvailable != query.complete {
			t.Fatalf("%s: first hourly window/coverage = %+v", query.name, first)
		}
		if !query.complete {
			if len(first.Points) != 1 || len(first.Courage) != 1 || first.Points[0].UIN != 1000001 || first.Courage[0].UIN != 1000001 || first.Points[0].Change != 50 || first.Courage[0].Change != 70 {
				t.Fatalf("%s: first hourly totals = %+v", query.name, first)
			}
		}
		for hour, bucket := range result.Hourly {
			if hour == 0 && !query.complete {
				continue
			}
			if !bucket.HistoryAvailable || len(bucket.Points) != 0 || len(bucket.Courage) != 0 {
				t.Fatalf("%s: expected complete empty hour %d: %+v", query.name, hour, bucket)
			}
		}
		beforeRestart[index] = result
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	store = reopened
	for index, query := range queries {
		result, err := store.PlayerRankings(ctx, query.at, 100)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(result, beforeRestart[index]) {
			t.Fatalf("%s: restart changed fixed-time rankings: before=%+v after=%+v", query.name, beforeRestart[index], result)
		}
	}
}

func TestPlayerRankingsBoundsAndEmptyArrays(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := context.Background()
	for _, limit := range []int{-1, 0, 1, 501} {
		result, err := store.PlayerRankings(ctx, time.Now(), limit)
		if err != nil || result.Adventure == nil || result.YesterdayPoints == nil || result.YesterdayCourage == nil || result.Limit > 500 || result.Limit < 1 {
			t.Fatalf("limit=%d result=%+v err=%v", limit, result, err)
		}
	}
	if _, err := store.PlayerRankings(ctx, time.Time{}, 1); err == nil {
		t.Fatal("zero time accepted")
	}
	var missing *PlayerStore
	if _, err := missing.PlayerRankings(ctx, time.Now(), 1); err == nil {
		t.Fatal("nil store accepted")
	}
}
