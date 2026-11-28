package contests

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type NativeDataRunReport struct {
	Format             string
	RunID              string
	Outcome            string
	ExpectedStages     uint32
	Stages             []NativeDataStageReport
	NativeDataComplete bool
	Missing            []string
	FirstError         string
	LaterErrors        []string
	OmittedLaterErrors uint64
	ManifestSHA256     string `json:"-"`
}

type NativeDataRun struct {
	self          *NativeDataRun
	mu            sync.Mutex
	errorMu       sync.Mutex
	root, id      string
	options       NativeDataOptions
	stages        []*NativeDataStage
	firstError    error
	laterErrors   []string
	omittedErrors uint64
	errorRevision uint64
	finalized     bool // errorMu; the immutable close decision and closeDone agree
	closing       bool
	closeInput    string
	closeDone     chan struct{}
	report        NativeDataRunReport
	closeError    error
	closeReceipt  *NativeDataCloseReceipt
}

func NewNativeDataRun(root, id string, options NativeDataOptions) (*NativeDataRun, error) {
	if !ValidID(id) {
		return nil, fmt.Errorf("native journal run identity invalid")
	}
	o, err := normalizedNativeDataOptions(options)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(root, "native-data")
	if err = os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	if err = os.Mkdir(filepath.Join(base, id), 0700); err != nil {
		return nil, err
	}
	root, err = nativeDataCanonicalRoot(root)
	if err != nil {
		return nil, err
	}
	run := &NativeDataRun{root: root, id: id, options: o, closeDone: make(chan struct{})}
	run.self = run
	return run, nil
}

func (r *NativeDataRun) recordFailure(err error) {
	r.errorMu.Lock()
	defer r.errorMu.Unlock()
	if r.finalized || err == nil || err == ErrNativeDataIncomplete {
		return
	}
	r.errorRevision++
	if r.firstError == nil {
		r.firstError = err
	} else {
		if len(r.laterErrors) < 64 {
			r.laterErrors = append(r.laterErrors, err.Error())
		} else {
			r.omittedErrors++
		}
	}
}

// MarkIncomplete is the non-IO failure signal for an upstream observation
// queue overflow or missing lifecycle hook. It does not wait for a stage's
// disk/close mutex; the first actual failure remains sticky.
// Signals after closeDone do not mutate the immutable result.
func (r *NativeDataRun) MarkIncomplete(reason string) {
	if reason == "" {
		reason = "upstream_recording_gap"
	}
	r.recordFailure(errors.New(reason))
}

func (r *NativeDataRun) failure() error {
	r.errorMu.Lock()
	defer r.errorMu.Unlock()
	return r.firstError
}

// These are the run's first-observed errors, not a reconstructed chronology
// across stage worker threads. Stage-local causes remain in each stage report.
func (r *NativeDataRun) snapshotErrorsLocked(report *NativeDataRunReport) {
	if r.firstError != nil {
		report.FirstError = r.firstError.Error()
		report.NativeDataComplete = false
	}
	report.LaterErrors = append([]string(nil), r.laterErrors...)
	report.OmittedLaterErrors = r.omittedErrors
}

