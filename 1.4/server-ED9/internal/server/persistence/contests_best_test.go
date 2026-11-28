package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func historicalArchiveFixture(t *testing.T, store *PlayerStore, r contests.Result, elapsed uint32) contests.ArchiveSummary {
	t.Helper()
	archive, err := contests.NewArchive(store.ContestArchiveRoot(), r.ID, r.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err = jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	if err = archive.Event(0, []byte(`{"server_fixture":true}`)); err != nil {
		t.Fatal(err)
	}
	for at := uint32(0); ; {
		if err = archive.Frame(at, encoded.Bytes()); err != nil {
			t.Fatal(err)
		}
		if at == elapsed {
			break
		}
		step := uint32(3000)
		if elapsed-at < step {
			step = elapsed - at
		}
		at += step
	}
	if elapsed == 0 {
		if err = archive.Frame(0, encoded.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := archive.Close(elapsed)
	if err != nil || !summary.VideoComplete {
		t.Fatalf("archive fixture incomplete: %+v %v", summary, err)
	}
	return summary
}

func finishHistoricalFixture(t *testing.T, store *PlayerStore, r contests.Result, finish ContestFinish, recorded bool) contests.Result {
	t.Helper()
	if _, err := store.StartContest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	if recorded {
		ms := finish.RecordingMS
		if ms == 0 {
			ms = finish.ElapsedMS
		}
		summary := historicalArchiveFixture(t, store, r, ms)
		finish.VideoComplete, finish.ArchiveSHA256 = true, summary.SHA256
	}
	r, err := store.FinishContest(t.Context(), r.ID, finish, r.StartedAt.Add(time.Duration(finish.ElapsedMS)*time.Millisecond+time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func readHistoricalBest(t *testing.T, store *PlayerStore, kind contests.Kind, mapID uint32, page int, uin uint32) ContestBestPage {
	t.Helper()
	result, err := store.ContestBestBoard(t.Context(), kind, mapID, page, uin)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func contestTableCount(t *testing.T, store *PlayerStore, table string) int {
	t.Helper()
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestContestBestAcrossDaysMapsPagesAndRestartDoesNotChangeDailyChoiceOrRewards(t *testing.T) {
	store := newRankingTestStore(t)
	ctx := t.Context()
	day := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	first := contests.Result{}
	for i := 1; i <= 12; i++ {
		uin := uint32(1000000 + i)
		saveRankingTestProfile(t, store, uin, 0, 0)
		r := contestFixture(i, uin, contests.Speedrun, day)
		r.RuleVersion = contests.CurrentRuleVersion
		r = finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: uint32(i * 1000), InformationComplete: true}, true)
		if i == 1 {
			first = r
			if err := store.SelectContest(ctx, uin, r.ID, r.FinishedAt); err != nil {
				t.Fatal(err)
			}
		}
	}
	later := contestFixture(20, first.UIN, contests.Speedrun, day.AddDate(0, 0, 1))
	later = finishHistoricalFixture(t, store, later, ContestFinish{Status: "cleared", ElapsedMS: 50000, InformationComplete: true}, true)
	if err := store.SelectContest(ctx, first.UIN, later.ID, later.FinishedAt); err != nil {
		t.Fatal(err)
	}
	otherMap := contestFixture(21, first.UIN, contests.Speedrun, day.AddDate(0, 0, 1).Add(time.Hour))
	otherMap.MapID = 1120
	otherMap = finishHistoricalFixture(t, store, otherMap, ContestFinish{Status: "cleared", ElapsedMS: 1, InformationComplete: true}, true)
	if err := store.SelectContest(ctx, first.UIN, otherMap.ID, otherMap.FinishedAt); err != nil {
		t.Fatal(err)
	}
	if bonus, err := store.ContestCourageBonus(ctx, first.UIN, day.AddDate(0, 0, 1)); err != nil || bonus != 30 {
		t.Fatalf("daily baseline bonus %d %v", bonus, err)
	}
	before := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days"), contestTableCount(t, store, "contest_courage_bonuses")}
	page := readHistoricalBest(t, store, contests.Speedrun, first.MapID, 0, 1000012)
	if page.Total != 12 || len(page.Entries) != 10 || !page.HasMore || page.Entries[0].Result.ID != first.ID || page.Mine.Entry == nil || page.Mine.Entry.Rank != 12 || page.Mine.State != "ranked" {
		t.Fatalf("cross-day page/personal best %+v", page)
	}
	tail := readHistoricalBest(t, store, contests.Speedrun, first.MapID, 1, 1000012)
	if tail.Total != page.Total || len(tail.Entries) != 2 || tail.HasMore || tail.Entries[1].Result.ID != page.Mine.Entry.Result.ID || tail.Entries[1].Rank != page.Mine.Entry.Rank {
		t.Fatalf("page and off-page own rank disagree: first=%+v tail=%+v", page, tail)
	}
	personal := readHistoricalBest(t, store, contests.Speedrun, first.MapID, 0, first.UIN)
	if personal.Mine.Entry == nil || personal.Mine.Entry.Result.ID != first.ID || personal.Mine.Latest == nil || personal.Mine.Latest.ID != later.ID {
		t.Fatalf("worse/new-map result replaced best: %+v", personal.Mine)
	}
	if ownOther := readHistoricalBest(t, store, contests.Speedrun, otherMap.MapID, 0, first.UIN); ownOther.Total != 1 || ownOther.Mine.Entry == nil || ownOther.Mine.Entry.Result.ID != otherMap.ID {
		t.Fatalf("map leaked into different route: %+v", ownOther)
	}
	if id, err := store.ContestSelection(ctx, first.UIN, contests.Speedrun, otherMap.FinishedAt); err != nil || id != otherMap.ID {
		t.Fatalf("historical query overwrote daily selection: %s %v", id, err)
	}
	history, total, err := store.ContestHistoryForMap(ctx, first.UIN, contests.Speedrun, first.MapID, 0)
	if err != nil || total != 2 || len(history) != 2 || history[0].ID != later.ID || history[1].ID != first.ID {
		t.Fatalf("filtered raw history: %+v total=%d err=%v", history, total, err)
	}
	after := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days"), contestTableCount(t, store, "contest_courage_bonuses")}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("read-only history changed raw/daily/rewards: before=%v after=%v", before, after)
	}
	path := filepath.Join(filepath.Dir(store.ContestArchiveRoot()), "players.sqlite")
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got := readHistoricalBest(t, reopened, contests.Speedrun, first.MapID, 1, 1000012)
	if !reflect.DeepEqual(got, tail) {
		t.Fatalf("restart changed historical page/personal rank: before=%+v after=%+v", tail, got)
	}
}

func TestContestBestPendingCandidateCannotSwallowSamePlayersFormalFallback(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	old := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 10000, InformationComplete: true}, true)
	pending := finishHistoricalFixture(t, store, contestFixture(2, uin, contests.Speedrun, now.Add(time.Hour)), ContestFinish{Status: "cleared", ElapsedMS: 5000, InformationComplete: true}, false)
	page := readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Total != 1 || page.Mine.Entry == nil || page.Mine.Entry.Result.ID != old.ID || page.Mine.Entry.Rank != 1 || page.Mine.State != "ranked" || page.Mine.Pending == nil || page.Mine.Pending.ID != pending.ID || len(page.Pending) != 1 || !page.Pending[0].PendingFirstPlace {
		t.Fatalf("missing recording displaced own old formal result: %+v", page)
	}
	incomplete := finishHistoricalFixture(t, store, contestFixture(3, uin, contests.Speedrun, now.Add(2*time.Hour)), ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: false}, true)
	page = readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Mine.Entry.Result.ID != old.ID || page.Mine.Pending.ID != incomplete.ID || page.Mine.PendingState != "incomplete" || page.Mine.State != "ranked" {
		t.Fatalf("incomplete information replaced certified result: %+v", page.Mine)
	}
	if contestTableCount(t, store, "contest_runs") != 3 {
		t.Fatal("best-only storage deleted raw attempts")
	}
}

func TestContestBestRecordedFileCorruptionMissingAndRestorationRetainOwnOldRun(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	old := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 10000, InformationComplete: true}, true)
	faster := finishHistoricalFixture(t, store, contestFixture(2, uin, contests.Speedrun, now.Add(time.Hour)), ContestFinish{Status: "cleared", ElapsedMS: 5000, InformationComplete: true}, true)
	path := filepath.Join(store.ContestArchiveRoot(), faster.ID+".qcr")
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("broken recording"), 0600); err != nil {
		t.Fatal(err)
	}
	page := readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Mine.Entry == nil || page.Mine.Entry.Result.ID != old.ID || page.Mine.Pending == nil || page.Mine.Pending.ID != faster.ID || page.Mine.PendingState != "corrupt_recording" {
		t.Fatalf("broken newer recording lost original champion: %+v", page.Mine)
	}
	if raw, err := store.ContestResult(t.Context(), faster.ID); err != nil || !raw.VideoComplete || raw.ArchiveSHA256 != faster.ArchiveSHA256 {
		t.Fatalf("file diagnosis rewrote immutable raw evidence: %+v %v", raw, err)
	}
	if err = os.WriteFile(path, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	page = readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Mine.Entry.Result.ID != faster.ID || page.Mine.Entry.Result.ReplayState != "verified" || page.Mine.Pending != nil {
		t.Fatalf("restored recording not reconsidered: %+v", page.Mine)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	page = readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Mine.Entry.Result.ID != old.ID || page.Mine.PendingState != "missing_recording" {
		t.Fatalf("deleted recording displaced old result: %+v", page.Mine)
	}
}

func TestContestBestOnlyFirstPlaceRequiresVideoAndInformationFallbackIsIndexed(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	for _, uin := range []uint32{1000001, 1000002} {
		saveRankingTestProfile(t, store, uin, 0, 0)
	}
	leader := finishHistoricalFixture(t, store, contestFixture(1, 1000001, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 5000, InformationComplete: true}, true)
	old := finishHistoricalFixture(t, store, contestFixture(2, 1000002, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 10000, InformationComplete: true}, true)
	pending := finishHistoricalFixture(t, store, contestFixture(3, 1000002, contests.Speedrun, now.Add(time.Hour)), ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true}, false)
	informed := finishHistoricalFixture(t, store, contestFixture(4, 1000002, contests.Speedrun, now.Add(2*time.Hour)), ContestFinish{Status: "cleared", ElapsedMS: 7000, InformationComplete: true}, false)
	page := readHistoricalBest(t, store, contests.Speedrun, leader.MapID, 0, old.UIN)
	if page.Total != 2 || page.Entries[0].Result.ID != leader.ID || page.Mine.Entry == nil || page.Mine.Entry.Rank != 2 || page.Mine.Entry.Result.ID != informed.ID || page.Mine.Pending == nil || page.Mine.Pending.ID != pending.ID {
		t.Fatalf("per-player non-leading information-only fallback changed Rank semantics: %+v", page)
	}
}

