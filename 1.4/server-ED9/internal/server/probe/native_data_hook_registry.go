package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"qqtang/internal/game/contests"
)

// The registry is optional and process-local. A recorder failure never rejects
// gameplay or changes a score, reward, session or transport counter. Its
// caller supplies only already-authorized server observations. Network data
// cannot install an open factory or a native verifier.
type nativeDataHookRegistry struct {
	mu           sync.Mutex
	closed       bool
	depth        int
	maxActive    int
	open         func(string) (*contests.NativeDataRun, error)
	onClosed     func(string, nativeDataHookReport, error)
	onRecovery   func(context.Context, string, *nativeDataHookQueue) error
	onShutdown   func()
	shutdownOnce sync.Once
	gaps         [1 << 16]bool
	firstFailure error
	active       map[uint32]*nativeDataHookMatch
	rooms        map[uint16]*nativeDataHookMatch
}

type nativeDataHookMatch struct {
	id           string
	queue        *nativeDataHookQueue
	key          contests.NativeDataStageKey
	roster       map[uint16]uint32
	arrival      uint64
	rejected     uint64
	finalized    bool
	recovering   bool
	recoveryDone chan struct{}
	closing      bool
	closed       chan struct{}
	report       nativeDataHookReport
	err          error
}

func newNativeDataHookRegistry(depth, maxActive int, open func(string) (*contests.NativeDataRun, error), onClosed func(string, nativeDataHookReport, error)) (*nativeDataHookRegistry, error) {
	if depth < 1 || depth > 4096 || maxActive < 1 || maxActive > 64 || open == nil {
		return nil, fmt.Errorf("native hook registry configuration invalid")
	}
	return &nativeDataHookRegistry{depth: depth, maxActive: maxActive, open: open, onClosed: onClosed,
		active: make(map[uint32]*nativeDataHookMatch), rooms: make(map[uint16]*nativeDataHookMatch)}, nil
}

