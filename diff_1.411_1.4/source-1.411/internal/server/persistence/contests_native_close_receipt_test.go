package persistence

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/game/qbv"
)

// Explicit synthetic verifier/bytes: unit coverage of admission, not native proof.
func nativeCloseSyntheticFixture(t *testing.T, store *PlayerStore, seed int, owner uint32) (contests.NativeDataRunReport, *contests.NativeDataCloseReceipt) {
	t.Helper()
	saveRankingTestProfile(t, store, owner, 0, 0)
	result := contestFixture(seed, owner, contests.Speedrun, time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC))
	if _, err := store.StartContest(t.Context(), result); err != nil {
		t.Fatal(err)
	}
	run, err := contests.NewNativeDataRun(store.ContestArchiveRoot(), result.ID, contests.NativeDataOptions{QueueDepth: 64, VerifyNative: func(context.Context, contests.NativeDataStageReport, contests.NativeDataStageInit, qbv.Recording) error {
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	init := contests.NativeDataStageInit{Key: contests.NativeDataStageKey{GameID: 41, StageGameID: 42, Epoch: 1, RoomID: 3, MapID: 1601}, SourceRevision: strings.Repeat("a", 40), Resources: []contests.NativeDataResource{{Name: "synthetic.map", SHA256: strings.Repeat("b", 64)}}, Roster: []contests.NativeDataPlayer{{UIN: owner, PlayerID: 1}}, GameBeginWire: []byte{1}, InitialExtensionsCaptured: true, PerspectiveID: "synthetic-view", SourceInventoryWitness: []byte("synthetic-only-inventory")}
	stage, err := run.BeginPublishedStage(t.Context(), init)
	if err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 16)
	binary.LittleEndian.PutUint32(header[4:], owner)
	binary.LittleEndian.PutUint32(header[12:], 1)
	captures := []contests.NativeDataCapture{{Kind: "header", Body: header}, {Kind: "bootstrap", Schema: 0xfa1, Body: []byte{1}}, {Kind: "bootstrap", Schema: 0xfbb, Body: []byte{2}}, {Kind: "bootstrap", Schema: 0x42a, Body: []byte{3}}, {Kind: "event", Schema: 0xfa2, Body: []byte{4}, CaptureID: "source-1", ApplyID: "apply-1", ApplySequence: 1, HasApplySequence: true, ApplyWitness: []byte("synthetic-only-apply")}, {Kind: "end", ObservedRecords: 5, CaptureClosed: true, SourceEndWitness: []byte("synthetic-source-end"), ApplyEndWitness: []byte("synthetic-apply-end")}}
	for i, capture := range captures {
		capture.Index = uint64(i + 1)
		capture.CaptureSessionID = "synthetic-session"
		capture.PerspectiveID = init.PerspectiveID
		capture.UIN, capture.PlayerID = owner, 1
		if err = stage.AppendNativeCapture(capture); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = run.SealStage(t.Context(), init.Key, contests.NativeDataTerminal{Outcome: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	report, receipt, err := run.SealRunWithReceipt(t.Context(), "synthetic", 1)
	if err != nil || receipt == nil || !report.NativeDataComplete {
		t.Fatal(report, receipt, err)
	}
	return report, receipt
}

func TestContestNativeCloseReceiptRejectsUntrustedInputsAndBindsOwnerRunRoot(t *testing.T) {
	store := newRankingTestStore(t)
	const owner uint32 = 1000001
	report, receipt := nativeCloseSyntheticFixture(t, store, 970, owner)
	if err := store.SaveContestNativeDataRun(t.Context(), owner, report); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("report-only positive admitted", err)
	}
	for _, candidate := range []*contests.NativeDataCloseReceipt{nil, {}} {
		if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, report, candidate); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
			t.Fatal(err)
		}
	}
	copy := *receipt
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, report, &copy); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("value copy admitted", err)
	}
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner+1, report, receipt); !errors.Is(err, contests.ErrNativeDataConflict) {
		t.Fatal("cross owner admitted", err)
	}
	changed := report
	changed.Outcome = "different"
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, changed, receipt); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("changed report admitted", err)
	}
	changed = report
	changed.ManifestSHA256 = strings.Repeat("c", 64)
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, changed, receipt); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("changed SHA admitted", err)
	}
	other, _ := nativeCloseSyntheticFixture(t, store, 971, owner+1)
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner+1, other, receipt); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("cross run admitted", err)
	}
	root := store.contestArchiveRoot
	store.contestArchiveRoot = t.TempDir()
	err := store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, report, receipt)
	store.contestArchiveRoot = root
	if !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("cross root admitted", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = store.SaveContestNativeDataRunWithReceipt(ctx, owner, report, receipt); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled save admitted", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- store.SaveContestNativeDataRunWithReceipt(t.Context(), owner, report, receipt)
		}()
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal("same capability retry failed", err)
		}
	}
	var count int
	if err = store.db.QueryRow(`SELECT count(*) FROM contest_native_data_close_admissions`).Scan(&count); err != nil || count != 1 {
		t.Fatal("retry duplicated admissions", count, err)
	}
}

