package contests

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type nativeDataWriteRequest struct {
	body []byte
	ack  chan error
}

type NativeDataStage struct {
	mu, errorMu   sync.Mutex
	init          NativeDataStageInit
	runID, dir    string
	options       NativeDataOptions
	file          nativeDataFile
	queue         chan nativeDataWriteRequest
	workerDone    chan struct{}
	sealDone      chan struct{}
	ordinal       uint64
	reserved      int64
	closing       bool
	terminal      []byte
	firstError    error
	laterErrors   []string
	omittedErrors uint64
	rejected      uint64
	report        NativeDataStageReport
	sealError     error
	pending       [][]byte // owned accepted records; released only after verified tail persistence
}

func normalizedNativeDataOptions(o NativeDataOptions) (NativeDataOptions, error) {
	if o.QueueDepth == 0 {
		o.QueueDepth = 256
	}
	if o.MaxRecordBytes == 0 {
		o.MaxRecordBytes = 1024 * 1024
	}
	if o.MaxStageBytes == 0 {
		o.MaxStageBytes = 64 * 1024 * 1024
	}
	if o.MaxRecords == 0 {
		o.MaxRecords = 500000
	}
	if o.MaxStages == 0 {
		o.MaxStages = 64
	}
	if o.QueueDepth < 1 || o.QueueDepth > 65536 || o.MaxRecordBytes < 256 || o.MaxRecordBytes > nativeDataRecordLimit || o.MaxStageBytes < 1024 || o.MaxStageBytes > nativeDataReadLimit || o.MaxRecords < 2 || o.MaxRecords > 500000 || o.MaxStages > 4096 {
		return o, fmt.Errorf("native journal limits invalid")
	}
	if o.openFile == nil {
		o.openFile = func(path string) (nativeDataFile, error) {
			return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		}
	}
	return o, nil
}

// NewNativeDataStage records exact supplied initialization; missing state is
// retained as evidence and later reported incomplete, never synthesized.
// Once initialization is owned, a failure returns the sealed stage AND error:
// callers must retain that handle to recover any non-durable accepted records.
func NewNativeDataStage(root, runID string, init NativeDataStageInit, options NativeDataOptions) (*NativeDataStage, error) {
	if !ValidID(runID) || init.Key.GameID == 0 || init.Key.StageGameID == 0 || init.Key.Epoch == 0 || init.Key.RoomID == 0 || init.Key.MapID == 0 {
		return nil, fmt.Errorf("native journal stage identity invalid")
	}
	o, err := normalizedNativeDataOptions(options)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(init)
	if err != nil {
		return nil, err
	}
	var frozen NativeDataStageInit
	if err = json.Unmarshal(raw, &frozen); err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "native-data", runID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := o.openFile(filepath.Join(dir, nativeDataStageName(init.Key)+".ndj.part"))
	if err != nil {
		return nil, err
	}
	s := &NativeDataStage{init: frozen, runID: runID, dir: dir, options: o, file: file,
		queue: make(chan nativeDataWriteRequest, o.QueueDepth), workerDone: make(chan struct{}), sealDone: make(chan struct{}), reserved: int64(len(nativeDataMagic))}
	magicError := nativeDataWrite(file, []byte(nativeDataMagic))
	if magicError != nil {
		s.fail(fmt.Errorf("native journal magic write: %w", magicError))
	}
	// Start the worker before enqueueing initialization, including error paths.
	go s.writeLoop(magicError != nil)
	if magicError != nil {
		// Initialization itself was observed even if the primary file's magic
		// failed. Preserve that owned fact in the failed-stage tail as well.
		body, _ := json.Marshal(NativeDataRecord{Ordinal: 1, Lane: "stage-init", Value: raw})
		if len(body) <= o.MaxRecordBytes && int64(len(body)+36)+s.reserved+1024 <= o.MaxStageBytes {
			s.queue <- nativeDataWriteRequest{body: body}
			s.ordinal = 1
			s.reserved += int64(len(body) + 36)
		} else {
			s.fail(ErrNativeDataCapacity)
		}
		_, _ = s.SealStage(context.Background(), NativeDataTerminal{Outcome: "initialization_failed"})
		return s, s.failure()
	}
	if err = s.appendRaw("stage-init", raw); err != nil {
		_, _ = s.SealStage(context.Background(), NativeDataTerminal{Outcome: "initialization_failed"})
		return s, err
	}
	return s, nil
}

func (s *NativeDataStage) fail(err error) {
	if err == nil {
		return
	}
	s.errorMu.Lock()
	if s.firstError == nil {
		s.firstError = err
	} else if len(s.laterErrors) < 64 {
		s.laterErrors = append(s.laterErrors, err.Error())
	} else {
		s.omittedErrors++
	}
	s.errorMu.Unlock()
}

