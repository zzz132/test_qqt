package contests

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/qbv"
)

// Synthetic verifier only: these tests exercise provenance, never native proof.
func nativeReceiptSyntheticStage(t *testing.T, options NativeDataOptions) (string, *NativeDataRun, *NativeDataStage) {
	t.Helper()
	root := t.TempDir()
	run, err := NewNativeDataRun(root, nativeTestRunID, options)
	if err != nil {
		t.Fatal(err)
	}
	init := nativeTestInit()
	init.SourceInventoryWitness = []byte("synthetic receipt unit fixture")
	stage, err := run.BeginPublishedStage(t.Context(), init)
	if err != nil {
		t.Fatal(err)
	}
	nativeAppendRecording(t, stage, nativeSyntheticRecording(), nil)
	return root, run, stage
}

func nativeReceiptSyntheticPositive(t *testing.T) (string, *NativeDataRun, NativeDataRunReport, *NativeDataCloseReceipt) {
	t.Helper()
	root, run, stage := nativeReceiptSyntheticStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error { return nil }})
	if _, err := run.SealStage(t.Context(), stage.init.Key, NativeDataTerminal{Outcome: "synthetic_only"}); err != nil {
		t.Fatal(err)
	}
	report, receipt, err := run.SealRunWithReceipt(t.Context(), "synthetic_only", 1)
	if err != nil || receipt == nil || !report.NativeDataComplete {
		t.Fatal(report, receipt, err)
	}
	return root, run, report, receipt
}

func TestNativeDataTrustedCloseReceiptCannotBeConstructedOrCopied(t *testing.T) {
	root, run, report, receipt := nativeReceiptSyntheticPositive(t)
	if err := ValidateNativeDataCloseReceipt(root, report, receipt); err != nil {
		t.Fatal(err)
	}
	copy := *receipt
	for _, candidate := range []*NativeDataCloseReceipt{nil, {}, &copy} {
		if err := ValidateNativeDataCloseReceipt(root, report, candidate); !errors.Is(err, ErrNativeDataCloseUntrusted) {
			t.Fatal("receipt copy/zero created provenance", err)
		}
	}
	if _, err := json.Marshal(receipt); !errors.Is(err, ErrNativeDataCloseUntrusted) {
		t.Fatal("serialized a capability", err)
	}
	var fromJSON NativeDataCloseReceipt
	if err := json.Unmarshal([]byte(`{"CloseOK":true}`), &fromJSON); !errors.Is(err, ErrNativeDataCloseUntrusted) {
		t.Fatal(err)
	}
	if err := ValidateNativeDataCloseReceipt(root, report, &fromJSON); !errors.Is(err, ErrNativeDataCloseUntrusted) {
		t.Fatal(err)
	}
	// Copy the complete exported struct value without mutating private fields;
	// reflection avoids making the test itself a go vet copylocks violation.
	cloned := reflect.New(reflect.TypeOf(run).Elem()).Interface().(*NativeDataRun)
	reflect.ValueOf(cloned).Elem().Set(reflect.ValueOf(run).Elem())
	if _, p, err := cloned.SealRunWithReceipt(t.Context(), "synthetic_only", 1); !errors.Is(err, ErrNativeDataCloseUntrusted) || p != nil {
		t.Fatal("copied run created a new source", p, err)
	}
	again, same, err := run.SealRunWithReceipt(t.Context(), "synthetic_only", 1)
	if err != nil || same != receipt || again.ManifestSHA256 != report.ManifestSHA256 {
		t.Fatal("idempotent close lost original capability", same, err)
	}
}

func TestNativeDataTrustedCloseFrozenReportAndRootBinding(t *testing.T) {
	root, _, report, receipt := nativeReceiptSyntheticPositive(t)
	for _, change := range []func(*NativeDataRunReport){
		func(r *NativeDataRunReport) { r.Outcome = "forged" },
		func(r *NativeDataRunReport) { r.ManifestSHA256 = "forged" },
		func(r *NativeDataRunReport) { r.RunID = "ffffffffffffffffffffffffffffffff" },
		func(r *NativeDataRunReport) { r.Stages[0].Key.MapID++ },
		func(r *NativeDataRunReport) { r.Stages[0].NativeDataComplete = false },
	} {
		raw, _ := json.Marshal(report)
		var altered NativeDataRunReport
		_ = json.Unmarshal(raw, &altered)
		altered.ManifestSHA256 = report.ManifestSHA256
		change(&altered)
		if err := ValidateNativeDataCloseReceipt(root, altered, receipt); !errors.Is(err, ErrNativeDataCloseUntrusted) {
			t.Fatal("changed report accepted", err)
		}
	}
	if err := ValidateNativeDataCloseReceipt(t.TempDir(), report, receipt); !errors.Is(err, ErrNativeDataCloseUntrusted) {
		t.Fatal("cross-root capability accepted", err)
	}
	if err := ValidateNativeDataCloseReceipt(filepath.Join(root, "."), report, receipt); err != nil {
		t.Fatal("equivalent root rejected", err)
	}
	actual, err := ReadNativeDataRun(root, report.RunID)
	if err != nil || actual.ManifestSHA256 != report.ManifestSHA256 {
		t.Fatal(actual, err)
	}
	if err = ValidateNativeDataCloseReceipt(root, actual, nil); !errors.Is(err, ErrNativeDataCloseUntrusted) {
		t.Fatal("disk discovery manufactured provenance", err)
	}
}

