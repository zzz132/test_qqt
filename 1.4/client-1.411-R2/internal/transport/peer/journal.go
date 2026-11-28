package peer

import (
	"bytes"
	"sync"
)

// Journal retains canonical native bytes, including ACKs and mixed encrypted
// events. It is not a scene snapshot. A gap outside the retained window needs
// complete native restoration; no coordinate-only substitute is accepted.
type Journal struct {
	mu     sync.Mutex
	stream Stream
	last   uint64
	bytes  int
	rows   []Input
}

func NewJournal(stream Stream) (*Journal, error) {
	if !stream.Valid() {
		return nil, ErrBinding
	}
	return &Journal{stream: stream, rows: make([]Input, 0, Window)}, nil
}

// Append is called only after normalization by the shared server allocator and
// successful audit commit. It never invents a second outer sequence mapping.
func (j *Journal) Append(canonical Input) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !canonical.valid(j.stream) {
		return ErrBinding
	}
	if canonical.Instance <= j.last {
		for _, row := range j.rows {
			if row.Instance == canonical.Instance {
				if !bytes.Equal(row.Payload, canonical.Payload) {
					return ErrConflict
				}
				return nil
			}
		}
		return ErrBaseline // Previously evicted bytes cannot be authenticated again.
	}
	if canonical.Instance != j.last+1 {
		return ErrGap
	}
	if len(j.rows) == Window || j.bytes+len(canonical.Payload) > MaxBytes {
		// Eviction is explicit through Retire after audit AND native receiver
		// confirmation. Unacknowledged critical input is never overwritten.
		return ErrWindow
	}
	j.rows = append(j.rows, cloneInput(canonical))
	j.bytes += len(canonical.Payload)
	j.last = canonical.Instance
	return nil
}

// Retire requires both independently authenticated high waters. Peer delivery
// alone or server delivery alone is insufficient to evict the replay journal.
func (j *Journal) Retire(auditCommitted, nativeReceiverCommitted uint64) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if auditCommitted > j.last || nativeReceiverCommitted > j.last {
		return ErrBinding
	}
	cut := min(auditCommitted, nativeReceiverCommitted)
	count := 0
	for count < len(j.rows) && j.rows[count].Instance <= cut {
		j.bytes -= len(j.rows[count].Payload)
		clear(j.rows[count].Payload)
		count++
	}
	copy(j.rows, j.rows[count:])
	clear(j.rows[len(j.rows)-count:])
	j.rows = j.rows[:len(j.rows)-count]
	return nil
}

// Replay is for a retained original receiver only. Reconstructing a receiver,
// changing host/login/room/stage, or requesting an evicted range explicitly
// requires a complete baseline. Route generation is checked by Route.
func (j *Journal) Replay(stream Stream, after uint64, retainedNativeReceiver bool) ([]Input, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if stream != j.stream || after > j.last {
		return nil, ErrBinding
	}
	if !retainedNativeReceiver {
		return nil, ErrBaseline
	}
	if after == j.last {
		return nil, nil
	}
	if len(j.rows) == 0 || after < j.rows[0].Instance-1 {
		return nil, ErrBaseline
	}
	out := make([]Input, 0, len(j.rows))
	for _, row := range j.rows {
		if row.Instance > after {
			out = append(out, cloneInput(row))
		}
	}
	return out, nil
}

func (j *Journal) Status() (last uint64, retained, bytes int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.last, len(j.rows), j.bytes
}
