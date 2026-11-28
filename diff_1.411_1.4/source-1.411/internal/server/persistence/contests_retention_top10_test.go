package persistence

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

func topTenRetentionImmutableRows(t *testing.T, store *PlayerStore) map[string][]string {
	t.Helper()
	answer := map[string][]string{}
	for _, table := range []string{"local_players", "contest_runs", "contest_selected_results", "contest_reward_days", "contest_courage_bonuses"} {
		rows, err := store.db.Query("SELECT * FROM " + table + " ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err := rows.Scan(pointers...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			encoded, err := json.Marshal(values)
			if err != nil {
				rows.Close()
				t.Fatal(err)
			}
			answer[table] = append(answer[table], fmt.Sprintf("%x", sha256.Sum256(encoded)))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	return answer
}

func TestContestReplayCleanupProtectsTopTenPerGroupWithDeterministicTies(t *testing.T) {
	for _, group := range []struct {
		name  string
		kind  contests.Kind
		mapID uint32
	}{
		{"speedrun1649", contests.Speedrun, 1649},
		{"speedrun1800", contests.Speedrun, 1800},
		{"damage1650", contests.Damage, contests.DamageMapID},
	} {
		t.Run(group.name, func(t *testing.T) {
			store := newRankingTestStore(t)
			now := time.Date(2026, 10, 24, 19, 0, 0, 0, time.UTC)
			old := now.AddDate(0, 0, -3)
			results := map[uint32]contests.Result{}
			finish := ContestFinish{Status: "cleared", ElapsedMS: 1000, InformationComplete: true}
			if group.kind == contests.Damage {
				finish.Status = "quit"
				finish.Damage = 1000
			}
			// Equal score and finish time, deliberately reverse insertion order.
			// Existing score_key must break ties by UIN, not insertion order.
			for rank := 11; rank >= 1; rank-- {
				uin := uint32(1000 + rank)
				saveRankingTestProfile(t, store, uin, 100, 10)
				initial := contestFixture(rank, uin, group.kind, old)
				initial.MapID = group.mapID
				results[uin] = finishHistoricalFixture(t, store, initial, finish, true)
			}
			// A second same-owner, same-score record cannot consume a second
			// protected place. Existing run-ID ordering keeps that owner's ID1.
			duplicate := contestFixture(99, 1001, group.kind, old)
			duplicate.MapID = group.mapID
			duplicate = finishHistoricalFixture(t, store, duplicate, finish, true)
			if err := store.SelectContest(t.Context(), 1001, results[1001].ID, old.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			page := readHistoricalBest(t, store, group.kind, group.mapID, 0, 1001)
			if page.Total != 11 || len(page.Entries) != 10 {
				t.Fatalf("fixture board total=%d entries=%d", page.Total, len(page.Entries))
			}
			for i, entry := range page.Entries {
				if entry.Rank != i+1 || entry.Result.UIN != uint32(1001+i) {
					t.Fatal("tie order changed before retention")
				}
			}
			immutable := topTenRetentionImmutableRows(t, store)
			scoreRows := contestTableCount(t, store, "contest_historical_scores")
			files := map[uint32][32]byte{}
			for uin, r := range results {
				raw, err := os.ReadFile(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr"))
				if err != nil {
					t.Fatal(err)
				}
				files[uin] = sha256.Sum256(raw)
			}
			report, err := store.PruneContestReplays(t.Context(), now)
			if err != nil {
				t.Fatal(err)
			}
			// Check every place before summary, making the old Top3 loss at
			// ranks4..10 visible in the same unchanged test body.
			for uin, r := range results {
				raw, err := os.ReadFile(filepath.Join(store.ContestArchiveRoot(), r.ID+".qcr"))
				if uin <= 1010 {
					if err != nil || sha256.Sum256(raw) != files[uin] {
						t.Errorf("protected rank%d archive lost or changed: %v", uin-1000, err)
					}
				} else if !os.IsNotExist(err) {
					t.Errorf("expired rank11 archive survived: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(store.ContestArchiveRoot(), duplicate.ID+".qcr")); !os.IsNotExist(err) {
				t.Error("same-owner duplicate consumed protected slot")
			}
			if report.Protected != 10 || report.Deleted != 2 {
				t.Errorf("cleanup %+v, want10 protected/2 deleted", report)
			}
			if !reflect.DeepEqual(immutable, topTenRetentionImmutableRows(t, store)) {
				t.Fatal("cleanup mutated immutable player/run/selection/reward rows")
			}
			if contestTableCount(t, store, "contest_historical_scores") != scoreRows {
				t.Fatal("cleanup deleted score rows")
			}
			page = readHistoricalBest(t, store, group.kind, group.mapID, 0, 1001)
			if page.Total != 11 || len(page.Entries) != 10 {
				t.Fatal("cleanup removed ranked results")
			}
			for i, entry := range page.Entries {
				if entry.Result.ID != results[uint32(1001+i)].ID {
					t.Fatal("cleanup changed top10 ranking")
				}
			}
			report, err = store.PruneContestReplays(t.Context(), now)
			if err != nil || report.Deleted != 0 || report.Protected != 10 {
				t.Fatalf("second cleanup not idempotent: %+v %v", report, err)
			}
		})
	}
}

func TestContestReplayCleanupTopTenBusyAndActiveGuards(t *testing.T) {
	store := newRankingTestStore(t)
	now := time.Date(2026, 10, 24, 19, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -3)
	saveRankingTestProfile(t, store, 1, 100, 10)
	finished := finishHistoricalFixture(t, store, contestFixture(1, 1, contests.Speedrun, old), ContestFinish{Status: "failed", ElapsedMS: 1000, InformationComplete: true}, true)
	badPath := filepath.Join(store.ContestArchiveRoot(), finished.ID+".qcr")
	if err := os.WriteFile(badPath, []byte("unrecognized owned fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	saveRankingTestProfile(t, store, 2, 100, 10)
	running := contestFixture(2, 2, contests.Speedrun, old)
	if _, err := store.StartContest(t.Context(), running); err != nil {
		t.Fatal(err)
	}
	active, err := contests.NewArchive(store.ContestArchiveRoot(), running.ID, running.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close(0)
	activePath := filepath.Join(store.ContestArchiveRoot(), running.ID+".partial")
	if _, err := os.Stat(activePath); err != nil {
		t.Fatal(err)
	}
	before := topTenRetentionImmutableRows(t, store)
	store.contestBestMu.Lock()
	report, err := store.PruneContestReplays(t.Context(), now)
	store.contestBestMu.Unlock()
	if err == nil || report.Deleted != 0 {
		t.Fatal("overlapping cleanup was allowed")
	}
	report, err = store.PruneContestReplays(t.Context(), now)
	if err == nil || report.Deleted != 0 || report.Skipped != 1 {
		t.Fatalf("unrecognized known file not skipped: %+v %v", report, err)
	}
	for _, path := range []string{activePath, badPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("active/unrecognized file deleted", err)
		}
	}
	if !reflect.DeepEqual(before, topTenRetentionImmutableRows(t, store)) {
		t.Fatal("busy/skipped cleanup mutated immutable rows")
	}
}