func TestNativeDataTrustedCloseCopiedRunBeforeIssuanceCannotMint(t *testing.T) {
	_, run, stage := nativeReceiptSyntheticStage(t, NativeDataOptions{QueueDepth: 64, VerifyNative: func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error { return nil }})
	if _, err := run.SealStage(t.Context(), stage.init.Key, NativeDataTerminal{Outcome: "synthetic_only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := run.SealRun(t.Context(), "synthetic_only", 1); err != nil {
		t.Fatal(err)
	}
	if run.closeReceipt != nil {
		t.Fatal("report-only close issued a capability")
	}
	cloned := reflect.New(reflect.TypeOf(run).Elem()).Interface().(*NativeDataRun)
	reflect.ValueOf(cloned).Elem().Set(reflect.ValueOf(run).Elem())
	if _, p, err := cloned.SealRunWithReceipt(t.Context(), "synthetic_only", 1); !errors.Is(err, ErrNativeDataCloseUntrusted) || p != nil {
		t.Fatal("copied completed report created a source", p, err)
	}
	if _, p, err := run.SealRunWithReceipt(t.Context(), "synthetic_only", 1); err != nil || p == nil {
		t.Fatal("actual original run lost its successful source", p, err)
	}
}

func TestNativeDataTrustedCloseNoVerifierOrPriorGapHasNoReceipt(t *testing.T) {
	for _, withVerifier := range []bool{false, true} {
		options := NativeDataOptions{QueueDepth: 64}
		if withVerifier {
			options.VerifyNative = func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error { return nil }
		}
		_, run, stage := nativeReceiptSyntheticStage(t, options)
		_, _ = run.SealStage(t.Context(), stage.init.Key, NativeDataTerminal{Outcome: "forensic"})
		if withVerifier {
			run.MarkIncomplete("gap_before_close_linearization")
		}
		report, receipt, err := run.SealRunWithReceipt(t.Context(), "forensic", 1)
		if err == nil || receipt != nil || report.NativeDataComplete {
			t.Fatal("missing verifier/negative close minted capability", report, receipt, err)
		}
	}
}

func TestNativeDataTrustedClosePendingTimeoutAndCancellationCannotIssueReceipt(t *testing.T) {
	for _, cancelAtEntry := range []bool{false, true} {
		options, actual := nativeFaultOptions(t, func(f *nativeFaultFile) {
			f.blockAt = 2
			f.entered = make(chan struct{})
			f.release = make(chan struct{})
		})
		options.QueueDepth = 64
		run, err := NewNativeDataRun(t.TempDir(), nativeTestRunID, options)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = run.BeginPublishedStage(t.Context(), nativeTestInit()); err != nil {
			t.Fatal(err)
		}
		f := *actual
		nativeAwait(t, f.entered)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		if cancelAtEntry {
			cancel()
		}
		_, receipt, err := run.SealRunWithReceipt(ctx, "pending_timeout", 1)
		cancel()
		if err == nil || receipt != nil {
			t.Fatal("pending/cancelled close issued capability", receipt, err)
		}
		run.mu.Lock()
		closing := run.closing
		run.mu.Unlock()
		if !closing {
			t.Fatal("cancelled call failed to start the existing background drain")
		}
		close(f.release)
		_, receipt, err = run.SealRunWithReceipt(t.Context(), "pending_timeout", 1)
		if err == nil || receipt != nil {
			t.Fatal("later call erased failed close", receipt, err)
		}
	}
}

func TestNativeDataTrustedCloseIOFailureAndPostCloseSignal(t *testing.T) {
	cause := errors.New("actual receipt fixture primary Write failure")
	options, _ := nativeFaultOptions(t, func(f *nativeFaultFile) { f.failAt = 1; f.writeError = cause })
	run, err := NewNativeDataRun(t.TempDir(), nativeTestRunID, options)
	if err != nil {
		t.Fatal(err)
	}
	if stage, err := run.BeginPublishedStage(t.Context(), nativeTestInit()); stage == nil || !errors.Is(err, cause) {
		t.Fatal(stage, err)
	}
	if _, receipt, err := run.SealRunWithReceipt(t.Context(), "write_failed", 1); !errors.Is(err, cause) || receipt != nil {
		t.Fatal(receipt, err)
	}
	root, closed, report, receipt := nativeReceiptSyntheticPositive(t)
	closed.MarkIncomplete("after_the_immutable_close_boundary")
	if err = ValidateNativeDataCloseReceipt(root, report, receipt); err != nil {
		t.Fatal("post-close signal rewrote immutable success", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, credential, err := closed.SealRunWithReceipt(ctx, "synthetic_only", 1); !errors.Is(err, context.Canceled) || credential != nil {
		t.Fatal("cancelled observer received capability", credential, err)
	}
}
