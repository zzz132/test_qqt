// Package peer implements bounded reliable transport independently of game
// accounting. Callers must authenticate frames and commit business inputs before
// acknowledging them; a peer receipt never acknowledges the server audit leg.
package peer

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"math"
	"sync"
	"time"
)

const (
	Window      = 64
	MaxPayload  = 1024
	MaxBytes    = Window * MaxPayload
	MaxAttempts = 16
	MaxAge      = 15 * time.Second
)

var (
	ErrBinding  = errors.New("peer stream binding mismatch")
	ErrWindow   = errors.New("peer reliable window exhausted; recovery required")
	ErrConflict = errors.New("peer transport instance payload changed")
	ErrExpired  = errors.New("peer reliable delivery expired; recovery required")
	ErrGap      = errors.New("peer reliable stream has uncommitted inputs")
)

// Stream is immutable for the receiver lifetime. Route generations are separate:
// the same transport instance may cross direct and relay paths. Recreating a
// native receiver requires a new stream and a complete native baseline.
type Stream struct {
	Identity     [16]byte
	UIN          uint32
	Player, Room uint16
	Game         uint32
	Epoch        uint64
}

func (s Stream) Valid() bool {
	return s.Identity != [16]byte{} && s.UIN != 0 && s.Player != 0 && s.Room != 0 && s.Game != 0 && s.Epoch != 0
}

type Input struct {
	Stream   Stream
	Instance uint64
	Payload  []byte
}

func (in Input) valid(stream Stream) bool {
	return stream.Valid() && in.Stream == stream && in.Instance != 0 && len(in.Payload) > 0 && len(in.Payload) <= MaxPayload
}

type pendingSend struct {
	input        Input
	created, due time.Time
	attempts     int
	peerReceived bool
}

type Outbox struct {
	mu                 sync.Mutex
	stream             Stream
	next, acknowledged uint64
	bytes              int
	pending            []pendingSend
	failed             error
}

func NewOutbox(stream Stream) (*Outbox, error) {
	if !stream.Valid() {
		return nil, ErrBinding
	}
	return &Outbox{stream: stream, pending: make([]pendingSend, 0, Window)}, nil
}

// Enqueue allocates an ID only after accepting the whole payload. Each original
// native send, including a native retransmission or ACK, gets a fresh ID.
func (q *Outbox) Enqueue(payload []byte, now time.Time) (Input, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failed != nil {
		return Input{}, q.failed
	}
	if len(payload) == 0 || len(payload) > MaxPayload {
		return Input{}, ErrBinding
	}
	if len(q.pending) >= Window || q.bytes+len(payload) > MaxBytes || q.next == math.MaxUint64 {
		q.failed = ErrWindow
		return Input{}, q.failed
	}
	q.next++
	in := Input{Stream: q.stream, Instance: q.next, Payload: bytes.Clone(payload)}
	q.pending = append(q.pending, pendingSend{input: in, created: now, due: now})
	q.bytes += len(payload)
	return cloneInput(in), nil
}

func cloneInput(in Input) Input { in.Payload = bytes.Clone(in.Payload); return in }

// Poll emits at most eight audit attempts. Failure preserves the uncommitted
// queue for recovery; it never silently frees critical events.
func (q *Outbox) Poll(now time.Time) ([]Input, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.failed != nil {
		return nil, q.failed
	}
	for _, p := range q.pending {
		if now.Sub(p.created) >= MaxAge || p.attempts >= MaxAttempts && !now.Before(p.due) {
			q.failed = ErrExpired
			return nil, q.failed
		}
	}
	out := make([]Input, 0, 8)
	for i := range q.pending {
		p := &q.pending[i]
		if now.Before(p.due) {
			continue
		}
		p.attempts++
		rto := 100 * time.Millisecond
		for j := 1; j < p.attempts && rto < 800*time.Millisecond; j++ {
			rto *= 2
		}
		p.due = now.Add(rto)
		out = append(out, cloneInput(p.input))
		if len(out) == 8 {
			break
		}
	}
	return out, nil
}

// PeerReceipt is diagnostic only. Even confirmation by every other player
// cannot retire an input for which the server audit receipt is missing.
func (q *Outbox) PeerReceipt(stream Stream, instance uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if stream != q.stream {
		return false
	}
	for i := range q.pending {
		if q.pending[i].input.Instance == instance {
			q.pending[i].peerReceived = true
			return true
		}
	}
	return false
}