func (s *NativeDataStage) snapshotErrors(report *NativeDataStageReport) {
	s.errorMu.Lock()
	defer s.errorMu.Unlock()
	report.LaterErrors = append([]string(nil), s.laterErrors...)
	report.OmittedLaterErrors = s.omittedErrors
}

func (s *NativeDataStage) failure() error {
	s.errorMu.Lock()
	defer s.errorMu.Unlock()
	return s.firstError
}

func (s *NativeDataStage) appendRaw(lane string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return ErrNativeDataClosed
	}
	if err := s.failure(); err != nil {
		s.errorMu.Lock()
		s.rejected++
		s.errorMu.Unlock()
		return err
	}
	record, err := json.Marshal(NativeDataRecord{Ordinal: s.ordinal + 1, Lane: lane, Value: value})
	if err != nil {
		s.fail(err)
		return err
	}
	if len(record) > s.options.MaxRecordBytes || s.ordinal+2 > s.options.MaxRecords || s.reserved+int64(len(record)+36)+1024 > s.options.MaxStageBytes {
		s.reject()
		return ErrNativeDataCapacity
	}
	select {
	case s.queue <- nativeDataWriteRequest{body: record}:
		s.ordinal++
		s.reserved += int64(len(record) + 36)
		return nil
	default:
		s.reject()
		return ErrNativeDataCapacity
	}
}

func (s *NativeDataStage) reject() {
	s.errorMu.Lock()
	s.rejected++
	s.errorMu.Unlock()
	s.fail(ErrNativeDataCapacity)
}

func (s *NativeDataStage) AppendAcceptedWire(value NativeDataAcceptedWire) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.appendRaw("accepted-wire", data)
}

func (s *NativeDataStage) AppendNativeCapture(value NativeDataCapture) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.appendRaw("native-capture", data)
}

// Flush is an ordered queue barrier followed by Sync. It does not seal or
// certify a stage. Writer failures remain sticky through later close errors.
func (s *NativeDataStage) Flush(ctx context.Context) error {
	ack := make(chan error, 1)
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return ErrNativeDataClosed
	}
	select {
	case s.queue <- nativeDataWriteRequest{ack: ack}:
		s.mu.Unlock()
	case <-ctx.Done():
		s.mu.Unlock()
		s.fail(ctx.Err())
		return ctx.Err()
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		s.fail(ctx.Err())
		return ctx.Err()
	}
}

func (s *NativeDataStage) writeLoop(broken bool) {
	defer close(s.workerDone)
	var previous [32]byte
	for request := range s.queue {
		if request.ack != nil {
			s.fail(s.file.Sync())
			request.ack <- s.failure()
			continue
		}
		if broken {
			s.pending = append(s.pending, request.body)
			continue
		}
		digest, err := nativeDataWriteFrame(s.file, request.body, previous)
		if err != nil {
			s.fail(fmt.Errorf("native journal record write: %w", err))
			broken = true
			s.pending = append(s.pending, request.body)
			continue
		}
		previous = digest
	}
}

func (s *NativeDataStage) SealStage(ctx context.Context, terminal NativeDataTerminal) (NativeDataStageReport, error) {
	raw, err := json.Marshal(terminal)
	if err != nil {
		return NativeDataStageReport{}, err
	}
	s.mu.Lock()
	if s.closing && string(s.terminal) != string(raw) {
		s.mu.Unlock()
		return NativeDataStageReport{}, ErrNativeDataConflict
	}
	if !s.closing {
		s.closing = true
		s.terminal = raw
		// No new append can enter after this point. Enqueue the terminal after
		// every accepted record, then drain before closing or publishing.
		go s.finish(ctx, terminal, raw)
	}
	done := s.sealDone
	s.mu.Unlock()
	select {
	case <-done:
		s.mu.Lock()
		defer s.mu.Unlock()
		result := s.report
		result.Missing = append([]string(nil), result.Missing...)
		result.LaterErrors = append([]string(nil), result.LaterErrors...)
		return result, s.sealError
	case <-ctx.Done():
		s.fail(ctx.Err())
		return NativeDataStageReport{}, ctx.Err()
	}
}

func (s *NativeDataStage) CloseIncomplete(ctx context.Context, reason string) (NativeDataStageReport, error) {
	return s.SealStage(ctx, NativeDataTerminal{Outcome: "incomplete", Missing: []string{reason}})
}