func TestContestBestChecksumValidPartialFileCannotCertifyFirstPlace(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	old := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 10000, InformationComplete: true}, true)
	r := contestFixture(2, uin, contests.Speedrun, now.Add(time.Hour))
	if _, err := store.StartContest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	archive, err := contests.NewArchive(store.ContestArchiveRoot(), r.ID, r.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	var jpegBytes bytes.Buffer
	if err = jpeg.Encode(&jpegBytes, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	for _, ms := range []uint32{0, 6000} {
		if err = archive.Frame(ms, jpegBytes.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	summary, err := archive.Close(6000)
	if err != nil || summary.VideoComplete {
		t.Fatalf("partial fixture %+v %v", summary, err)
	}
	// Represent an old inconsistent VideoComplete claim; the immutable hash
	// alone is valid, but six seconds between frames is not complete evidence.
	if _, err = store.FinishContest(t.Context(), r.ID, ContestFinish{Status: "cleared", ElapsedMS: 5000, RecordingMS: 6000, InformationComplete: true, VideoComplete: true, ArchiveSHA256: summary.SHA256}, r.StartedAt.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	page := readHistoricalBest(t, store, contests.Speedrun, old.MapID, 0, uin)
	if page.Mine.Entry == nil || page.Mine.Entry.Result.ID != old.ID || page.Mine.Pending == nil || page.Mine.Pending.ID != r.ID || page.Mine.Pending.ReplayState != "partial" || page.Mine.PendingState != "pending_video" {
		t.Fatalf("partial but checksum-valid archive certified first: %+v", page.Mine)
	}
}

func TestContestBestDamageRetainsFullUint64AndLegalEarlyFinish(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	for _, uin := range []uint32{1000001, 1000002, 1000003} {
		saveRankingTestProfile(t, store, uin, 0, 0)
	}
	r := finishHistoricalFixture(t, store, contestFixture(1, 1000001, contests.Damage, now), ContestFinish{Status: "failed", ElapsedMS: 1000, Damage: uint64(1)<<63 + 1, InformationComplete: true}, true)
	maximum := finishHistoricalFixture(t, store, contestFixture(2, 1000002, contests.Damage, now), ContestFinish{Status: "timeout", ElapsedMS: 300000, Damage: ^uint64(0), InformationComplete: true}, true)
	finishHistoricalFixture(t, store, contestFixture(3, 1000003, contests.Damage, now), ContestFinish{Status: "timeout", ElapsedMS: 300000, Damage: 0, InformationComplete: true}, true)
	page := readHistoricalBest(t, store, contests.Damage, contests.DamageMapID, 0, r.UIN)
	if page.Total != 2 || page.Entries[0].Result.Damage != ^uint64(0) || page.Mine.Entry == nil || page.Mine.Entry.Rank != 2 || page.Mine.Entry.Result.Damage != uint64(1)<<63+1 || page.Mine.Entry.Result.Status != "failed" {
		t.Fatalf("damage was truncated/early finish changed: %+v", page)
	}
	if err := store.SelectContest(t.Context(), maximum.UIN, maximum.ID, maximum.FinishedAt); err != nil {
		t.Fatal(err)
	}
	today, err := store.ContestLeaderboard(t.Context(), maximum.ResultDay, contests.Damage, contests.DamageMapID)
	if err != nil || len(today) != 1 || today[0].Result.Damage != ^uint64(0) {
		t.Fatalf("legacy daily uint64 path regressed: %+v %v", today, err)
	}
	late := contestFixture(4, r.UIN, contests.Damage, now.Add(time.Hour))
	if _, err := store.StartContest(t.Context(), late); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishContest(t.Context(), late.ID, ContestFinish{Status: "timeout", ElapsedMS: 300001, Damage: ^uint64(0), InformationComplete: true}, late.StartedAt.Add(6*time.Minute)); err == nil {
		t.Fatal("post-five-minute damage admitted")
	}
}

func insertHistoricalLegacyTx(t *testing.T, tx *sql.Tx, r contests.Result) {
	t.Helper()
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(`INSERT INTO contest_runs(id,uin,kind,map_id,attempt_day,status,started_utc,result_json,metadata_json) VALUES(?,?,?,?,?,?,?,?,?)`, r.ID, r.UIN, string(r.Kind), r.MapID, ContestDay(r.StartedAt), r.Status, r.StartedAt.UTC().Format(time.RFC3339Nano), string(encoded), string(r.Metadata)); err != nil {
		t.Fatal(err)
	}
}

func TestContestBestLowHPFailedAndUnknownLegacyTierNeverBecomeClear(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	for _, uin := range []uint32{1000001, 1000002, 1000003, 1000004, 1000005} {
		saveRankingTestProfile(t, store, uin, 0, 0)
	}
	var results []contests.Result
	for i, hp := range []uint32{1000, 500, 500} {
		r := lowTierFixture(i+1, uint32(1000001+i), now)
		r.CombatHP = hp
		ms := uint32(1000)
		if i == 1 {
			ms = 9000
		}
		results = append(results, finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: ms, InformationComplete: true}, true))
	}
	failed := lowTierFixture(4, 1000004, now)
	failed.CombatHP = 1
	finishHistoricalFixture(t, store, failed, ContestFinish{Status: "failed", ElapsedMS: 1, InformationComplete: true}, true)
	legacy := contestFixture(5, 1000005, contests.LowTier, now)
	legacy.Status, legacy.FinishedAt, legacy.ElapsedMS, legacy.InformationComplete = "cleared", now.Add(time.Second), 1, true
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	insertHistoricalLegacyTx(t, tx, legacy)
	if err = rebuildContestBestTx(t.Context(), tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	page := readHistoricalBest(t, store, contests.LowTier, results[0].MapID, 0, legacy.UIN)
	if page.Total != 3 || page.Entries[0].Result.UIN != 1000003 || page.Entries[1].Result.UIN != 1000002 || page.Entries[2].Result.UIN != 1000001 || page.Mine.State != "unknown_combat" || page.Mine.Entry != nil || page.Mine.Pending != nil {
		t.Fatalf("low HP ordering/unknown legacy tier: %+v", page)
	}
	failedMine := readHistoricalBest(t, store, contests.LowTier, failed.MapID, 0, failed.UIN)
	if failedMine.Mine.State != "not_cleared" || failedMine.Mine.Entry != nil {
		t.Fatalf("failed low HP run became a clear: %+v", failedMine.Mine)
	}
}

func TestContestBestMigrationIsIdempotentAndKeepsRawSelectionsRewardsAndUnknownVersions(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	r := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Speedrun, now), ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true}, true)
	if err := store.SelectContest(t.Context(), uin, r.ID, r.FinishedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ContestCourageBonus(t.Context(), uin, now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	before := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days"), contestTableCount(t, store, "contest_courage_bonuses")}
	// Emulate the released schema before historical indexes were introduced.
	for _, q := range []string{`DROP TABLE contest_best_candidates`, `DROP TABLE contest_historical_scores`, `DROP TABLE contest_best_schema`} {
		if _, err := store.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for n := 0; n < 2; n++ {
		tx, err := store.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = normalizeContestsTx(t.Context(), tx); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	page := readHistoricalBest(t, store, contests.Speedrun, r.MapID, 0, uin)
	if page.Total != 1 || page.Mine.Entry == nil || page.Mine.Entry.Result.ID != r.ID || page.Mine.Entry.Result.RuleVersion != "" {
		t.Fatalf("migration lost legacy score or invented rules version: %+v", page)
	}
	after := []int{contestTableCount(t, store, "contest_runs"), contestTableCount(t, store, "contest_selected_results"), contestTableCount(t, store, "contest_reward_days"), contestTableCount(t, store, "contest_courage_bonuses")}
	if !reflect.DeepEqual(before, after) || contestTableCount(t, store, "contest_historical_scores") != 1 {
		t.Fatalf("migration changed raw/day/reward data or duplicated projections: before=%v after=%v", before, after)
	}
	if id, err := store.ContestSelection(t.Context(), uin, contests.Speedrun, now); err != nil || id != r.ID {
		t.Fatalf("migration lost daily selection %s %v", id, err)
	}
	if bonus, err := store.ContestCourageBonus(t.Context(), uin, now.AddDate(0, 0, 1)); err != nil || bonus != 30 {
		t.Fatalf("migration changed sealed bonus %d %v", bonus, err)
	}
}

func TestContestBestFinishProjectionFailureRollsBackAndRetryDoesNotConsumeAnotherAttempt(t *testing.T) {
	store := newRankingTestStore(t)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	r := contestFixture(1, uin, contests.Speedrun, now)
	if _, err := store.StartContest(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	summary := historicalArchiveFixture(t, store, r, 1000)
	finish := ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true, VideoComplete: true, ArchiveSHA256: summary.SHA256}
	if _, err := store.db.Exec(`CREATE TRIGGER reject_historical_projection BEFORE INSERT ON contest_historical_scores BEGIN SELECT RAISE(ABORT,'historical projection failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.FinishContest(t.Context(), r.ID, finish, now.Add(time.Second)); err == nil {
		t.Fatal("projection failure was hidden")
	}
	if raw, err := store.ContestResult(t.Context(), r.ID); err != nil || raw.Status != "running" || raw.Finished() {
		t.Fatalf("raw settlement committed without projection: %+v %v", raw, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER reject_historical_projection`); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if _, err := store.FinishContest(t.Context(), r.ID, finish, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	page := readHistoricalBest(t, store, contests.Speedrun, r.MapID, 0, uin)
	if page.Total != 1 || contestTableCount(t, store, "contest_historical_scores") != 1 {
		t.Fatalf("settlement retry duplicated historical best: %+v", page)
	}
	if attempts, err := store.ContestAttempts(t.Context(), uin, now); err != nil || attempts != 1 {
		t.Fatalf("settlement retry consumed a new attempt: %d %v", attempts, err)
	}
}

func TestContestBestTiesUseFinishAccountAndRunIdentity(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	for _, uin := range []uint32{1000001, 1000002} {
		saveRankingTestProfile(t, store, uin, 0, 0)
	}
	for _, pair := range [][2]int{{3, 1000002}, {2, 1000001}, {1, 1000001}} {
		r := contestFixture(pair[0], uint32(pair[1]), contests.Speedrun, now)
		finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true}, true)
	}
	for n := 0; n < 3; n++ {
		page := readHistoricalBest(t, store, contests.Speedrun, 1649, 0, 1000001)
		if page.Total != 2 || page.Entries[0].Result.ID != fmt.Sprintf("%032x", 1) || page.Entries[1].Result.UIN != 1000002 || page.Mine.Entry.Rank != 1 {
			t.Fatalf("tie order changed with insertion/request order: %+v", page)
		}
	}
}

func TestContestBestHundredsOfMissingRecordingsProgressToSamePlayersOldChampion(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 8, 9, 0, 0, 0, rankingLocation)
	const uin = uint32(1000001)
	saveRankingTestProfile(t, store, uin, 0, 0)
	old := finishHistoricalFixture(t, store, contestFixture(1, uin, contests.Damage, now), ContestFinish{Status: "failed", ElapsedMS: 1000, Damage: 1, InformationComplete: true}, true)
	tx, err := store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Legacy records with immutable recording claims whose files have since
	// been lost. Bulk fixture insertion also exercises migration backfill.
	for i := 0; i < 620; i++ {
		r := contestFixture(i+2, uin, contests.Damage, now.Add(time.Hour))
		r.Status, r.FinishedAt, r.ElapsedMS, r.RecordingMS = "failed", now.Add(2*time.Hour), 1000, 1000
		r.Damage, r.InformationComplete, r.VideoComplete, r.ArchiveSHA256 = ^uint64(0)-uint64(i), true, true, strings.Repeat("a", 64)
		insertHistoricalLegacyTx(t, tx, r)
	}
	if err = rebuildContestBestTx(t.Context(), tx); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	found := false
	for pass := 0; pass < 12; pass++ {
		var before, after int
		if err = store.db.QueryRow(`SELECT count(*) FROM contest_historical_scores WHERE evidence=1`).Scan(&before); err != nil {
			t.Fatal(err)
		}
		page, queryErr := store.ContestBestBoard(t.Context(), contests.Damage, contests.DamageMapID, 0, uin)
		if err = store.db.QueryRow(`SELECT count(*) FROM contest_historical_scores WHERE evidence=1`).Scan(&after); err != nil {
			t.Fatal(err)
		}
		if after-before > contestBestVerificationBudget || len(store.contestReplayChecks) > 512 {
			t.Fatalf("verification was not bounded: delta=%d cache=%d", after-before, len(store.contestReplayChecks))
		}
		if errors.Is(queryErr, ErrContestBestVerificationPending) {
			if after <= before {
				t.Fatal("retry made no progress through missing recordings")
			}
			continue
		}
		if queryErr != nil {
			t.Fatal(queryErr)
		}
		if page.Total != 1 || page.Mine.Entry == nil || page.Mine.Entry.Result.ID != old.ID || page.Mine.Entry.Rank != 1 || page.Mine.Pending == nil {
			t.Fatalf("same-player old recording did not survive long invalid prefix: %+v", page)
		}
		found = true
		break
	}
	if !found || contestTableCount(t, store, "contest_runs") != 621 {
		t.Fatal("historical verification starved or deleted old attempts")
	}
}

func TestContestBestParameterBoundsAndBusyRequestsAreRecoverable(t *testing.T) {
	store := newRankingTestStore(t)
	for _, tc := range []struct {
		kind  contests.Kind
		mapID uint32
		page  int
		uin   uint32
	}{
		{contests.Speedrun, 0, 0, 1}, {contests.Damage, 1900, 0, 1}, {contests.Kind("practice"), 1649, 0, 1},
		{contests.Speedrun, 1649, -1, 1}, {contests.Speedrun, 1649, 100001, 1}, {contests.Speedrun, 1649, 0, 0},
	} {
		if _, err := store.ContestBestBoard(t.Context(), tc.kind, tc.mapID, tc.page, tc.uin); err == nil {
			t.Fatalf("bad page accepted %+v", tc)
		}
	}
	empty := readHistoricalBest(t, store, contests.Speedrun, 1649, 100000, 1000001)
	if empty.Total != 0 || empty.HasMore || empty.Mine.State != "no_result" || empty.Mine.Entry != nil {
		t.Fatalf("empty/nonparticipant state: %+v", empty)
	}
	store.contestBestMu.Lock()
	defer store.contestBestMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := store.ContestBestBoard(ctx, contests.Speedrun, 1649, 0, 1000001); !errors.Is(err, ErrContestBestVerificationPending) {
		t.Fatalf("busy best query did not fail promptly/recoverably: %v", err)
	}
	if _, _, err := store.ContestHistoryForMap(ctx, 1000001, contests.Speedrun, 1649, 0); !errors.Is(err, ErrContestBestVerificationPending) {
		t.Fatalf("busy history query did not fail promptly/recoverably: %v", err)
	}
}