func TestContestNativeCloseReceiptTransactionFailureAndArchiveCorruptionRetry(t *testing.T) {
	store := newRankingTestStore(t)
	first, firstReceipt := nativeCloseSyntheticFixture(t, store, 972, 1000001)
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000001, first, firstReceipt); err != nil {
		t.Fatal(err)
	}
	report, receipt := nativeCloseSyntheticFixture(t, store, 973, 1000002)
	if _, err := store.db.Exec(`CREATE TRIGGER trusted_close_failure BEFORE INSERT ON contest_native_data_close_admissions WHEN NEW.owner_uin=1000002 BEGIN SELECT RAISE(ABORT,'actual admission transaction failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000002, report, receipt); err == nil {
		t.Fatal("injected admission failure acknowledged")
	}
	var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM contest_native_data_runs WHERE run_id=?`, report.RunID).Scan(&count); err != nil || count != 0 {
		t.Fatal("report escaped failed admission transaction", count, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER trusted_close_failure`); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(store.ContestArchiveRoot(), "native-data", report.RunID, report.Stages[0].DataFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := append([]byte(nil), raw...)
	damaged[len(damaged)-1] ^= 1
	if err = os.WriteFile(path, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000002, report, receipt); err == nil {
		t.Fatal("capability bypassed actual-file validation")
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000002, report, receipt); err != nil {
			t.Fatal("storage failure consumed capability", err)
		}
	}
}

func TestContestNativeCloseReceiptRestartIsReadOnlyAndOldRowsDoNotGainProvenance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	report, receipt := nativeCloseSyntheticFixture(t, store, 974, 1000001)
	if err = store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000001, report, receipt); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadContestNativeDataRun(t.Context(), 1000001, report.RunID)
	if err != nil || loaded == nil || !loaded.NativeDataComplete {
		t.Fatal("durable prior admission was not readable", loaded, err)
	}
	if err = store.SaveContestNativeDataRun(t.Context(), 1000001, *loaded); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("restart discovery minted new provenance", err)
	}
	if _, err = store.db.Exec(`DELETE FROM contest_native_data_close_admissions WHERE run_id=?`, report.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LoadContestNativeDataRun(t.Context(), 1000001, report.RunID); !errors.Is(err, contests.ErrNativeDataCloseUntrusted) {
		t.Fatal("old report-only row treated as successful close", err)
	}
	actual, err := contests.ReadNativeDataRun(store.ContestArchiveRoot(), report.RunID)
	if err != nil || actual.ManifestSHA256 != report.ManifestSHA256 {
		t.Fatal("old forensic artifact was destroyed", actual, err)
	}
	if err = store.SaveContestNativeDataRunWithReceipt(t.Context(), 1000001, report, receipt); err != nil {
		t.Fatal("genuine same capability lost idempotence", err)
	}
	current, err := store.LoadContestNativeDataRun(t.Context(), 1000001, report.RunID)
	if err != nil || current == nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*current, report) {
		t.Fatal("frozen admission changed")
	}
}
