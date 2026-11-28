package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
)

// nativeDataHookQueue is the single bounded ordering boundary between room/
// transport hooks and journal I/O. Opening, draining, Sync and Close all run
// on its one worker. No request handler waits for disk I/O or a verifier.
// This queue is NOT a native recording verifier or a trusted upload receipt.
type nativeDataHookQueue struct {
	mu                 sync.Mutex
	requests           chan nativeDataHookRequest
	done               chan struct{}
	closing            bool
	closeArgs          nativeDataHookClose
	stage              contests.NativeDataStageKey
	stageOpen          bool
	accepted           uint64
	rejected           uint64
	queuedBytes        int
	ownedRequests      int
	fixedBytes         int
	recovery           []nativeDataHookRequest
	recoveryStages     [4096]*contests.NativeDataStage
	recoveryStageCount int
	recoveryExporting  bool
	firstErr           error
	report             nativeDataHookReport
	open               func() (*contests.NativeDataRun, error)
	run                *contests.NativeDataRun // published under mu; MarkIncomplete is non-IO
}

type nativeDataHookClose struct {
	outcome string
	stages  uint32
}

type nativeDataHookReport struct {
	Run                    contests.NativeDataRunReport
	RunManifestSHA256      string // actual run.seal.json bytes; Run's JSON omits its digest
	AcceptedHooks          uint64
	RejectedHooks          uint64
	FirstError             string
	CaptureComplete        bool
	RecoveryRecords        uint64
	RecoveryPayloadBytes   int
	RecoveryFootprintBytes int
	CorePendingRecords     uint64
	CorePendingBytes       int64
	RecoveryFile           string
	RecoverySHA256         string
	RecoveryFileBytes      int64
	RecoveredRecords       uint64
	RecoveryError          string
}

type nativeDataHookRequest struct {
	kind     byte
	key      contests.NativeDataStageKey
	init     contests.NativeDataStageInit
	wire     contests.NativeDataAcceptedWire
	capture  contests.NativeDataCapture
	terminal contests.NativeDataTerminal
	bytes    int
	ordinal  uint64
}

const (
	nativeDataHookBegin byte = iota + 1
	nativeDataHookWire
	nativeDataHookCapture
	nativeDataHookSeal
)

const nativeDataHookMaxQueuedBytes = 8 * 1024 * 1024
const nativeDataHookMaxWireBytes = 64 * 1024

func newNativeDataHookQueue(depth int, open func() (*contests.NativeDataRun, error)) (*nativeDataHookQueue, error) {
	if depth < 1 || depth > 4096 || open == nil {
		return nil, fmt.Errorf("native hook queue configuration invalid")
	}
	// Budget the fixed channel slots as well as owned variable backing data.
	// Go allocator bookkeeping, goroutine stacks and filesystem buffers are
	// separate runtime overhead; this is not a whole-process RSS limit.
	slots := 2*depth*int(unsafe.Sizeof(nativeDataHookRequest{})) + int(unsafe.Sizeof([4096]*contests.NativeDataStage{})) + nativeHookRecoveryScratchBytes
	if slots >= nativeDataHookMaxQueuedBytes {
		return nil, fmt.Errorf("native hook queue slots exceed byte budget")
	}
	q := &nativeDataHookQueue{requests: make(chan nativeDataHookRequest, depth), recovery: make([]nativeDataHookRequest, 0, depth), done: make(chan struct{}), open: open, queuedBytes: slots, fixedBytes: slots}
	go q.writeLoop()
	return q, nil
}

func (q *nativeDataHookQueue) failLocked(err error) {
	if q.firstErr == nil && err != nil {
		q.firstErr = err
		if q.run != nil {
			q.run.MarkIncomplete("server_hook_gap_or_error: " + err.Error())
		}
	}
}

func (q *nativeDataHookQueue) fail(err error) {
	q.mu.Lock()
	q.failLocked(err)
	q.mu.Unlock()
}

