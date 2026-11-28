package contests

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNativeDataPublicationCollisionPreservesBothOwnedAttempts(t *testing.T) {
	dir := t.TempDir()
	final := filepath.Join(dir, "final")
	a, b := filepath.Join(dir, "a.part"), filepath.Join(dir, "b.part")
	for path, body := range map[string]string{a: "first owned bytes", b: "second owned bytes"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, partial := range []string{a, b} {
		go func(path string) {
			<-start
			results <- nativeDataPublishNoReplace(path, final)
		}(partial)
	}
	close(start)
	var successes, conflicts int
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if errors.Is(err, ErrNativeDataConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatal(successes, conflicts)
	}
	for path, body := range map[string]string{a: "first owned bytes", b: "second owned bytes"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != body {
			t.Fatalf("owned attempt changed: %s %q %v", path, got, err)
		}
	}
	got, err := os.ReadFile(final)
	if err != nil || string(got) != "first owned bytes" && string(got) != "second owned bytes" {
		t.Fatal(string(got), err)
	}
}

func TestNativeDataJSONCollisionPreservesOldSealAndNewAttempt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "seal.json")
	old := []byte("immutable old seal")
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	if err := nativeDataAtomicJSON(path, map[string]string{"attempt": "owned new seal"}); !errors.Is(err, ErrNativeDataConflict) {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, old) {
		t.Fatal(string(got), err)
	}
	partial, err := os.ReadFile(path + ".tmp")
	if err != nil || !strings.Contains(string(partial), "owned new seal") {
		t.Fatal(string(partial), err)
	}
}

func TestNativeDataRunRetainsFailedConstructorRecoveryHandle(t *testing.T) {
	root := t.TempDir()
	cause := errors.New("owned initialization write failure")
	options, _ := nativeFaultOptions(t, func(f *nativeFaultFile) { f.failAt = 1; f.writeError = cause })
	run, err := NewNativeDataRun(root, nativeTestRunID, options)
	if err != nil {
		t.Fatal(err)
	}
	init := nativeTestInit()
	blocker := filepath.Join(root, "native-data", nativeTestRunID, nativeDataStageName(init.Key)+".tail.ndj.part")
	if err = os.WriteFile(blocker, []byte("old recovery attempt"), 0600); err != nil {
		t.Fatal(err)
	}
	stage, err := run.BeginPublishedStage(t.Context(), init)
	if stage == nil || !errors.Is(err, cause) || len(run.stages) != 1 || run.stages[0] != stage {
		t.Fatal(stage, err)
	}
	retry, err := run.BeginPublishedStage(t.Context(), init)
	if retry != stage || !errors.Is(err, cause) {
		t.Fatal("retry lost failure/recovery identity", retry, err)
	}
	records, err := retry.UnpersistedRecords()
	if err != nil || len(records) != 2 || records[0].Lane != "stage-init" {
		t.Fatal(records, err)
	}
	_, _ = run.SealRun(context.Background(), "initialization_failed", 1)
}

func TestNativeDataRunInvalidationReceiptAndPartialFailClosed(t *testing.T) {
	for _, name := range []string{
		"run.seal.invalid.json", "run.seal.invalid.json.tmp",
		"run.seal.invalid.details.json", "run.seal.invalid.details.json.tmp",
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			run, err := NewNativeDataRun(root, nativeTestRunID, NativeDataOptions{})
			if err != nil {
				t.Fatal(err)
			}
			report, _ := run.SealRun(t.Context(), "empty-forensic-run", 0)
			before, err := ReadNativeDataRun(root, nativeTestRunID)
			if err != nil || !reflect.DeepEqual(before, report) {
				t.Fatal(before, err)
			}
			path := filepath.Join(root, "native-data", nativeTestRunID, name)
			if err = os.WriteFile(path, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = ReadNativeDataRun(root, nativeTestRunID); !errors.Is(err, ErrNativeDataIncomplete) {
				t.Fatal("partial invalidation trusted the old seal", err)
			}
		})
	}
}

func TestNativeDataRunClosedSignalCannotMutateSeal(t *testing.T) {
	run, err := NewNativeDataRun(t.TempDir(), nativeTestRunID, NativeDataOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run.MarkIncomplete("observed-first")
	first, firstErr := run.SealRun(t.Context(), "forensic-only", 0)
	run.MarkIncomplete("too-late-for-closed-run")
	again, againErr := run.SealRun(t.Context(), "forensic-only", 0)
	if !reflect.DeepEqual(first, again) || firstErr != againErr || !run.finalized || run.errorRevision != 1 {
		t.Fatal(first, firstErr, again, againErr)
	}
}

func TestNativeDataRunOversizedInvalidationDiagnosticsStillRejectSeal(t *testing.T) {
	root := t.TempDir()
	run, err := NewNativeDataRun(root, nativeTestRunID, NativeDataOptions{})
	if err != nil {
		t.Fatal(err)
	}
	report, _ := run.SealRun(t.Context(), "forensic-run", 0)
	report.FirstError = strings.Repeat("large failure diagnostic", 100000)
	dir := filepath.Join(root, "native-data", nativeTestRunID)
	if err = nativeDataInvalidateRun(dir, report, report.ManifestSHA256); !errors.Is(err, ErrNativeDataCapacity) {
		t.Fatal("expected bounded diagnostic rejection", err)
	}
	if _, err = ReadNativeDataRun(root, nativeTestRunID); !errors.Is(err, ErrNativeDataIncomplete) {
		t.Fatal("oversized diagnostics hid invalidation", err)
	}
}