// BeginPublishedStage binds the actual stable game, wire stage and room before
// clients can emit that stage. Caller-owned bytes are copied by the queue.
// runID is the existing server-generated contest ID or a fresh server ID.
func (r *nativeDataHookRegistry) BeginPublishedStage(runID string, init contests.NativeDataStageInit) error {
	if !contests.ValidID(runID) || init.Key.GameID == 0 || init.Key.StageGameID == 0 || init.Key.MapID == 0 || init.Key.RoomID == 0 {
		return contests.ErrNativeDataConflict
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return contests.ErrNativeDataClosed
	}
	entry := r.active[init.Key.GameID]
	created := false
	if entry == nil {
		if len(r.active) >= r.maxActive {
			r.gaps[init.Key.RoomID] = true
			if r.firstFailure == nil {
				r.firstFailure = contests.ErrNativeDataCapacity
			}
			return contests.ErrNativeDataCapacity
		}
		if old := r.rooms[init.Key.RoomID]; old != nil && !old.closing {
			old.queue.fail(contests.ErrNativeDataConflict)
			return contests.ErrNativeDataConflict
		}
		queue, err := newNativeDataHookQueue(r.depth, func() (*contests.NativeDataRun, error) { return r.open(runID) })
		if err != nil {
			return err
		}
		entry = &nativeDataHookMatch{id: runID, queue: queue, closed: make(chan struct{})}
		r.active[init.Key.GameID] = entry
		created = true
	}
	if entry.closing || entry.id != runID || entry.key.RoomID != 0 && entry.key.RoomID != init.Key.RoomID {
		entry.queue.fail(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	wantEpoch := entry.key.Epoch + 1
	if init.Key.Epoch != 0 && init.Key.Epoch != wantEpoch {
		entry.rejected++
		entry.queue.fail(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	init.Key.Epoch = wantEpoch // logical owner epoch; never calculate a wire GameID
	if err := entry.queue.BeginPublishedStage(init); err != nil {
		if created {
			r.startCloseLocked(init.Key.GameID, entry, "initialization_failed", 1)
		}
		return err
	}
	entry.key = init.Key
	if r.gaps[init.Key.RoomID] {
		entry.rejected++
		entry.queue.fail(errors.New("accepted_input_before_published_stage_hook"))
		r.gaps[init.Key.RoomID] = false
	}
	if init.SourceRevision == "" || len(init.Resources) == 0 {
		entry.queue.fail(errors.New("source_or_resource_pins_unverified"))
	}
	entry.roster = make(map[uint16]uint32, len(init.Roster))
	for _, player := range init.Roster {
		entry.roster[player.PlayerID] = player.UIN
	}
	r.rooms[init.Key.RoomID] = entry
	return nil
}

// AppendAcceptedWire records one original accepted datagram/frame before
// recipient fanout. Repeats are retained. ArrivalOrdinal is allocated before
// queue admission and is independent of every native/outer transport word.
// The explicit room+published wire lookup avoids reading mutable session
// CurrentGameID without its mutex in the UDP path.
func (r *nativeDataHookRegistry) AppendAcceptedWire(roomID uint16, wireStageID uint32, wire contests.NativeDataAcceptedWire) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.rooms[roomID]
	if r.closed || entry == nil || entry.closing {
		r.gaps[roomID] = true
		if r.firstFailure == nil {
			r.firstFailure = errors.New("accepted_hook_without_open_published_stage")
		}
		if entry != nil && !entry.finalized {
			entry.rejected++
			entry.queue.fail(errors.New("accepted_hook_after_admission_closed"))
		}
		return contests.ErrNativeDataClosed
	}
	if entry.key.StageGameID != wireStageID || wire.UIN == 0 || entry.roster[wire.PlayerID] != wire.UIN {
		entry.rejected++
		entry.queue.fail(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	entry.arrival++
	wire.ArrivalOrdinal = entry.arrival
	return entry.queue.AppendAcceptedWire(entry.key, wire)
}

// Native input is a separate origin lane. This method does not authenticate a
// packet or certify producer coverage; the transport adapter must bind the
// authenticated actor and stage before calling it. Never call it for UDP
// receive data or infer native completeness from an uploaded complete flag.
func (r *nativeDataHookRegistry) AppendNativeCapture(roomID uint16, wireStageID uint32, capture contests.NativeDataCapture) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.rooms[roomID]
	if r.closed || entry == nil || entry.closing {
		r.gaps[roomID] = true
		if r.firstFailure == nil {
			r.firstFailure = errors.New("accepted_hook_without_open_published_stage")
		}
		if entry != nil && !entry.finalized {
			entry.rejected++
			entry.queue.fail(errors.New("accepted_hook_after_admission_closed"))
		}
		return contests.ErrNativeDataClosed
	}
	if entry.key.StageGameID != wireStageID || capture.UIN == 0 || entry.roster[capture.PlayerID] != capture.UIN {
		entry.rejected++
		entry.queue.fail(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	return entry.queue.AppendNativeCapture(entry.key, capture)
}

func (r *nativeDataHookRegistry) SealStage(gameID uint32, roomID uint16, wireStageID uint32, terminal contests.NativeDataTerminal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.active[gameID]
	if r.closed || entry == nil || entry.closing {
		return contests.ErrNativeDataClosed
	}
	if entry.key.RoomID != roomID || entry.key.StageGameID != wireStageID {
		entry.queue.fail(contests.ErrNativeDataConflict)
		return contests.ErrNativeDataConflict
	}
	return entry.queue.SealStage(entry.key, terminal)
}

// CloseMatch only closes admission and starts background draining. It does
// not hold a room/session/transport mutex while waiting for storage.
func (r *nativeDataHookRegistry) CloseMatch(gameID uint32, roomID uint16, outcome string, expectedStages uint32) (<-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.active[gameID]
	if entry == nil || entry.key.RoomID != roomID {
		return nil, contests.ErrNativeDataConflict
	}
	if entry.closing {
		entry.queue.mu.Lock()
		args := entry.queue.closeArgs
		entry.queue.mu.Unlock()
		if args != (nativeDataHookClose{outcome: outcome, stages: expectedStages}) {
			return nil, contests.ErrNativeDataConflict
		}
		return entry.closed, nil
	}
	r.startCloseLocked(gameID, entry, outcome, expectedStages)
	return entry.closed, nil
}

func (r *nativeDataHookRegistry) startCloseLocked(gameID uint32, entry *nativeDataHookMatch, outcome string, expectedStages uint32) {
	entry.closing = true
	entry.queue.mu.Lock()
	open := entry.queue.stageOpen
	entry.queue.mu.Unlock()
	if open {
		_ = entry.queue.SealStage(entry.key, contests.NativeDataTerminal{Outcome: outcome})
	}
	// Start closing admission synchronously. The worker may still be blocked
	// opening a file; a canceled wait returns immediately without canceling
	// accepted evidence or releasing its active-run budget prematurely.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = entry.queue.Close(ctx, outcome, expectedStages)
	go func() {
		report, err := entry.queue.Close(context.Background(), outcome, expectedStages)
		if entry.queue.HasRecovery() && r.onRecovery != nil {
			entry.queue.recoveryFailed(r.onRecovery(context.Background(), entry.id, entry.queue))
			report = entry.queue.recoveryReport()
		}
		r.mu.Lock()
		report.RejectedHooks += entry.rejected
		if entry.rejected != 0 {
			report.CaptureComplete = false
			if report.FirstError == "" {
				report.FirstError = "registry_rejected_or_unbound_hook"
			}
		}
		entry.finalized = true
		r.mu.Unlock()
		if r.onClosed != nil {
			r.onClosed(entry.id, cloneNativeDataHookReport(report), err)
		}
		r.mu.Lock()
		entry.report, entry.err = report, err
		if r.active[gameID] == entry && !entry.queue.HasRecovery() {
			delete(r.active, gameID)
		}
		if r.rooms[entry.key.RoomID] == entry {
			delete(r.rooms, entry.key.RoomID)
		}
		close(entry.closed)
		r.mu.Unlock()
	}()
}

// RecoveryRun is an internal forensic API, not a packet/UI handler. A closed
// failed run keeps its original active-run slot and actual queue owner even
// after Server.Close returns pending. Exact immutable ID prevents cross-run
// recovery, including room reuse. Its stage handles expose core recovery too.
func (r *nativeDataHookRegistry) RecoveryRun(gameID uint32, runID string) (*nativeDataHookQueue, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.active[gameID]
	if entry == nil || entry.id != runID || !entry.closing {
		return nil, contests.ErrNativeDataConflict
	}
	select {
	case <-entry.closed:
		return entry.queue, nil
	default:
		return nil, contests.ErrNativeDataIncomplete
	}
}

func (r *nativeDataHookRegistry) ExportRecovery(ctx context.Context, gameID uint32, runID string, out io.Writer) (nativeHookRecoveryReceipt, error) {
	queue, err := r.RecoveryRun(gameID, runID)
	if err != nil {
		return nativeHookRecoveryReceipt{}, err
	}
	return queue.WriteRecovery(ctx, out) // exporting alone is never a release ACK
}

// RetryRecovery can be used by an explicit background/admin recovery owner;
// never call it synchronously from a room, socket or shutdown lock. Storage
// failure leaves the queue, charged bytes, run slot and process lock intact.
func (r *nativeDataHookRegistry) RetryRecovery(ctx context.Context, gameID uint32, runID string) error {
	r.mu.Lock()
	entry := r.active[gameID]
	if entry == nil || entry.id != runID || !entry.closing || entry.recovering || r.onRecovery == nil || !entry.queue.HasRecovery() {
		r.mu.Unlock()
		return contests.ErrNativeDataConflict
	}
	select {
	case <-entry.closed:
	default:
		r.mu.Unlock()
		return contests.ErrNativeDataIncomplete
	}
	entry.recovering = true
	entry.recoveryDone = make(chan struct{})
	r.mu.Unlock()
	err := r.onRecovery(ctx, entry.id, entry.queue)
	entry.queue.recoveryFailed(err)
	report := entry.queue.recoveryReport()
	r.mu.Lock()
	report.RejectedHooks += entry.rejected
	if entry.rejected != 0 {
		report.CaptureComplete = false
		if report.FirstError == "" {
			report.FirstError = "registry_rejected_or_unbound_hook"
		}
	}
	r.mu.Unlock()
	if r.onClosed != nil {
		r.onClosed(entry.id, cloneNativeDataHookReport(report), entry.err)
	}
	r.mu.Lock()
	entry.recovering = false
	close(entry.recoveryDone)
	entry.report = report
	if r.active[gameID] == entry && !entry.queue.HasRecovery() {
		delete(r.active, gameID)
	}
	shutdown := r.closed && len(r.active) == 0
	r.mu.Unlock()
	if shutdown && r.onShutdown != nil {
		r.shutdownOnce.Do(r.onShutdown)
	}
	if err != nil {
		return err
	}
	if entry.queue.HasRecovery() {
		return ErrNativeHookRecoveryPending
	}
	return nil
}

func (r *nativeDataHookRegistry) Close(ctx context.Context) error {
	r.mu.Lock()
	r.closed = true
	entries := make([]*nativeDataHookMatch, 0, len(r.active))
	for gameID, entry := range r.active {
		entries = append(entries, entry)
		if !entry.closing {
			r.startCloseLocked(gameID, entry, "server_shutdown", uint32(entry.key.Epoch))
		}
	}
	r.mu.Unlock()
	for _, entry := range entries {
		select {
		case <-entry.closed:
		case <-ctx.Done():
			return ctx.Err()
		}
		r.mu.Lock()
		retry := entry.recoveryDone
		r.mu.Unlock()
		if retry != nil {
			select {
			case <-retry:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	for {
		r.mu.Lock()
		var retry chan struct{}
		pending := false
		for _, entry := range entries {
			if entry.recovering {
				retry = entry.recoveryDone
				break
			}
			pending = pending || entry.queue.HasRecovery()
		}
		r.mu.Unlock()
		if retry != nil {
			select {
			case <-retry:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if pending {
			return ErrNativeHookRecoveryPending
		}
		break
	}
	if r.onShutdown != nil {
		r.shutdownOnce.Do(r.onShutdown)
	}
	return nil
}

// CloseGame is nonblocking even under a room actor or session/send mutex.
func (r *nativeDataHookRegistry) CloseGame(gameID uint32, outcome string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.active[gameID]
	if entry == nil || entry.closing {
		return
	}
	r.startCloseLocked(gameID, entry, outcome, uint32(entry.key.Epoch))
}
