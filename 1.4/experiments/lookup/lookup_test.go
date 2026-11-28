// Standalone, synthetic map-lookup cost measurement. This file imports no
// product, network, protocol or credential code and never creates a connection.
package lookupbench

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

type stateGuard struct {
	mu     sync.Mutex
	active bool
}

type syntheticRow struct {
	blocked atomic.Bool
	closed  atomic.Bool
	owner   atomic.Uint32
	slot    atomic.Uint32
	guard   *stateGuard
}

type syntheticTable struct {
	mu   sync.RWMutex
	rows map[uint64]*syntheticRow
}

func newTable(size int) *syntheticTable {
	table := &syntheticTable{rows: make(map[uint64]*syntheticRow, size)}
	for i := 1; i <= size; i++ {
		row := &syntheticRow{guard: &stateGuard{active: true}}
		row.owner.Store(uint32(i))
		row.slot.Store(uint32(i))
		table.rows[uint64(i)] = row
	}
	return table
}

// scan models only the loop shape observed at qqt1_split_egress_recovery.go
// lines 17-33: table RLock, full map range, atomic flags, owner/slot filters,
// candidate state mutex, and duplicate detection. All data are generated above.
// It excludes real frame parsing, HMAC, response building, I/O, compression,
// actual session lifecycle, registry writers, scheduler pressure and logging.
func (table *syntheticTable) scan(owner, slot uint32) *syntheticRow {
	table.mu.RLock()
	defer table.mu.RUnlock()
	var found *syntheticRow
	for _, row := range table.rows {
		if row == nil || row.blocked.Load() || row.closed.Load() ||
			row.owner.Load() != owner || row.slot.Load() != slot {
			continue
		}
		if row.guard == nil {
			continue
		}
		row.guard.mu.Lock()
		active := row.guard.active
		row.guard.mu.Unlock()
		if !active {
			continue
		}
		if found != nil && found != row {
			return nil
		}
		found = row
	}
	return found
}

var resultSink *syntheticRow

// The actual handler calls the lookup both before and after its sender mutex.
// This benchmark includes an uncontended sender mutex and two full scans,
// rather than incorrectly pricing only one scan for each input control.
func BenchmarkScanPair(b *testing.B) {
	for _, size := range []int{20, 150, 380, 760, 1520, 4096} {
		b.Run(fmt.Sprintf("entries_%d", size), func(b *testing.B) {
			table := newTable(size)
			var sender sync.Mutex
			owner := uint32(size)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				first := table.scan(owner, owner)
				sender.Lock()
				second := table.scan(owner, owner)
				sender.Unlock()
				if first == nil || first != second {
					b.Fatal("synthetic owner lookup invariant failed")
				}
				resultSink = second
			}
		})
	}
}

// A serial batch prices algorithm work for a deliberately stated number of
// simultaneous synthetic lookups. It is not a measured production arrival
// pattern, a socket queue, or a network test.
func BenchmarkSerialBatch380(b *testing.B) {
	for _, size := range []int{380, 1520} {
		b.Run(fmt.Sprintf("entries_%d", size), func(b *testing.B) {
			table := newTable(size)
			var sender sync.Mutex
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := 1; j <= 380; j++ {
					owner := uint32(j)
					first := table.scan(owner, owner)
					sender.Lock()
					second := table.scan(owner, owner)
					sender.Unlock()
					if first == nil || first != second {
						b.Fatal("synthetic batch invariant failed")
					}
					resultSink = second
				}
			}
			b.ReportMetric(380, "pairs/batch")
		})
	}
}

// These are synthetic algorithm checks, not product or game acceptance tests.
func TestSyntheticLookupShape(t *testing.T) {
	table := newTable(380)
	if got := table.scan(380, 380); got != table.rows[380] {
		t.Fatal("expected generated row")
	}
	if table.scan(9999, 9999) != nil {
		t.Fatal("unexpected generated row")
	}
	table.rows[380].closed.Store(true)
	if table.scan(380, 380) != nil {
		t.Fatal("closed synthetic row must be skipped")
	}
}
