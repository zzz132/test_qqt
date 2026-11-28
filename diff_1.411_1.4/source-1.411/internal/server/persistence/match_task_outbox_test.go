package persistence

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/taskcatalog"
	"qqtang/internal/protocol/game"
)

func TestMatchTaskOutboxAtomicRecoveryAndDeduplication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.sqlite")
	s, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	p := game.DefaultPlayerProfile()
	if err = s.Save(t.Context(), 1, p); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 6, 23, 59, 59, 0, time.FixedZone("UTC+8", 8*3600))
	plan := MatchTaskPlan{CompletionKey: "original-delivery", At: at, MapID: 1210, ModeID: 6, Result: game.GameResultWin,
		Definitions: []taskcatalog.Definition{{ID: 1, Postconditions: []taskcatalog.Condition{{Kind: 2, Value: "2"}}}}}
	enqueue := func(commit bool) {
		t.Helper()
		tx, err := s.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = enqueueMatchTasksTx(t.Context(), tx, "01234567890123456789012345678901", 77, 1, p, plan); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	enqueue(false)
	var count int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM match_task_outbox`).Scan(&count); err != nil || count != 0 {
		t.Fatal("rollback leaked a task", count, err)
	}
	enqueue(true)
	enqueue(true)
	if events, err := s.PendingMatchTasks(t.Context()); err != nil || len(events) != 0 {
		t.Fatal("postwork can run before terminal publication", events, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.RecoverMatchTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	events, err := s.PendingMatchTasks(t.Context())
	if err != nil || len(events) != 1 {
		t.Fatal("recovery or duplicate key failed", events, err)
	}
	event := events[0]
	if !event.At.Equal(at) || event.MapID != 1210 || event.ModeID != 6 {
		t.Fatal("original match identity changed", event)
	}
	day := "2026-11-06"
	if _, err = s.EnsureDailyTasks(t.Context(), 1, day, []TaskSeed{{TaskID: 1, ProgressSlots: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AcceptTask(t.Context(), 1, day, 1, uint32(at.Add(-time.Minute).Unix()), 0); err != nil {
		t.Fatal(err)
	}
	if applied, err := s.ApplyMatchTasks(t.Context(), event.ID, func(_ MatchTaskEvent, r []TaskRecord) error {
		r[0].Progress[0]++
		return errors.New("injected rollback")
	}); err == nil || applied {
		t.Fatal("failed effect was committed")
	}
	for i := 0; i < 2; i++ {
		applied, err := s.ApplyMatchTasks(t.Context(), event.ID, func(e MatchTaskEvent, r []TaskRecord) error {
			if e.At.In(at.Location()).Format("2006-01-02") != day {
				t.Fatal("cross-midnight task moved day")
			}
			r[0].Progress[0]++
			return nil
		})
		if err != nil || applied != (i == 0) {
			t.Fatalf("apply %d: %t %v", i, applied, err)
		}
	}
	r, err := s.Task(t.Context(), 1, day, 1)
	if err != nil || r.Progress[0] != 1 {
		t.Fatal("event counted twice or lost", r, err)
	}
}
