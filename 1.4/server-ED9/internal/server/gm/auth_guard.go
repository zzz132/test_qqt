package gm

// GM HTTP admission guard. The Basic-auth verifier performs a full PBKDF2
// derivation (210k iterations) per call, so the credential shape, per-source
// failure budget, global attempt rate and concurrency gate must all run before
// Verify. Verified credentials are cached so normal dashboard polling never
// pays the derivation cost, and that cache is bounded and expiring.

import (
	"crypto/sha256"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// A legitimate Authorization header for this UI is well under 1 KiB.
	// Anything larger is rejected before base64 decoding or PBKDF2.
	gmMaxAuthorizationBytes    = 4096
	gmMaxAuthCacheEntries      = 32
	gmAuthCacheLifetime        = 10 * time.Minute
	gmAuthFailureBurst         = 8
	gmAuthFailurePerMinute     = 3
	gmAuthAttemptBurst         = 60
	gmAuthAttemptPerSecond     = 20
	gmAuthVerifyConcurrencyMax = 4
	gmAuthVerifyWaiters        = 8
	gmAuthVerifyWait           = 2 * time.Second
	gmFailureTableCapacity     = 512
	gmFailureIdleTTL           = 30 * time.Minute
	gmFailurePruneInterval     = time.Second
)

type gmBucket struct {
	tokens  float64
	updated time.Time
}

func (bucket *gmBucket) refill(now time.Time, rate, burst float64) {
	if bucket.updated.IsZero() {
		bucket.tokens, bucket.updated = burst, now
		return
	}
	if elapsed := now.Sub(bucket.updated).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * rate
		if bucket.tokens > burst {
			bucket.tokens = burst
		}
		bucket.updated = now
	}
}

// gmAuthGuard is safe for concurrent use and usable from its zero value.
type gmAuthGuard struct {
	mu        sync.Mutex
	ready     bool
	attempts  gmBucket
	failures  map[string]*gmBucket
	lastPrune time.Time

	cache     map[[sha256.Size]byte]time.Time
	cacheRing [][sha256.Size]byte
	cacheNext int

	gate chan struct{}

	verifyWaiters atomic.Int32
}

func (guard *gmAuthGuard) ensure() {
	if guard.ready {
		return
	}
	guard.ready = true
	guard.attempts = gmBucket{tokens: gmAuthAttemptBurst, updated: time.Now()}
	guard.failures = make(map[string]*gmBucket, gmFailureTableCapacity)
	guard.cache = make(map[[sha256.Size]byte]time.Time, gmMaxAuthCacheEntries)
	guard.cacheRing = make([][sha256.Size]byte, gmMaxAuthCacheEntries)
	guard.gate = make(chan struct{}, defaultGMAuthVerifyConcurrency())
}

// defaultGMAuthVerifyConcurrency spends a small fraction of the machine: one
// GM verification is a full 210k-iteration PBKDF2, so the same residual-core
// rule used by the game server applies here (1..4, scaled by GOMAXPROCS).
func defaultGMAuthVerifyConcurrency() int {
	limit := runtime.GOMAXPROCS(0) / 4
	if limit < 1 {
		limit = 1
	}
	if limit > gmAuthVerifyConcurrencyMax {
		limit = gmAuthVerifyConcurrencyMax
	}
	return limit
}

// failureRate is the sustained refill of the per-source failure budget. It is
// a float: three failures per minute, not an integer division that would round
// to zero and disable every login.
func failureRate() float64 { return float64(gmAuthFailurePerMinute) / 60 }

// pruneLocked frees only entries that owe nothing. Each bucket is refilled to
// the current time first, so an idle source that has already earned its budget
// back does not keep a slot for the whole idle TTL. A source that still owes
// failures keeps its state, so a rotating source cannot reset its own penalty
// by filling the table.
func (guard *gmAuthGuard) pruneLocked(now time.Time) {
	if !guard.lastPrune.IsZero() && now.Sub(guard.lastPrune) < gmFailurePruneInterval {
		return
	}
	guard.lastPrune = now
	for host, bucket := range guard.failures {
		bucket.refill(now, failureRate(), gmAuthFailureBurst)
		clean := now.Sub(bucket.updated) > gmFailureIdleTTL || bucket.tokens >= gmAuthFailureBurst-1e-9
		if clean {
			delete(guard.failures, host)
		}
	}
}

