package probe

import (
	"sort"
	"sync"
	"time"

	"qqtang/internal/protocol/game"
)

const roomLobbyPushInterval = time.Second

type roomLobbyKey struct {
	sectionID uint16
	roomID    uint16
}

// A dirty key carries routing, not a cached ROOM_INFO or deletion. Resolving
// the current section projection at delivery keeps room-ID reuse safe.
type roomLobbyMutation struct {
	roomLobbyKey
	excludedUIN uint32
	result      string
}

type roomLobbyFlush struct {
	timer *time.Timer
}

// At most one timer callback delivers at a time, and idle servers have no
// timer or dedicated goroutine. Both the pending and in-flight batches are
// bounded by the protocol's 400-entry maximum. Exceptional cross-section ID
// churn applies backpressure outside the mutex rather than dropping removals.
type roomLobbyCoalescer struct {
	mu       sync.Mutex
	closed   bool
	flushing bool
	pending  map[roomLobbyKey]roomLobbyMutation
	next     *roomLobbyFlush
	space    chan struct{}
	active   sync.WaitGroup
}

func (coalescer *roomLobbyCoalescer) enqueue(mutation roomLobbyMutation, deliver func([]roomLobbyMutation)) {
	coalescer.mu.Lock()
	defer coalescer.mu.Unlock()
	for {
		if coalescer.closed {
			return
		}
		if previous, exists := coalescer.pending[mutation.roomLobbyKey]; exists {
			// Only an account excluded from EVERY merged event remains excluded.
			// In particular, two different departing actors must not both miss
			// the latest card, and an earlier unexcluded update is never lost.
			if previous.excludedUIN != mutation.excludedUIN {
				mutation.excludedUIN = 0
			}
			coalescer.pending[mutation.roomLobbyKey] = mutation
			return
		}
		if len(coalescer.pending) < game.RoomListMaximumCount {
			break
		}
		space := coalescer.space
		coalescer.mu.Unlock()
		<-space
		coalescer.mu.Lock()
	}
	if coalescer.pending == nil {
		coalescer.pending = make(map[roomLobbyKey]roomLobbyMutation)
	}
	coalescer.pending[mutation.roomLobbyKey] = mutation
	if coalescer.space == nil {
		coalescer.space = make(chan struct{})
	}
	coalescer.armLocked(deliver)
}

func (coalescer *roomLobbyCoalescer) armLocked(deliver func([]roomLobbyMutation)) {
	if coalescer.closed || coalescer.flushing || coalescer.next != nil || len(coalescer.pending) == 0 {
		return
	}
	next := new(roomLobbyFlush)
	coalescer.next = next
	next.timer = time.AfterFunc(roomLobbyPushInterval, func() { coalescer.flush(next, deliver) })
}

func (coalescer *roomLobbyCoalescer) flush(next *roomLobbyFlush, deliver func([]roomLobbyMutation)) {
	coalescer.mu.Lock()
	// A stopped callback cannot flush a newer window or run after shutdown.
	if coalescer.closed || next == nil || coalescer.next != next {
		coalescer.mu.Unlock()
		return
	}
	coalescer.next = nil
	coalescer.flushing = true
	coalescer.active.Add(1)
	batch := make([]roomLobbyMutation, 0, len(coalescer.pending))
	for _, mutation := range coalescer.pending {
		batch = append(batch, mutation)
	}
	coalescer.pending = nil
	close(coalescer.space)
	coalescer.space = nil
	coalescer.mu.Unlock()
	defer func() {
		coalescer.mu.Lock()
		coalescer.flushing = false
		coalescer.armLocked(deliver)
		coalescer.mu.Unlock()
		coalescer.active.Done()
	}()
	sort.Slice(batch, func(i, j int) bool {
		if batch[i].sectionID != batch[j].sectionID {
			return batch[i].sectionID < batch[j].sectionID
		}
		return batch[i].roomID < batch[j].roomID
	})
	// No coalescer mutex is held during projection, packet building or I/O.
	deliver(batch)
}

func (coalescer *roomLobbyCoalescer) close() {
	coalescer.mu.Lock()
	coalescer.closed = true
	if coalescer.next != nil {
		coalescer.next.timer.Stop()
		coalescer.next = nil
	}
	coalescer.pending = nil
	if coalescer.space != nil {
		close(coalescer.space)
		coalescer.space = nil
	}
	coalescer.mu.Unlock()
	coalescer.active.Wait()
}
