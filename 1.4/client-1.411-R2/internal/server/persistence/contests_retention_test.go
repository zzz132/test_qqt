package persistence

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func TestContestReplayCleanupRetainsTenAndCurrentDayWithoutChangingScores(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 19, 19, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -2)
	results := []contests.Result{}
	for id := 1; id <= 13; id++ {
		uin := uint32(id)
		saveRankingTestProfile(t, store, uin, 100, 10)
		started := old
		if id == 13 {
			started = now.Add(-time.Hour)
		}
		r := contestFixture(id, uin, contests.Speedrun, started)
		r = finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: uint32(id * 100), InformationComplete: true}, true)
		results = append(results, r)
	}
	before := map[string]string{}
	for _, r := range results {
		var raw string
		if err := store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", r.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		before[r.ID] = raw
	}
	unknown := filepath.Join(store.ContestArchiveRoot(), "not-a-run.qcr")
	if err := os.WriteFile(unknown, []byte("keep user file"), 0600); err != nil {
		t.Fatal(err)
	}
	partial := filepath.Join(store.ContestArchiveRoot(), "ffffffffffffffffffffffffffffffff.partial")
	if err := os.WriteFile(partial, []byte("in progress"), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := store.PruneContestReplays(t.Context(), now)
	if err != nil || report.Deleted != 2 || report.Protected != 10 {
		t.Fatalf("cleanup %+v %v", report, err)
	}
	for index, r := range results {
		_, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr"))
		wantRemoved := index == 10 || index == 11
		if os.IsNotExist(err) != wantRemoved {
			t.Fatalf("wrong file lifetime index %d err %v", index, err)
		}
		var raw string
		if err = store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", r.ID).Scan(&raw); err != nil || raw != before[r.ID] {
			t.Fatal("raw score altered", err)
		}
	}
	for _, path := range []string{unknown, partial} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("unrelated or active file removed", err)
		}
	}
	report, err = store.PruneContestReplays(t.Context(), now)
	if err != nil || report.Deleted != 0 {
		t.Fatalf("cleanup was not idempotent %+v %v", report, err)
	}
}

func TestContestReplayCleanupStopsOnResultIdentityMismatch(t *testing.T) {
	store := newRankingTestStore(t)
	saveRankingTestProfile(t, store, 1, 100, 10)
	old := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	r := contestFixture(1, 1, contests.Speedrun, old)
	r = finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: 100, InformationComplete: true}, true)
	if _, err := store.db.Exec("UPDATE contest_runs SET map_id=99999 WHERE id=?", r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PruneContestReplays(t.Context(), old.AddDate(0, 0, 3)); err == nil {
		t.Fatal("invalid metadata permitted file cleanup")
	}
	if _, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr")); err != nil {
		t.Fatal("file removed after unsafe metadata", err)
	}
}

// The faster information-only result is pending above the certified leader.
// The formal board uses this player's older certified result, which a raw
// score-only top-three list used to omit and wrongly remove.
func TestContestReplayCleanupKeepsFormalFallbackBelowFasterPendingResult(t *testing.T) {
	store := newRankingTestStore(t)
	old := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for uin := uint32(1); uin <= 4; uin++ {
		saveRankingTestProfile(t, store, uin, 100, 10)
	}
	results := []contests.Result{}
	for _, f := range []struct {
		id       int
		uin      uint32
		elapsed  uint32
		recorded bool
	}{
		{1, 1, 100, false}, {2, 1, 300, true}, {3, 2, 200, true}, {4, 3, 400, true}, {5, 4, 500, true},
	} {
		r := contestFixture(f.id, f.uin, contests.Speedrun, old.Add(time.Duration(f.id)*time.Hour))
		if !f.recorded {
			historicalArchiveFixture(t, store, r, f.elapsed)
		}
		r = finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: f.elapsed, InformationComplete: true}, f.recorded)
		results = append(results, r)
	}
	before := map[string]string{}
	for _, r := range results {
		var raw string
		if err := store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", r.ID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		before[r.ID] = raw
	}
	// Exercise the actual public board first, independently of the cleanup.
	page := readHistoricalBest(t, store, contests.Speedrun, results[0].MapID, 0, 1)
	for index, id := range []string{results[2].ID, results[1].ID, results[3].ID} {
		if len(page.Entries) <= index || page.Entries[index].Result.ID != id {
			t.Fatalf("unexpected formal podium %+v", page)
		}
	}
	report, err := store.PruneContestReplays(t.Context(), old.AddDate(0, 0, 3))
	if err != nil || report.Deleted != 1 || report.Protected != 4 {
		t.Fatalf("cleanup %+v %v", report, err)
	}
	for index, r := range results {
		_, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr"))
		if os.IsNotExist(err) != (index == 0) {
			t.Fatalf("wrong file lifetime index %d: %v", index, err)
		}
		var raw string
		if err = store.db.QueryRow("SELECT result_json FROM contest_runs WHERE id=?", r.ID).Scan(&raw); err != nil || raw != before[r.ID] {
			t.Fatal("raw result changed", err)
		}
	}
	page = readHistoricalBest(t, store, contests.Speedrun, results[0].MapID, 0, 1)
	if len(page.Entries) < 3 || page.Entries[0].Result.ID != results[2].ID || page.Entries[1].Result.ID != results[1].ID || page.Entries[2].Result.ID != results[3].ID {
		t.Fatal("cleanup changed formal podium", page)
	}
}

func TestContestReplayCleanupDefersAllDeletionUntilCertificationCompletes(t *testing.T) {
	store := newRankingTestStore(t)
	old := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for id := 1; id <= contestBestVerificationBudget+1; id++ {
		uin := uint32(id)
		saveRankingTestProfile(t, store, uin, 100, 10)
		r := contestFixture(id, uin, contests.Speedrun, old)
		finishHistoricalFixture(t, store, r, ContestFinish{Status: "cleared", ElapsedMS: uint32(id), InformationComplete: true, VideoComplete: true, ArchiveSHA256: fmt.Sprintf("%064x", id)}, false)
	}
	saveRankingTestProfile(t, store, 1000, 100, 10)
	leader := finishHistoricalFixture(t, store, contestFixture(1000, 1000, contests.Speedrun, old), ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true}, true)
	saveRankingTestProfile(t, store, 1001, 100, 10)
	discard := finishHistoricalFixture(t, store, contestFixture(1001, 1001, contests.Speedrun, old), ContestFinish{Status: "failed", ElapsedMS: 2000, InformationComplete: true}, true)
	report, err := store.PruneContestReplays(t.Context(), old.AddDate(0, 0, 3))
	if !errors.Is(err, ErrContestBestVerificationPending) || report.Deleted != 0 {
		t.Fatalf("uncertified cleanup %+v %v", report, err)
	}
	for _, r := range []contests.Result{leader, discard} {
		if _, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr")); err != nil {
			t.Fatal("file removed before certification completed", err)
		}
	}
	// Bounded verification progress is committed, so a later retry completes.
	report, err = store.PruneContestReplays(t.Context(), old.AddDate(0, 0, 3))
	if err != nil || report.Protected != 1 || report.Deleted != 1 {
		t.Fatalf("certified retry %+v %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), leader.ID+".qcr")); err != nil {
		t.Fatal("certified leader removed", err)
	}
	if _, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), discard.ID+".qcr")); !os.IsNotExist(err) {
		t.Fatal("expired unranked file survived retry", err)
	}
}