// ensureFailureLocked reserves the bounded per-source failure state before any
// expensive work. An unknown source gets an entry with no debt; when the table
// is full of sources that still owe failures, the unknown source is refused
// instead of being handed an untracked, unlimited allowance.
func (guard *gmAuthGuard) ensureFailureLocked(host string, now time.Time) (*gmBucket, bool) {
	bucket := guard.failures[host]
	if bucket != nil {
		bucket.refill(now, failureRate(), gmAuthFailureBurst)
		return bucket, true
	}
	if len(guard.failures) >= gmFailureTableCapacity {
		guard.lastPrune = time.Time{}
		guard.pruneLocked(now)
		if len(guard.failures) >= gmFailureTableCapacity {
			return nil, false
		}
	}
	bucket = &gmBucket{tokens: gmAuthFailureBurst, updated: now}
	guard.failures[host] = bucket
	return bucket, true
}

// allowAttempt bounds both the whole process and one source before any
// expensive work. The per-source entry is created here so a failure can always
// be charged; it does not spend the failure budget, which only a real failed
// verification does in recordFailure.
func (guard *gmAuthGuard) allowAttempt(host string, now time.Time) bool {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.ensure()
	// Source admission first: an address that already exhausted its own failure
	// budget must not keep draining the process-wide attempt rate that every
	// other administrator needs for a first (uncached) login.
	bucket, ok := guard.ensureFailureLocked(host, now)
	if !ok || bucket.tokens < 1 {
		return false
	}
	guard.attempts.refill(now, gmAuthAttemptPerSecond, gmAuthAttemptBurst)
	if guard.attempts.tokens < 1 {
		return false
	}
	guard.attempts.tokens -= 1
	return true
}

// recordFailure charges one failed verification to its source. Only failures
// are charged, so a successful login never consumes the source's allowance.
// The entry normally exists already because allowAttempt reserves it first.
func (guard *gmAuthGuard) recordFailure(host string, now time.Time) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.ensure()
	bucket, ok := guard.ensureFailureLocked(host, now)
	if !ok {
		return
	}
	bucket.tokens -= 1
	if bucket.tokens < 0 {
		bucket.tokens = 0
	}
}

func (guard *gmAuthGuard) acquire() bool {
	guard.mu.Lock()
	guard.ensure()
	gate := guard.gate
	guard.mu.Unlock()
	if gate == nil {
		return true
	}
	select {
	case gate <- struct{}{}:
		return true
	default:
	}
	// Bound the wait queue: excess requests are rejected immediately instead
	// of parking one handler goroutine each for the whole timeout.
	if guard.verifyWaiters.Add(1) > gmAuthVerifyWaiters {
		guard.verifyWaiters.Add(-1)
		return false
	}
	defer guard.verifyWaiters.Add(-1)
	timer := time.NewTimer(gmAuthVerifyWait)
	defer timer.Stop()
	select {
	case gate <- struct{}{}:
		return true
	case <-timer.C:
		return false
	}
}

func (guard *gmAuthGuard) release() {
	guard.mu.Lock()
	gate := guard.gate
	guard.mu.Unlock()
	if gate == nil {
		return
	}
	select {
	case <-gate:
	default:
	}
}

// cached reports whether this exact header was verified recently. Only
// successful verifications enter the cache, so a failure storm never grows it.
func (guard *gmAuthGuard) cached(key [sha256.Size]byte, now time.Time) bool {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.ensure()
	expires, ok := guard.cache[key]
	if !ok {
		return false
	}
	if !now.Before(expires) {
		delete(guard.cache, key)
		return false
	}
	return true
}

func (guard *gmAuthGuard) remember(key [sha256.Size]byte, now time.Time) {
	guard.mu.Lock()
	defer guard.mu.Unlock()
	guard.ensure()
	if _, exists := guard.cache[key]; !exists {
		if len(guard.cache) >= gmMaxAuthCacheEntries {
			delete(guard.cache, guard.cacheRing[guard.cacheNext])
		}
		guard.cacheRing[guard.cacheNext] = key
		guard.cacheNext = (guard.cacheNext + 1) % gmMaxAuthCacheEntries
	}
	guard.cache[key] = now.Add(gmAuthCacheLifetime)
}