// The owner should seal the old stage BEFORE publishing a transition, then
// call this with the actual newly published wire state. If it omits the first
// step, this method drains the old stage and explicitly marks that boundary
// incomplete before recording the new stage. It never guesses nextWire.
func (r *NativeDataRun) BeginPublishedStage(ctx context.Context, init NativeDataStageInit) (*NativeDataStage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, ErrNativeDataClosed
	}
	if len(r.stages) > 0 {
		old := r.stages[len(r.stages)-1]
		if init.Key == old.init.Key {
			a, _ := json.Marshal(init)
			b, _ := json.Marshal(old.init)
			if string(a) == string(b) {
				return old, old.failure()
			}
			r.recordFailure(ErrNativeDataConflict)
			return nil, ErrNativeDataConflict
		}
		if init.Key.Epoch <= old.init.Key.Epoch || init.Key.GameID != old.init.Key.GameID || init.Key.RoomID != old.init.Key.RoomID {
			r.recordFailure(ErrNativeDataConflict)
			return nil, ErrNativeDataConflict
		}
		old.mu.Lock()
		closing := old.closing
		old.mu.Unlock()
		if !closing {
			_, err := old.CloseIncomplete(ctx, "stage_transition_without_terminal")
			r.recordFailure(err)
		} else {
			select {
			case <-old.sealDone:
			case <-ctx.Done():
				r.recordFailure(ctx.Err())
				return nil, ctx.Err()
			}
		}
	}
	if uint32(len(r.stages)) >= r.options.MaxStages {
		r.recordFailure(ErrNativeDataCapacity)
		return nil, ErrNativeDataCapacity
	}
	stage, err := NewNativeDataStage(r.root, r.id, init, r.options)
	// Failed construction can still own accepted initialization that could not
	// reach disk. Retain and return its recovery handle rather than losing it.
	if stage != nil {
		r.stages = append(r.stages, stage)
	}
	if err != nil {
		r.recordFailure(err)
		return stage, err
	}
	return stage, nil
}

func (r *NativeDataRun) stageLocked(key NativeDataStageKey) (*NativeDataStage, error) {
	if r.closing {
		return nil, ErrNativeDataClosed
	}
	if len(r.stages) == 0 || r.stages[len(r.stages)-1].init.Key != key {
		r.recordFailure(ErrNativeDataConflict)
		return nil, ErrNativeDataConflict
	}
	return r.stages[len(r.stages)-1], nil
}

func (r *NativeDataRun) AppendAcceptedWire(key NativeDataStageKey, value NativeDataAcceptedWire) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.stageLocked(key)
	if err == nil {
		err = s.AppendAcceptedWire(value)
	}
	r.recordFailure(err)
	return err
}

func (r *NativeDataRun) AppendNativeCapture(key NativeDataStageKey, value NativeDataCapture) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, err := r.stageLocked(key)
	if err == nil {
		err = s.AppendNativeCapture(value)
	}
	r.recordFailure(err)
	return err
}

func (r *NativeDataRun) SealStage(ctx context.Context, key NativeDataStageKey, terminal NativeDataTerminal) (NativeDataStageReport, error) {
	r.mu.Lock()
	s, err := r.stageLocked(key)
	r.mu.Unlock()
	if err != nil {
		return NativeDataStageReport{}, err
	}
	report, err := s.SealStage(ctx, terminal)
	r.mu.Lock()
	r.recordFailure(err)
	r.mu.Unlock()
	return report, err
}

func (r *NativeDataRun) SealRun(ctx context.Context, outcome string, expectedStages uint32) (NativeDataRunReport, error) {
	input := fmt.Sprintf("%s/%d", outcome, expectedStages)
	r.mu.Lock()
	if r.closing && input != r.closeInput {
		r.mu.Unlock()
		return NativeDataRunReport{}, ErrNativeDataConflict
	}
	if !r.closing {
		r.closing = true
		r.closeInput = input
		go r.finishRun(ctx, outcome, expectedStages)
	}
	done := r.closeDone
	r.mu.Unlock()
	select {
	case <-done:
		r.mu.Lock()
		defer r.mu.Unlock()
		// Deep copy prevents a caller from mutating a cached immutable seal.
		raw, _ := json.Marshal(r.report)
		var copy NativeDataRunReport
		_ = json.Unmarshal(raw, &copy)
		copy.ManifestSHA256 = r.report.ManifestSHA256
		return copy, r.closeError
	case <-ctx.Done():
		r.recordFailure(ctx.Err())
		return NativeDataRunReport{}, ctx.Err()
	}
}