func (s *NativeDataStage) finish(ctx context.Context, terminal NativeDataTerminal, raw []byte) {
	s.mu.Lock()
	body, err := json.Marshal(NativeDataRecord{Ordinal: s.ordinal + 1, Lane: "stage-end", Value: raw})
	if err == nil {
		if len(body) > s.options.MaxRecordBytes || s.reserved+int64(len(body)+36) > s.options.MaxStageBytes {
			err = ErrNativeDataCapacity
		}
	}
	if err != nil {
		s.fail(err)
	} else {
		s.ordinal++
	}
	accepted := s.ordinal
	s.mu.Unlock()
	// Closing already excludes new producers. Never keep the state mutex
	// while waiting for a full queue: callers must promptly see Closed even
	// when the filesystem worker is blocked.
	if err == nil {
		s.queue <- nativeDataWriteRequest{body: body}
	}
	close(s.queue)
	<-s.workerDone
	s.fail(s.file.Sync())
	s.fail(s.file.Close())
	name := nativeDataStageName(s.init.Key) + ".ndj"
	partial := filepath.Join(s.dir, name+".part")
	read, readErr := ReadNativeDataJournal(partial)
	s.fail(readErr)
	report := NativeDataStageReport{Format: NativeDataFormat, RunID: s.runID, Key: s.init.Key, State: "incomplete", Outcome: terminal.Outcome,
		DataFile: name + ".part", DataSHA256: read.SHA256, DataBytes: read.Bytes, LastRecordSHA256: read.LastRecordSHA256, AcceptedRecords: accepted, WrittenRecords: uint64(len(read.Records)), Missing: append([]string(nil), terminal.Missing...)}
	s.persistAcceptedTail(&report)
	s.errorMu.Lock()
	report.RejectedRecords = s.rejected
	s.errorMu.Unlock()
	for _, record := range read.Records {
		if record.Lane == "accepted-wire" {
			report.AcceptedWireRecords++
		}
		if record.Lane == "native-capture" {
			report.NativeRecords++
		}
	}
	report.JournalComplete = s.failure() == nil && accepted == report.WrittenRecords && len(read.Records) >= 2 && read.Records[len(read.Records)-1].Lane == "stage-end"
	if report.JournalComplete {
		if err = nativeDataPublishNoReplace(partial, filepath.Join(s.dir, name)); err != nil {
			s.fail(err)
			report.JournalComplete = false
		} else {
			report.DataFile = name
		}
	}
	recording, missing := nativeDataRecording(s.init, read.Records)
	report.Missing = append(report.Missing, missing...)
	var verificationError error
	if s.options.VerifyNative == nil {
		report.Missing = append(report.Missing, "native_preflight_unavailable")
	}
	if report.JournalComplete && len(report.Missing) == 0 {
		{
			// Pass an owned copy of the persisted initialization, so even an
			// adapter that mutates a slice cannot rewrite our frozen metadata.
			var verificationInit NativeDataStageInit
			_ = json.Unmarshal(read.Records[0].Value, &verificationInit)
			if err = s.options.VerifyNative(ctx, report, verificationInit, recording); err != nil {
				report.Missing = append(report.Missing, "native_preflight_failed")
				report.NativeVerificationError = err.Error()
				verificationError = err
			} else {
				report.NativeDataComplete = true
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.failure(); err != nil {
		report.FirstError = err.Error()
		report.JournalComplete = false
		report.NativeDataComplete = false
	}
	if report.JournalComplete && report.NativeDataComplete {
		report.State = "sealed"
	}
	s.snapshotErrors(&report)
	if err = nativeDataAtomicJSON(filepath.Join(s.dir, nativeDataStageName(s.init.Key)+".seal.json"), report); err != nil {
		s.fail(err)
		report.State = "incomplete"
		report.JournalComplete = false
		report.NativeDataComplete = false
		report.FirstError = s.failure().Error()
		s.snapshotErrors(&report)
		// Preserve a separate failure receipt when the original publication
		// path alone is blocked. Failure here never replaces the first cause.
		if failureErr := nativeDataAtomicJSON(filepath.Join(s.dir, nativeDataStageName(s.init.Key)+".seal.failed.json"), report); failureErr != nil {
			s.fail(failureErr)
			s.snapshotErrors(&report)
		}
		// Preserve the data and attempted manifest. Never erase a partial file
		// or rewrite another seal to recover from a failed publication.
	}
	s.report = report
	s.sealError = s.failure()
	if s.sealError == nil && verificationError != nil {
		s.sealError = verificationError
	}
	if s.sealError == nil && !report.NativeDataComplete {
		s.sealError = ErrNativeDataIncomplete
	}
	close(s.sealDone)
}
