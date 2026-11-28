// Standalone synthetic in-memory scan experiment. No product imports, sessions,
// credentials, wire frames, networking, timers/sleeps, SQL, or service objects.
package registrybench

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type ownerRef struct {
	closedUnix atomic.Int64
	closed     atomic.Bool
	kicked     atomic.Bool
	serial     uint64
}

type securityRef struct{ serial uint64 }

// The inert padding retains approximately a 104-byte pointed-to record rather
// than benchmarking a map of tiny integers. It has no protocol interpretation.
type record struct {
	owner    *ownerRef
	security *securityRef
	uid      uint32
	section  uint32
	expires  int64
	retained [72]byte
}

type target struct {
	a, b     *ownerRef
	security *securityRef
	uid      uint32
	section  uint32
	expires  int64
}

type registry struct {
	mu      sync.Mutex
	entries map[[16]byte]*record
	targets []target
}

var sizes = []int{0, 150, 380, 1000, 4096}
var concurrencies = []int{1, 4, 8}
var modes = []string{"ready_reuse", "ready_no_match", "transfer_generation", "transfer_lease"}
var sink uint64

func newRegistry(n int) *registry {
	r := &registry{entries: make(map[[16]byte]*record, n), targets: make([]target, n)}
	for i := 0; i < n; i++ {
		a, b := &ownerRef{serial: uint64(2*i + 1)}, &ownerRef{serial: uint64(2*i + 2)}
		// Only the small synthetic handoff subset needs closed markers. This is
		// branch-shape data, not creation or closure of any real session.
		if i < 8 {
			a.closed.Store(true)
			b.closed.Store(true)
		}
		s := &securityRef{serial: uint64(i + 1)}
		t := target{a: a, b: b, security: s, uid: uint32(i + 1), section: 4, expires: 2_000_000_000}
		r.targets[i] = t
		var k [16]byte
		k[0], k[1], k[2], k[8] = byte(i), byte(i>>8), byte(i>>16), 0xA7
		r.entries[k] = &record{owner: a, security: s, uid: t.uid, section: t.section, expires: t.expires}
	}
	return r
}

func (r *registry) workerTarget(worker int) target {
	if len(r.targets) != 0 {
		return r.targets[worker%len(r.targets)]
	}
	return target{a: &ownerRef{serial: 1}, b: &ownerRef{serial: 2}, security: &securityRef{serial: 1}, uid: 1, section: 4, expires: 2_000_000_000}
}

// Caller owns r.mu. No allocation or random/crypto/IO work belongs to this
// measured scan model. The fixed synthetic clock leaves the table size stable.
func (r *registry) scan(mode string, t target, sequence int) (visits, effects uint64) {
	const now = int64(1_900_000_000)
	switch mode {
	case "ready_reuse", "ready_no_match":
		// handleDisconnectReady's first pass: test expiration and tombstones.
		for k, v := range r.entries {
			visits++
			closed := v.owner.closedUnix.Load()
			if v.expires <= now || closed > 0 && now-closed >= 600 {
				delete(r.entries, k)
				effects++
			}
		}
		// Its second pass: reuse lookup with early break, or a full miss before
		// a new registration. Insertion/random generation/HMAC are excluded.
		for _, v := range r.entries {
			visits++
			if v.owner == t.a && v.security == t.security {
				v.section, v.expires = t.section, t.expires
				effects++
				break
			}
		}
	case "transfer_generation":
		old, next := t.a, t.b
		if sequence&1 != 0 {
			old, next = t.b, t.a
		}
		for _, v := range r.entries {
			visits++
			if v.owner == old && v.security == t.security && v.uid == t.uid && v.section == t.section {
				v.owner = next
				effects++
			}
		}
	case "transfer_lease":
		next := t.b
		if sequence&1 != 0 {
			next = t.a
		}
		for _, v := range r.entries {
			visits++
			if v.security == t.security && v.uid == t.uid && v.owner.closed.Load() && !v.owner.kicked.Load() && v.section == t.section {
				v.owner = next
				effects++
			}
		}
	default:
		panic("unknown synthetic scan mode")
	}
	return visits, effects
}

type workerStats struct {
	wait, hold, maxWait, maxHold int64
	visits, effects              uint64
}

