package persistence

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func updateRankingAt(t *testing.T, store *PlayerStore, tx *sql.Tx, uin uint32, points, courage int64, at time.Time) {
	t.Helper()
	profile, err := store.Load(t.Context(), uin)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Point = uint32(int64(profile.GameInfo.Point) + points)
	profile.GameInfo.ExtPoint = int64(int64(profile.GameInfo.ExtPoint) + courage)
	profile.GameInfo = profile.GameInfo.WithDegreeDerivedFromPoints()
	encoded, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if tx != nil {
		_, err = tx.ExecContext(t.Context(), `UPDATE local_players SET profile_json=?, updated_utc=? WHERE uin=?`, string(encoded), at.UTC().Format(time.RFC3339Nano), uin)
	} else {
		_, err = store.db.ExecContext(t.Context(), `UPDATE local_players SET profile_json=?, updated_utc=? WHERE uin=?`, string(encoded), at.UTC().Format(time.RFC3339Nano), uin)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestHourlyBaseRankingCorrectionKeepsOtherUpdatesInSameSecond(t *testing.T) {
	store := newRankingTestStore(t)
	before := saveRankingTestProfile(t, store, 1000001, 1000, 1000)
	at := time.Date(2026, 10, 2, 12, 30, 0, 0, time.UTC)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',1600,'$.game_info.extended_points',1900),updated_utc=? WHERE uin=1000001`, at.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	after := before.GameInfo
	after.Point, after.ExtPoint = 1600, 1900
	if err = correctRecentBaseRankingTx(t.Context(), tx, 1000001, at, before.GameInfo, after, BaseRankingChange{Points: 100, Courage: 200}); err != nil {
		t.Fatal(err)
	}
	// Another update in the same second must survive the reward's correction.
	if _, err = tx.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',1607),updated_utc=? WHERE uin=1000001`, at.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	result, err := store.PlayerRankings(t.Context(), at.Add(time.Minute), 100)
	if err != nil {
		t.Fatal(err)
	}
	hour := result.Hourly[len(result.Hourly)-1]
	if result.RecentRankingBasis != "base" || hour.Points[0].Change != 107 || hour.Courage[0].Change != 200 {
		t.Fatalf("wrong base hour: %+v", hour)
	}
	stored, err := store.Load(t.Context(), 1000001)
	if err != nil || stored.GameInfo.Point != 1607 || stored.GameInfo.ExtPoint != 1900 {
		t.Fatalf("ranking changed actual awards: %+v %v", stored.GameInfo, err)
	}
	var actualPoints, actualCourage int
	if err = store.db.QueryRow(`SELECT SUM(points),SUM(courage) FROM player_daily_increases WHERE uin=1000001`).Scan(&actualPoints, &actualCourage); err != nil || actualPoints != 607 || actualCourage != 900 {
		t.Fatalf("daily actual increases changed: %d/%d %v", actualPoints, actualCourage, err)
	}
}

func TestBaseRankingBatchReplayAndFailureAreAtomic(t *testing.T) {
	store := newRankingTestStore(t)
	first := saveRankingTestProfile(t, store, 1000001, 1000, 1000)
	second := saveRankingTestProfile(t, store, 1000002, 1000, 1000)
	first.GameInfo.Point += 600
	second.GameInfo.Point += 600
	profiles := map[uint32]game.PlayerProfile{1000001: first, 1000002: second}
	stages := map[uint32]uint32{1000001: 11, 1000002: 11}
	bases := map[uint32]BaseRankingChange{1000001: {Points: 100}, 1000002: {Points: 100}}
	nonce := strings.Repeat("a", 32)
	if _, err := store.db.Exec(`CREATE TRIGGER reject_base_batch BEFORE UPDATE ON local_players WHEN NEW.uin=1000002 BEGIN SELECT RAISE(ABORT,'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, bases); err == nil {
		t.Fatal("failed batch succeeded")
	}
	var rows int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_recent_base_changes`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("failed batch left ranking rows: %d %v", rows, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER reject_base_batch`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, bases); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMatchProfilesWithPetGrowth(t.Context(), profiles, nil, stages, nonce, bases); !errors.Is(err, ErrMatchSettlementAlreadyApplied) {
		t.Fatalf("replay: %v", err)
	}
	var points int
	if err := store.db.QueryRow(`SELECT SUM(points_change) FROM player_recent_base_changes`).Scan(&points); err != nil || points != 200 {
		t.Fatalf("base credits after retry/replay=%d %v", points, err)
	}
}

func TestHourlyBaseRankingUpgradePreservesLegacyHistory(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 1000, 1000)
	for _, statement := range []string{
		`DROP TRIGGER player_recent_base_committed_change`,
		`DROP TABLE player_recent_base_changes`,
		`DROP TABLE player_recent_base_history`,
		`CREATE TABLE player_recent_increases(recorded_unix INTEGER,uin INTEGER,points_change INTEGER,courage_change INTEGER)`,
		`INSERT INTO player_recent_increases VALUES(1,1000001,900,800)`,
		`CREATE TRIGGER player_recent_committed_change AFTER UPDATE ON local_players BEGIN INSERT INTO player_recent_increases VALUES(2,NEW.uin,99,99); END`,
	} {
		if _, err := store.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.normalizeRankings(t.Context()); err != nil {
		t.Fatal(err)
	}
	profile, err := store.Load(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	profile.GameInfo.Point += 5
	if err = store.Save(t.Context(), 1000001, profile); err != nil {
		t.Fatal(err)
	}
	var oldRows, newPoints int
	if err = store.db.QueryRow(`SELECT COUNT(*) FROM player_recent_increases`).Scan(&oldRows); err != nil || oldRows != 1 {
		t.Fatalf("legacy history modified=%d %v", oldRows, err)
	}
	if err = store.db.QueryRow(`SELECT SUM(points_change) FROM player_recent_base_changes`).Scan(&newPoints); err != nil || newPoints != 5 {
		t.Fatalf("legacy boosted score leaked into base history=%d %v", newPoints, err)
	}
	result, err := store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 100)
	if err != nil || result.RecentHistoryAvailable {
		t.Fatalf("upgraded history falsely complete: %+v %v", result, err)
	}
}

func TestAdventureLedgerUpgradeRetainsUnknownLegacyBaseAndAcceptsNewBase(t *testing.T) {
	store := newRankingTestStore(t)
	if _, err := store.db.Exec(`ALTER TABLE adventure_reward_ledger DROP COLUMN ranking_base_courage`); err != nil {
		t.Fatal(err)
	}
	if err := store.normalizeAdventureRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
	nonce := strings.Repeat("b", 32)
	if err := store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 1, GameID: 2, BaseCourage: 900}}); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingAdventureRewards(t.Context(), nonce, 2)
	if err != nil || len(pending) != 1 || pending[0].RankingBaseCourage != nil {
		t.Fatalf("unknown historical base invented: %+v %v", pending, err)
	}
	base := uint32(0) // a known zero must survive SQLite separately from NULL.
	if err = store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 2, GameID: 3, BaseCourage: 0, RankingBaseCourage: &base}}); err != nil {
		t.Fatal(err)
	}
	pending, err = store.PendingAdventureRewards(t.Context(), nonce, 3)
	if err != nil || len(pending) != 1 || pending[0].RankingBaseCourage == nil || *pending[0].RankingBaseCourage != 0 {
		t.Fatalf("known zero base lost: %+v %v", pending, err)
	}
	if err = store.normalizeAdventureRewards(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestHourlyRankingsKeepFractionalUpdatesInTheirActualHour(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 1000, 1000)
	end := time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC)
	boundary := end.Add(-time.Hour)
	if _, err := store.db.Exec(`UPDATE player_recent_base_history SET started_utc=?,last_pruned_unix=?`, end.Add(-48*time.Hour).Format(time.RFC3339), end.Unix()); err != nil {
		t.Fatal(err)
	}
	// SQLite's fractional datetime parser rounds near .999999 to the next
	// second. Truncate the stored UTC timestamp before converting to seconds.
	updateRankingAt(t, store, nil, 1000001, 11, 22, boundary.Add(-time.Nanosecond))
	updateRankingAt(t, store, nil, 1000001, 33, 44, boundary.Add(time.Nanosecond))
	result, err := store.PlayerRankings(t.Context(), end, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hourly) != 24 || result.Hourly[22].Points[0].Change != 11 || result.Hourly[23].Points[0].Change != 33 || result.Hourly[22].Courage[0].Change != 22 || result.Hourly[23].Courage[0].Change != 44 {
		t.Fatalf("hour boundary drift: %+v", result.Hourly)
	}
}

func TestHourlyRankingsSeparateHoursAndIncludeActualDecreases(t *testing.T) {
	store := newRankingTestStore(t)
	for _, uin := range []uint32{1000001, 1000002, 1000003} {
		saveRankingTestProfile(t, store, uin, 1000, 1000)
	}
	end := time.Date(2026, 10, 2, 14, 30, 0, 0, time.UTC)
	start := end.Add(-24 * time.Hour)
	if _, err := store.db.Exec(`UPDATE player_recent_base_history SET started_utc=?,last_pruned_unix=?`, start.Add(-time.Second).Format(time.RFC3339), end.Unix()); err != nil {
		t.Fatal(err)
	}
	updateRankingAt(t, store, nil, 1000001, 7, 7, start.Add(-time.Second)) // excluded, despite appearing in yesterday
	updateRankingAt(t, store, nil, 1000001, 20, 100, start)
	updateRankingAt(t, store, nil, 1000001, 0, -10, start.Add(10*time.Minute))
	hour2 := start.Truncate(time.Hour).Add(time.Hour)
	updateRankingAt(t, store, nil, 1000001, 30, 4, hour2)
	updateRankingAt(t, store, nil, 1000001, -5, 0, hour2.Add(10*time.Minute))
	updateRankingAt(t, store, nil, 1000002, 25, 8, hour2.Add(10*time.Minute))
	updateRankingAt(t, store, nil, 1000003, -3, -6, hour2.Add(10*time.Minute))
	updateRankingAt(t, store, nil, 1000001, 500, 500, end) // unfinished end-second is excluded
	result, err := store.PlayerRankings(t.Context(), end, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hourly) != 25 || !result.RecentHistoryAvailable || result.RecentStartUTC != start.Format(time.RFC3339) || result.RecentEndUTC != end.Format(time.RFC3339) {
		t.Fatalf("hour boundaries/coverage=%+v", result)
	}
	first, second := result.Hourly[0], result.Hourly[1]
	if first.StartUTC != start.Format(time.RFC3339) || first.EndUTC != hour2.Format(time.RFC3339) || len(first.Points) != 1 || first.Points[0].Change != 20 || first.Courage[0].Change != 90 {
		t.Fatalf("first partial hour=%+v", first)
	}
	if len(second.Points) != 3 || second.Points[0].UIN != 1000001 || second.Points[0].Change != 25 || second.Points[1].UIN != 1000002 || second.Points[2].Change != -3 {
		t.Fatalf("hour tie/decrease/order=%+v", second.Points)
	}
	if second.Courage[0].UIN != 1000002 || second.Courage[0].Change != 8 || second.Courage[2].Change != -6 {
		t.Fatalf("courage hour=%+v", second.Courage)
	}
	for _, hour := range result.Hourly[2:] {
		if len(hour.Points) != 0 || len(hour.Courage) != 0 {
			t.Fatalf("earnings leaked into another hour: %+v", hour)
		}
	}
	limited, err := store.PlayerRankings(t.Context(), end, 1)
	if err != nil || len(limited.Hourly[1].Points) != 1 || limited.Hourly[1].Points[0].UIN != 1000001 {
		t.Fatalf("hour limit=%+v %v", limited.Hourly, err)
	}
	// Failed profile writes roll back their hourly counters as well.
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Do not read via store.Load while a write transaction occupies the connection.
	if _, err = tx.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',2000),updated_utc=? WHERE uin=1000002`, hour2.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	after, err := store.PlayerRankings(t.Context(), end, 100)
	if err != nil || after.Hourly[1].Points[1].Change != 25 {
		t.Fatalf("rollback changed ranking=%+v %v", after.Hourly[1], err)
	}
	if deleted, err := store.Delete(t.Context(), 1000001); err != nil || !deleted {
		t.Fatal(err)
	}
	after, err = store.PlayerRankings(t.Context(), end, 100)
	if err != nil || len(after.Hourly[0].Points) != 0 || after.Hourly[1].Points[0].UIN != 1000002 {
		t.Fatalf("deleted account remained=%+v %v", after.Hourly, err)
	}
}

func TestHourlyRankingsDoNotInventHistoryAndPruneOldBuckets(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1000001, 1000, 1000)
	end := time.Now().UTC().Truncate(time.Second)
	initial, err := store.PlayerRankings(t.Context(), end, 100)
	if err != nil || initial.RecentHistoryAvailable {
		t.Fatalf("new history=%+v %v", initial, err)
	}
	for _, hour := range initial.Hourly {
		if hour.HistoryAvailable || len(hour.Points) != 0 || len(hour.Courage) != 0 {
			t.Fatalf("invented seed/hour history=%+v", hour)
		}
	}
	if _, err := store.db.Exec(`INSERT INTO player_recent_base_changes(recorded_unix,uin,points_change,courage_change) VALUES(?,1000001,5,6),(?,1000001,7,8)`, end.Add(-50*time.Hour).Unix(), end.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE player_recent_base_history SET last_pruned_unix=?`, end.Add(-2*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	updateRankingAt(t, store, nil, 1000001, 1, 2, end)
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_recent_base_changes`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("pruned buckets=%d %v", count, err)
	}
	// Repeated unchanged saves at another timestamp earn no additional credit.
	updateRankingAt(t, store, nil, 1000001, 0, 0, end.Add(time.Second))
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM player_recent_base_changes`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("duplicate buckets=%d %v", count, err)
	}
	marker := initial.RecentHistoryStartedUTC
	if err := store.normalizeRankings(t.Context()); err != nil {
		t.Fatal(err)
	}
	after, err := store.PlayerRankings(t.Context(), end.Add(time.Second), 100)
	if err != nil || after.RecentHistoryStartedUTC != marker {
		t.Fatalf("coverage marker reset=%+v %v", after, err)
	}
}
