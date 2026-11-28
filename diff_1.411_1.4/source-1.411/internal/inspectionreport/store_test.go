package inspectionreport

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentStoresKeepOneInstallationID(t *testing.T) {
	root := t.TempDir()
	const clients = 8
	ids := make(chan string, clients)
	problems := make(chan error, clients)
	var group sync.WaitGroup
	for i := 0; i < clients; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			store, err := Open(root)
			if err != nil {
				problems <- err
				return
			}
			id, err := store.InstallationID()
			if err != nil {
				problems <- err
				return
			}
			ids <- id
		}()
	}
	group.Wait()
	close(ids)
	close(problems)
	for err := range problems {
		t.Fatal(err)
	}
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatal("concurrent probes created different installation ids")
		}
	}
}

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return store, root
}

func testEvent(reason string) Event {
	return Normalize(Event{
		Stage:    StageStartupFiles,
		Reason:   reason,
		Verdict:  VerdictError,
		Failures: []FailureCode{{Code: reason, Count: 1}},
	})
}

func TestInstallationIDStableAndLocal(t *testing.T) {
	store, _ := newTestStore(t)
	id, err := store.InstallationID()
	if err != nil || !hexPattern.MatchString(id) {
		t.Fatalf("installation id = %q, %v", id, err)
	}
	again, _ := store.InstallationID()
	if again != id {
		t.Fatal("installation id changed")
	}
}

func TestRecordDedupesWithinWindowAndJournalsOnce(t *testing.T) {
	store, _ := newTestStore(t)
	inspectionFlushCalls := 0
	_ = inspectionFlushCalls
	queued, err := store.Record(testEvent("read_unavailable"))
	if err != nil || !queued {
		t.Fatalf("first record queued=%v err=%v", queued, err)
	}
	queued, err = store.Record(testEvent("read_unavailable"))
	if err != nil || queued {
		t.Fatalf("duplicate should be suppressed, queued=%v err=%v", queued, err)
	}
	pending, _ := store.Pending()
	if len(pending) != 1 {
		t.Fatalf("pending = %d", len(pending))
	}
	journal, err := os.ReadFile(filepath.Join(filepath.Dir(store.path("x")), "journal.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(journal), "\n") != 1 {
		t.Fatalf("journal lines = %d, want 1", strings.Count(string(journal), "\n"))
	}
	// After the dedupe window a new equivalent event is recorded again.
	store.now = func() time.Time { return time.Now().Add(DedupeWindow + time.Minute) }
	queued, err = store.Record(testEvent("read_unavailable"))
	if err != nil || !queued {
		t.Fatalf("second window queued=%v err=%v", queued, err)
	}
	pending, _ = store.Pending()
	if len(pending) != 2 {
		t.Fatalf("pending after window = %d", len(pending))
	}
	journal, _ = os.ReadFile(filepath.Join(filepath.Dir(store.path("x")), "journal.ndjson"))
	if strings.Count(string(journal), "\n") != 2 {
		t.Fatalf("journal lines after window = %d", strings.Count(string(journal), "\n"))
	}
}

func TestAckClearsQueueButKeepsJournal(t *testing.T) {
	store, _ := newTestStore(t)
	if queued, err := store.Record(testEvent("read_unavailable")); err != nil || !queued {
		t.Fatalf("record: %v %v", queued, err)
	}
	pending, _ := store.Pending()
	if len(pending) != 1 {
		t.Fatal("expected one pending event")
	}
	if err := store.Ack([]string{pending[0].EventID}); err != nil {
		t.Fatal(err)
	}
	if remaining, _ := store.Pending(); len(remaining) != 0 {
		t.Fatalf("queue not cleared: %d", len(remaining))
	}
	journal, err := os.ReadFile(filepath.Join(filepath.Dir(store.path("x")), "journal.ndjson"))
	if err != nil || !strings.Contains(string(journal), pending[0].EventID) {
		t.Fatalf("acknowledged failure vanished from the local journal: %v", err)
	}
}

func TestQueueBoundsAndExpiry(t *testing.T) {
	store, _ := newTestStore(t)
	base := time.Now()
	for index := 0; index < MaxQueued+5; index++ {
		event := Normalize(Event{Stage: StageStartupFiles, Reason: "read_unavailable", Verdict: VerdictError, File: "QQTDir.dll"})
		event.InstallationID = "0123456789abcdef"
		event.UTC = base.Add(-time.Duration(index) * time.Minute).UTC().Format(time.RFC3339)
		event.EventID = NewEventID()
		if _, err := store.Record(event); err != nil {
			// Dedupe can suppress identical fingerprints; keep writing by file.
			t.Fatalf("record %d: %v", index, err)
		}
		store.now = func() time.Time { return base.Add(time.Duration(index) * 11 * time.Minute) }
	}
	pending, _ := store.Pending()
	if len(pending) > MaxQueued {
		t.Fatalf("queue grew to %d", len(pending))
	}
	// An expired event is dropped instead of uploaded.
	expired := Normalize(Event{Stage: StageStartupFiles, Reason: "hash_mismatch", Verdict: VerdictError})
	expired.InstallationID = "0123456789abcdef"
	expired.UTC = time.Now().Add(-EventExpiry - time.Hour).UTC().Format(time.RFC3339)
	data, err := Encode(expired)
	if err != nil {
		t.Fatal(err)
	}
	queuePath := store.path("queue.jsonl")
	file, err := os.OpenFile(queuePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(data, byte(10))); err != nil {
		t.Fatal(err)
	}
	file.Close()
	pending, _ = store.Pending()
	for _, event := range pending {
		if event.EventID == expired.EventID {
			t.Fatal("expired event kept")
		}
	}
}

func TestQueueReadIsBounded(t *testing.T) {
	store, _ := newTestStore(t)
	queuePath := store.path("queue.jsonl")
	file, err := os.Create(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(maxQueueBytes + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err := store.Pending(); err == nil {
		t.Fatal("oversized queue was read without a bound")
	}
}

func TestStoreRefusesReparseDirectory(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(root, "runtime")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := Open(root); err == nil {
		t.Fatal("store followed a reparse point outside the installation")
	}
}

func TestJournalRotationIsBounded(t *testing.T) {
	store, root := newTestStore(t)
	path := filepath.Join(root, "runtime", "inspection-report", "journal.ndjson")
	if err := os.WriteFile(path, make([]byte, journalBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if queued, err := store.Record(testEvent("read_unavailable")); err != nil || !queued {
		t.Fatalf("record: %v %v", queued, err)
	}
	if info, err := os.Stat(path + ".1"); err != nil || info.Size() == 0 {
		t.Fatalf("journal was not rotated: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() > journalBytes {
		t.Fatalf("new journal not bounded: %v", err)
	}
}