func TestSyntheticWorkShape(t *testing.T) {
	for _, n := range sizes {
		for _, mode := range modes {
			r := newRegistry(n)
			target := r.workerTarget(0)
			if mode == "ready_no_match" {
				target = targetForMiss()
			}
			r.mu.Lock()
			visits, effects := r.scan(mode, target, 0)
			r.mu.Unlock()
			if len(r.entries) != n {
				t.Fatalf("%s n=%d changed synthetic table size", mode, n)
			}
			if mode == "ready_no_match" && (visits != uint64(2*n) || effects != 0) {
				t.Fatalf("full double-scan mismatch n=%d visits=%d effects=%d", n, visits, effects)
			}
			if mode == "ready_reuse" && n > 0 && (visits <= uint64(n) || visits > uint64(2*n) || effects != 1) {
				t.Fatalf("reuse shape mismatch n=%d visits=%d effects=%d", n, visits, effects)
			}
			if (mode == "transfer_generation" || mode == "transfer_lease") && (visits != uint64(n) || n > 0 && effects != 1) {
				t.Fatalf("transfer shape mismatch %s n=%d visits=%d effects=%d", mode, n, visits, effects)
			}
		}
	}
	t.Logf("synthetic only; go=%s os=%s arch=%s numCPU=%d GOMAXPROCS=%d", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.GOMAXPROCS(0))
}

func targetForMiss() target {
	return target{a: &ownerRef{serial: ^uint64(0)}, b: &ownerRef{serial: ^uint64(0) - 1}, security: &securityRef{serial: ^uint64(0)}, uid: ^uint32(0), section: 4, expires: 2_000_000_000}
}

func BenchmarkRegistryScan(b *testing.B) {
	for _, mode := range modes {
		for _, n := range sizes {
			for _, concurrency := range concurrencies {
				b.Run(fmt.Sprintf("%s/n%d/c%d", mode, n, concurrency), func(b *testing.B) {
					b.StopTimer()
					r := newRegistry(n)
					stats := make([]workerStats, concurrency)
					targets := make([]target, concurrency)
					for i := range targets {
						targets[i] = r.workerTarget(i)
						if mode == "ready_no_match" {
							targets[i] = targetForMiss()
						}
					}
					var wg sync.WaitGroup
					wg.Add(concurrency)
					b.ReportAllocs()
					b.StartTimer()
					// Workers run normally with no sleeps, injected hold, yielding,
					// or lock barrier. Finite b.N work bounds each measurement.
					for worker := 0; worker < concurrency; worker++ {
						go func(id int) {
							defer wg.Done()
							var st workerStats
							sequence := 0
							for i := id; i < b.N; i += concurrency {
								requested := time.Now()
								r.mu.Lock()
								acquired := time.Now()
								visits, effects := r.scan(mode, targets[id], sequence)
								finished := time.Now()
								r.mu.Unlock()
								wait, hold := acquired.Sub(requested).Nanoseconds(), finished.Sub(acquired).Nanoseconds()
								st.wait += wait
								st.hold += hold
								if wait > st.maxWait {
									st.maxWait = wait
								}
								if hold > st.maxHold {
									st.maxHold = hold
								}
								st.visits += visits
								st.effects += effects
								sequence++
							}
							stats[id] = st
						}(worker)
					}
					wg.Wait()
					b.StopTimer()
					var total workerStats
					for _, st := range stats {
						total.wait += st.wait
						total.hold += st.hold
						total.visits += st.visits
						total.effects += st.effects
						if st.maxWait > total.maxWait {
							total.maxWait = st.maxWait
						}
						if st.maxHold > total.maxHold {
							total.maxHold = st.maxHold
						}
					}
					sink += total.visits + total.effects
					b.ReportMetric(float64(total.wait)/float64(b.N), "wait-ns/op")
					b.ReportMetric(float64(total.hold)/float64(b.N), "hold-ns/op")
					b.ReportMetric(float64(total.maxWait)/1000, "wait-max-us")
					b.ReportMetric(float64(total.maxHold)/1000, "hold-max-us")
					b.ReportMetric(float64(total.visits)/float64(b.N), "visits/op")
				})
			}
		}
	}
}