// CommitReceipt must be called only for an authenticated server confirmation of
// durable/idempotent application. Shadow "received" status is insufficient.
// Cumulative ACKs cannot cover an input which was never sent on the audit leg.
func (q *Outbox) CommitReceipt(stream Stream, highWater uint64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if stream != q.stream || highWater < q.acknowledged || highWater > q.next {
		return false
	}
	for _, p := range q.pending {
		if p.input.Instance > highWater {
			break
		}
		if p.attempts == 0 {
			return false
		}
	}
	count := 0
	for count < len(q.pending) && q.pending[count].input.Instance <= highWater {
		p := &q.pending[count]
		q.bytes -= len(p.input.Payload)
		clear(p.input.Payload)
		count++
	}
	copy(q.pending, q.pending[count:])
	clear(q.pending[len(q.pending)-count:])
	q.pending = q.pending[:len(q.pending)-count]
	q.acknowledged = highWater
	return true
}

func (q *Outbox) Status() (pending, bytes int, acknowledged uint64, failed error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.pending), q.bytes, q.acknowledged, q.failed
}

// Recover resumes retained inputs after explicitly proving the SAME audit and
// native receiver state is alive. An empty/new receiver is not a valid proof.
func (q *Outbox) Recover(stream Stream, committed uint64, now time.Time) error {
	if !q.CommitReceipt(stream, committed) {
		return ErrBinding
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for i := range q.pending {
		q.pending[i].created, q.pending[i].due = now, now
		q.pending[i].attempts = 0
	}
	q.failed = nil
	return nil
}

type committedInput struct {
	instance uint64
	digest   [32]byte
}

type Receiver struct {
	mu        sync.Mutex
	stream    Stream
	committed uint64
	bytes     int
	pending   map[uint64]Input
	// Only the bounded retry window needs conflict fingerprints. Older IDs
	// cannot be applied again; the caller rejects stale stream/route epochs.
	recent [Window]committedInput
}

func NewReceiver(stream Stream) (*Receiver, error) {
	if !stream.Valid() {
		return nil, ErrBinding
	}
	return &Receiver{stream: stream, pending: make(map[uint64]Input)}, nil
}

// Commit must be atomic and idempotent by (Stream, Instance), and return nil only
// after successful application. An ambiguous/partial business write requires
// its own persisted receipt; a transport mutex does not make it transactional.
type Commit func(Input) error

// Receive retains reordered inputs but only ACKs the contiguous APPLIED prefix.
// The lock serializes commits. The callback must not re-enter this receiver.
func (r *Receiver) Receive(in Input, commit Commit) (highWater uint64, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !in.valid(r.stream) || commit == nil {
		return r.committed, ErrBinding
	}
	digest := sha256.Sum256(in.Payload)
	if in.Instance <= r.committed {
		old := r.recent[in.Instance%Window]
		if old.instance == in.Instance && old.digest != digest {
			return r.committed, ErrConflict
		}
		return r.committed, nil
	}
	if in.Instance-r.committed > Window {
		return r.committed, ErrWindow
	}
	if old, exists := r.pending[in.Instance]; exists {
		if !bytes.Equal(old.Payload, in.Payload) {
			return r.committed, ErrConflict
		}
	} else {
		if len(r.pending) >= Window || r.bytes+len(in.Payload) > MaxBytes {
			return r.committed, ErrWindow
		}
		r.pending[in.Instance] = cloneInput(in)
		r.bytes += len(in.Payload)
	}
	for r.committed != math.MaxUint64 {
		next, exists := r.pending[r.committed+1]
		if !exists {
			break
		}
		if err := commit(cloneInput(next)); err != nil {
			return r.committed, err
		}
		r.committed++
		r.recent[next.Instance%Window] = committedInput{next.Instance, sha256.Sum256(next.Payload)}
		delete(r.pending, next.Instance)
		r.bytes -= len(next.Payload)
		clear(next.Payload)
	}
	return r.committed, nil
}

func (r *Receiver) Status() (committed uint64, pending, bytes int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.committed, len(r.pending), r.bytes
}

func (r *Receiver) SettlementBarrier(lastInstance uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if lastInstance != r.committed || len(r.pending) != 0 {
		return ErrGap
	}
	return nil
}