func (q *nativeDataHookQueue) checkCapacityLocked(size int) error {
	if q.closing {
		return contests.ErrNativeDataClosed
	}
	if size < 0 || size > nativeDataHookMaxQueuedBytes || q.queuedBytes > nativeDataHookMaxQueuedBytes-size || q.ownedRequests == cap(q.requests) {
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
	return nil
}

func (q *nativeDataHookQueue) enqueueLocked(request nativeDataHookRequest) error {
	if err := q.checkCapacityLocked(request.bytes); err != nil {
		return err
	}
	request.ordinal = q.accepted + 1
	select {
	case q.requests <- request:
		q.accepted++
		q.queuedBytes += request.bytes
		q.ownedRequests++
		return nil
	default:
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
}

// BeginPublishedStage receives an actual published stage identity from the
// owner. It never calculates a wire ID or epoch from the previous map.
func (q *nativeDataHookQueue) BeginPublishedStage(init contests.NativeDataStageInit) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closing {
		return contests.ErrNativeDataClosed
	}
	if q.stageOpen || init.Key.GameID == 0 || init.Key.StageGameID == 0 || init.Key.Epoch == 0 || init.Key.RoomID == 0 || init.Key.MapID == 0 {
		q.failLocked(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	// Bound all variable-sized initialization before taking ownership copies.
	if len(init.Resources) > 256 || len(init.Roster) > 8 || len(init.ServerCombat) > 8 || len(init.InitialExtensions) > 32 || len(init.GameBeginWire) > nativeDataHookMaxWireBytes || len(init.SourceRevision) > 256 || len(init.PerspectiveID) > 128 || len(init.SourceInventoryWitness) > nativeDataHookMaxWireBytes {
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
	size := len(init.GameBeginWire) + len(init.SourceRevision) + len(init.PerspectiveID) + len(init.SourceInventoryWitness) +
		len(init.Resources)*int(unsafe.Sizeof(contests.NativeDataResource{})) +
		len(init.Roster)*int(unsafe.Sizeof(contests.NativeDataPlayer{})) +
		len(init.ServerCombat)*int(unsafe.Sizeof(game.AdventureCombatSelection{})) +
		len(init.InitialExtensions)*int(unsafe.Sizeof(contests.NativeDataExtension{}))
	for _, resource := range init.Resources {
		if len(resource.Name) > 512 || len(resource.SHA256) > 64 {
			q.rejected++
			q.failLocked(contests.ErrNativeDataCapacity)
			return contests.ErrNativeDataCapacity
		}
		size += len(resource.Name) + len(resource.SHA256)
	}
	for _, extension := range init.InitialExtensions {
		if len(extension.Wire) > nativeDataHookMaxWireBytes {
			q.rejected++
			q.failLocked(contests.ErrNativeDataCapacity)
			return contests.ErrNativeDataCapacity
		}
		size += len(extension.Wire)
	}
	if err := q.checkCapacityLocked(size); err != nil {
		return err
	}
	init.SourceRevision = strings.Clone(init.SourceRevision)
	init.PerspectiveID = strings.Clone(init.PerspectiveID)
	init.SourceInventoryWitness = cloneNativeHookBytes(init.SourceInventoryWitness)
	resources := make([]contests.NativeDataResource, len(init.Resources))
	copy(resources, init.Resources)
	init.Resources = resources
	for i := range init.Resources {
		init.Resources[i].Name = strings.Clone(init.Resources[i].Name)
		init.Resources[i].SHA256 = strings.Clone(init.Resources[i].SHA256)
	}
	roster := make([]contests.NativeDataPlayer, len(init.Roster))
	copy(roster, init.Roster)
	init.Roster = roster
	combat := make([]game.AdventureCombatSelection, len(init.ServerCombat))
	copy(combat, init.ServerCombat)
	init.ServerCombat = combat
	init.GameBeginWire = cloneNativeHookBytes(init.GameBeginWire)
	extensions := make([]contests.NativeDataExtension, len(init.InitialExtensions))
	copy(extensions, init.InitialExtensions)
	init.InitialExtensions = extensions
	for i := range init.InitialExtensions {
		init.InitialExtensions[i].Wire = cloneNativeHookBytes(init.InitialExtensions[i].Wire)
	}
	if err := q.enqueueLocked(nativeDataHookRequest{kind: nativeDataHookBegin, key: init.Key, init: init, bytes: size}); err != nil {
		return err
	}
	q.stage, q.stageOpen = init.Key, true
	return nil
}

func (q *nativeDataHookQueue) stageLocked(key contests.NativeDataStageKey) error {
	if q.closing {
		return contests.ErrNativeDataClosed
	}
	if !q.stageOpen || key != q.stage {
		q.failLocked(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	return nil
}

func (q *nativeDataHookQueue) AppendAcceptedWire(key contests.NativeDataStageKey, wire contests.NativeDataAcceptedWire) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.stageLocked(key); err != nil {
		return err
	}
	if len(wire.Wire) > nativeDataHookMaxWireBytes || len(wire.Transport) > 32 || len(wire.WireBoundary) > 64 {
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
	size := len(wire.Wire) + len(wire.Transport) + len(wire.WireBoundary)
	if err := q.checkCapacityLocked(size); err != nil {
		return err
	}
	wire.Wire = cloneNativeHookBytes(wire.Wire)
	wire.Transport, wire.WireBoundary = strings.Clone(wire.Transport), strings.Clone(wire.WireBoundary)
	return q.enqueueLocked(nativeDataHookRequest{kind: nativeDataHookWire, key: key, wire: wire, bytes: size})
}

func (q *nativeDataHookQueue) AppendNativeCapture(key contests.NativeDataStageKey, capture contests.NativeDataCapture) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.stageLocked(key); err != nil {
		return err
	}
	if len(capture.Body) > nativeDataHookMaxWireBytes || len(capture.Kind) > 32 || len(capture.CaptureID) > 128 || len(capture.CaptureSessionID) > 128 || len(capture.PerspectiveID) > 128 || len(capture.ApplyID) > 128 || len(capture.ApplyWitness) > nativeDataHookMaxWireBytes || len(capture.SourceEnvelope) > nativeDataHookMaxWireBytes || len(capture.SourceEndWitness) > nativeDataHookMaxWireBytes || len(capture.ApplyEndWitness) > nativeDataHookMaxWireBytes {
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
	size := len(capture.Body) + len(capture.Kind) + len(capture.CaptureID) + len(capture.CaptureSessionID) + len(capture.PerspectiveID) + len(capture.ApplyID) + len(capture.ApplyWitness) + len(capture.SourceEnvelope) + len(capture.SourceEndWitness) + len(capture.ApplyEndWitness)
	if err := q.checkCapacityLocked(size); err != nil {
		return err
	}
	capture.Body = cloneNativeHookBytes(capture.Body)
	capture.Kind, capture.CaptureID = strings.Clone(capture.Kind), strings.Clone(capture.CaptureID)
	capture.CaptureSessionID, capture.PerspectiveID, capture.ApplyID = strings.Clone(capture.CaptureSessionID), strings.Clone(capture.PerspectiveID), strings.Clone(capture.ApplyID)
	capture.ApplyWitness, capture.SourceEnvelope = cloneNativeHookBytes(capture.ApplyWitness), cloneNativeHookBytes(capture.SourceEnvelope)
	capture.SourceEndWitness, capture.ApplyEndWitness = cloneNativeHookBytes(capture.SourceEndWitness), cloneNativeHookBytes(capture.ApplyEndWitness)
	return q.enqueueLocked(nativeDataHookRequest{kind: nativeDataHookCapture, key: key, capture: capture, bytes: size})
}

func (q *nativeDataHookQueue) SealStage(key contests.NativeDataStageKey, terminal contests.NativeDataTerminal) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.stageLocked(key); err != nil {
		return err
	}
	if len(terminal.Outcome) > 128 || len(terminal.Missing) > 128 {
		q.rejected++
		q.failLocked(contests.ErrNativeDataCapacity)
		return contests.ErrNativeDataCapacity
	}
	count := len(terminal.Missing)
	if q.firstErr != nil {
		count++
	}
	size := count*int(unsafe.Sizeof("")) + len(terminal.Outcome)
	for _, reason := range terminal.Missing {
		if len(reason) > 512 {
			q.rejected++
			q.failLocked(contests.ErrNativeDataCapacity)
			return contests.ErrNativeDataCapacity
		}
		size += len(reason)
	}
	if q.firstErr != nil {
		size += len("server_hook_gap_or_error")
	}
	if err := q.checkCapacityLocked(size); err != nil {
		return err
	}
	missing := make([]string, count)
	for i, reason := range terminal.Missing {
		missing[i] = strings.Clone(reason)
	}
	if q.firstErr != nil {
		missing[count-1] = "server_hook_gap_or_error"
	}
	terminal.Missing, terminal.Outcome = missing, strings.Clone(terminal.Outcome)
	if err := q.enqueueLocked(nativeDataHookRequest{kind: nativeDataHookSeal, key: key, terminal: terminal, bytes: size}); err != nil {
		return err
	}
	q.stageOpen = false
	return nil
}

// Close stops admission and drains all previously accepted hooks. A caller
// timeout does not delete evidence, kill the worker or turn a queued seal into
// a successful receipt. Repeating the identical close is safe; changing its
// outcome or expected stage count is a conflict.
func (q *nativeDataHookQueue) Close(ctx context.Context, outcome string, expectedStages uint32) (nativeDataHookReport, error) {
	if len(outcome) > 128 || expectedStages > 4096 {
		return nativeDataHookReport{}, contests.ErrNativeDataCapacity
	}
	q.mu.Lock()
	args := nativeDataHookClose{outcome: strings.Clone(outcome), stages: expectedStages}
	if q.closing && q.closeArgs != args {
		q.mu.Unlock()
		return nativeDataHookReport{}, contests.ErrNativeDataConflict
	}
	if !q.closing {
		q.closing = true
		q.closeArgs = args
		close(q.requests)
	}
	q.mu.Unlock()
	select {
	case <-q.done:
		q.mu.Lock()
		defer q.mu.Unlock()
		// The report's nested stage/missing slices are not exposed by value.
		report := cloneNativeDataHookReport(q.report)
		if q.firstErr != nil {
			return report, q.firstErr
		}
		if !report.CaptureComplete {
			return report, contests.ErrNativeDataIncomplete
		}
		return report, nil
	case <-ctx.Done():
		return nativeDataHookReport{}, ctx.Err()
	}
}

func cloneNativeHookBytes(source []byte) []byte {
	if source == nil {
		return nil
	}
	copyBytes := make([]byte, len(source))
	copy(copyBytes, source)
	return copyBytes
}

func cloneNativeDataHookReport(report nativeDataHookReport) nativeDataHookReport {
	report.Run.Missing = append([]string(nil), report.Run.Missing...)
	report.Run.LaterErrors = append([]string(nil), report.Run.LaterErrors...)
	report.Run.Stages = append([]contests.NativeDataStageReport(nil), report.Run.Stages...)
	for i := range report.Run.Stages {
		report.Run.Stages[i].Missing = append([]string(nil), report.Run.Stages[i].Missing...)
		report.Run.Stages[i].LaterErrors = append([]string(nil), report.Run.Stages[i].LaterErrors...)
	}
	return report
}

func (q *nativeDataHookQueue) writeLoop() {
	defer close(q.done)
	run, err := q.open()
	if err == nil && run == nil {
		err = fmt.Errorf("native journal factory returned no run")
	}
	if err != nil {
		q.fail(fmt.Errorf("open native hook journal: %w", err))
	}
	q.mu.Lock()
	q.run = run
	if run != nil && q.firstErr != nil {
		run.MarkIncomplete("server_hook_gap_or_error: " + q.firstErr.Error())
	}
	q.mu.Unlock()
	var current contests.NativeDataStageKey
	stageOpen := false
	for request := range q.requests {
		if run == nil {
			q.retainRecovery(request)
			continue // Ownership and budget remain until independently durable.
		}
		var opErr error
		acceptedByCore := false
		switch request.kind {
		case nativeDataHookBegin:
			var stage *contests.NativeDataStage
			stage, opErr = run.BeginPublishedStage(context.Background(), request.init)
			if stage != nil {
				q.keepRecoveryStage(stage)
			}
			if opErr == nil {
				current, stageOpen = request.key, true
			}
		case nativeDataHookWire:
			opErr = run.AppendAcceptedWire(request.key, request.wire)
		case nativeDataHookCapture:
			opErr = run.AppendNativeCapture(request.key, request.capture)
		case nativeDataHookSeal:
			var sealed contests.NativeDataStageReport
			sealed, opErr = run.SealStage(context.Background(), request.key, request.terminal)
			acceptedByCore = errors.Is(opErr, contests.ErrNativeDataIncomplete) && sealed.JournalComplete && sealed.PendingRecords == 0
			stageOpen = false
		default:
			opErr = fmt.Errorf("native hook kind invalid")
		}
		if opErr != nil && !errors.Is(opErr, contests.ErrNativeDataIncomplete) {
			q.fail(opErr)
		}
		if opErr == nil || acceptedByCore {
			q.releaseAcceptedRequest(request)
		} else {
			q.retainRecovery(request)
		}
	}
	q.mu.Lock()
	args, firstErr := q.closeArgs, q.firstErr
	q.mu.Unlock()
	var report contests.NativeDataRunReport
	if run != nil {
		if stageOpen {
			missing := []string{"server_shutdown_or_match_closed_without_stage_terminal"}
			if firstErr != nil {
				missing = append(missing, "server_hook_gap_or_error")
			}
			_, sealErr := run.SealStage(context.Background(), current, contests.NativeDataTerminal{Outcome: args.outcome, Missing: missing})
			if sealErr != nil && !errors.Is(sealErr, contests.ErrNativeDataIncomplete) {
				q.fail(sealErr)
			}
		}
		var sealErr error
		report, sealErr = run.SealRun(context.Background(), args.outcome, args.stages)
		if sealErr != nil && !errors.Is(sealErr, contests.ErrNativeDataIncomplete) {
			q.fail(sealErr)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.report = nativeDataHookReport{Run: report, RunManifestSHA256: report.ManifestSHA256, AcceptedHooks: q.accepted, RejectedHooks: q.rejected}
	q.report.RecoveryRecords = uint64(len(q.recovery))
	q.report.RecoveryPayloadBytes = q.queuedBytes - q.fixedBytes
	q.report.RecoveryFootprintBytes = q.queuedBytes
	for _, stage := range report.Stages {
		q.report.CorePendingRecords += stage.PendingRecords
		q.report.CorePendingBytes += stage.PendingBytes
	}
	if q.firstErr != nil {
		q.report.FirstError = q.firstErr.Error()
	}
	q.report.CaptureComplete = q.firstErr == nil && q.rejected == 0 && len(q.recovery) == 0 && q.report.CorePendingRecords == 0 && report.NativeDataComplete
}