func (r *NativeDataRun) finishRun(ctx context.Context, outcome string, expected uint32) {
	report := NativeDataRunReport{Format: NativeDataFormat, RunID: r.id, Outcome: outcome, ExpectedStages: expected, NativeDataComplete: true}
	for _, stage := range r.stages {
		stage.mu.Lock()
		closing := stage.closing
		stage.mu.Unlock()
		if !closing {
			_, _ = stage.CloseIncomplete(ctx, "run_closed_without_stage_terminal")
		}
		// SealStage keeps draining in the background after a caller timeout.
		// Do not publish a run manifest until every accepted queue has stopped.
		<-stage.sealDone
		stage.mu.Lock()
		snapshot := stage.report
		stage.mu.Unlock()
		r.mu.Lock()
		r.recordFailure(stage.failure())
		r.mu.Unlock()
		report.Stages = append(report.Stages, snapshot)
		for _, reason := range snapshot.Missing {
			report.Missing = append(report.Missing, fmt.Sprintf("stage_%d:%s", snapshot.Key.Epoch, reason))
		}
		if !snapshot.NativeDataComplete {
			report.NativeDataComplete = false
		}
	}
	if expected == 0 || expected != uint32(len(report.Stages)) {
		report.NativeDataComplete = false
		report.Missing = append(report.Missing, "stage_coverage_mismatch")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.errorMu.Lock()
	r.snapshotErrorsLocked(&report)
	publishedRevision := r.errorRevision
	r.errorMu.Unlock()
	path := filepath.Join(r.root, "native-data", r.id, "run.seal.json")
	if err := nativeDataAtomicJSON(path, report); err != nil {
		r.recordFailure(err)
		report.NativeDataComplete = false
		report.FirstError = r.failure().Error()
	} else {
		// The public SHA is of actual published bytes, not a second JSON
		// serialization. Persistence compares both those bytes and their value.
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			r.recordFailure(readErr)
			report.NativeDataComplete = false
			report.FirstError = r.failure().Error()
		} else {
			digest := sha256.Sum256(body)
			report.ManifestSHA256 = hex.EncodeToString(digest[:])
		}
	}
	// A non-IO signal may arrive while Marshal/Write/Sync/Link/Read is running.
	// Never hold errorMu across those operations. A changed error snapshot
	// invalidates the attempted seal with a separate immutable receipt, leaving
	// its exact original bytes intact. Readers reject even a partial receipt.
	r.errorMu.Lock()
	if publishedRevision != r.errorRevision {
		r.snapshotErrorsLocked(&report)
		report.NativeDataComplete = false
		attemptSHA := report.ManifestSHA256
		report.ManifestSHA256 = ""
		r.errorMu.Unlock()
		if err := nativeDataInvalidateRun(filepath.Join(r.root, "native-data", r.id), report, attemptSHA); err != nil {
			r.recordFailure(fmt.Errorf("invalidate native run publication: %w", err))
		}
		r.errorMu.Lock()
		// Receipt diagnostics are a snapshot; the returned errors include every
		// signal accepted before this short, non-IO finalization boundary.
		r.snapshotErrorsLocked(&report)
	}
	r.report = report
	r.closeError = r.firstError
	if r.closeError == nil && !report.NativeDataComplete {
		r.closeError = ErrNativeDataIncomplete
	}
	r.finalized = true
	close(r.closeDone)
	r.errorMu.Unlock()
}

func nativeDataInvalidateRun(dir string, report NativeDataRunReport, attemptSHA string) error {
	path := filepath.Join(dir, "run.seal.invalid.json")
	// Publish a bounded rejection receipt first. Large outcomes/error diagnostics
	// must not prevent readers from noticing the immutable seal is invalidated.
	receipt := struct {
		Format, RunID, Reason, AttemptSHA256, FirstErrorSHA256 string
		FirstErrorBytes                                        int
	}{NativeDataFormat, report.RunID, "errors_changed_during_publication", attemptSHA, "", len(report.FirstError)}
	digest := sha256.Sum256([]byte(report.FirstError))
	receipt.FirstErrorSHA256 = hex.EncodeToString(digest[:])
	if err := nativeDataAtomicJSON(path, receipt); err != nil {
		return err
	}
	return nativeDataAtomicJSON(filepath.Join(dir, "run.seal.invalid.details.json"), report)
}
