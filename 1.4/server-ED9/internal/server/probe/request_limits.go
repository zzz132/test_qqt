package probe

// Default-on, layered ingress protection for expensive and unauthenticated
// request paths. Every table here is bounded; no wire identity (source address,
// claimed UIN, magic bytes, X-Forwarded-For) is trusted before its own check.
// Rejections drop or close the offending request/connection only; they never
// ban an account or a shared NAT address.

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	requestGuardDefaultMaxUnauthenticatedTCP = 2048
	requestGuardDefaultUnauthenticatedPerIP  = 256
	requestGuardDefaultNewConnectionsPerMin  = 600
	requestGuardDefaultNewConnectionsTotalS  = 300
	requestGuardDefaultLoginAttemptsPerMin   = 600
	requestGuardDefaultConcurrentVerifyMax   = 4
	requestGuardDefaultTCPRequestsPerSecond  = 512
	requestGuardDefaultTCPBytesPerSecond     = 1 << 20
	requestGuardDefaultTCPBusinessPerSecond  = 40
	requestGuardDefaultTCPScreenPerSecond    = 20
	requestGuardDefaultTCPScreenBytesPerSec  = 4 << 20
	requestGuardDefaultUDPDatagramsPerSecond = 2048
	requestGuardDefaultUDPTotalPerSecond     = 262144
	requestGuardDefaultHTTPRequestsPerSecond = 120

	requestGuardTableCapacity = 8192
	requestGuardUDPSourceCap  = 32768
	requestGuardUDPSourceTTL  = 15 * time.Second
	requestGuardVerifyWaiters = 32
	requestGuardVerifyWait    = 2 * time.Second
	requestLimitLogInterval   = 10 * time.Second

	// How many ring slots a full table scans for a clean (debt-free) entry.
	// A full table of debtors rejects the new key instead of resetting one of
	// them, so rotating sources cannot erase their own penalty.
	requestGuardMinPruneInterval = 100 * time.Millisecond
)

// requestGuardSettings is the resolved, immutable form of
// Config.RequestGuards. A disabled layer is represented by a zero value.
type requestGuardSettings struct {
	maxUnauthenticatedTCP    int
	unauthenticatedPerIP     int
	newConnectionsRate       float64
	newConnectionsBurst      float64
	newConnectionsTotalRate  float64
	newConnectionsTotalBurst float64
	loginRate                float64
	loginBurst               float64
	concurrentVerifies       int
	tcpRequestsRate          float64
	tcpRequestsBurst         float64
	tcpBytesRate             float64
	tcpBytesBurst            float64
	tcpBusinessRate          float64
	tcpBusinessBurst         float64
	tcpScreenRate            float64
	tcpScreenBurst           float64
	tcpScreenBytesRate       float64
	tcpScreenBytesBurst      float64
	udpSourceRate            float64
	udpSourceBurst           float64
	udpTotalRate             float64
	udpTotalBurst            float64
	httpSourceRate           float64
	httpSourceBurst          float64
}

func resolveRequestGuardValue(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	if value < 0 {
		return 0
	}
	return value
}

// newConnectionsBurstFor gives a short reconnect burst to a whole NAT without
// letting one address keep opening sockets at the same rate indefinitely.
func newConnectionsBurstFor(perMinute int) float64 {
	// One third of the minute allowance is available as a burst, so a whole
	// NAT reconnecting at once is served while the sustained rate still binds.
	burst := float64(perMinute) / 3
	return math.Max(10, math.Min(float64(perMinute), burst))
}

// loginBurstFor keeps one shared address able to log several clients in at
// once (cyber-cafe start-up) while a sustained brute force stays capped.
func loginBurstFor(perMinute int) float64 {
	burst := float64(perMinute) / 2
	return math.Max(5, math.Min(float64(perMinute), burst))
}

func (server *Server) requestGuardSettings() requestGuardSettings {
	guards := server.config.RequestGuards
	settings := requestGuardSettings{
		maxUnauthenticatedTCP: resolveRequestGuardValue(guards.MaxUnauthenticatedTCPConnections, requestGuardDefaultMaxUnauthenticatedTCP),
		unauthenticatedPerIP:  resolveRequestGuardValue(guards.MaxUnauthenticatedConnectionsPerIP, requestGuardDefaultUnauthenticatedPerIP),
		concurrentVerifies:    resolveRequestGuardValue(guards.MaxConcurrentPasswordVerifications, defaultConcurrentPasswordVerifications()),
	}
	perMinute := resolveRequestGuardValue(guards.NewConnectionsPerMinutePerIP, requestGuardDefaultNewConnectionsPerMin)
	if perMinute > 0 {
		settings.newConnectionsRate = float64(perMinute) / 60
		settings.newConnectionsBurst = newConnectionsBurstFor(perMinute)
	}
	perMinute = resolveRequestGuardValue(guards.LoginAttemptsPerMinutePerIP, requestGuardDefaultLoginAttemptsPerMin)
	if perMinute > 0 {
		settings.loginRate = float64(perMinute) / 60
		settings.loginBurst = loginBurstFor(perMinute)
	}
	perSecond := resolveRequestGuardValue(guards.NewConnectionsPerSecondTotal, requestGuardDefaultNewConnectionsTotalS)
	if perSecond > 0 {
		// Global churn backstop: covers distributed short-lived sockets while
		// leaving room for a whole 500-client reconnect burst.
		settings.newConnectionsTotalRate = float64(perSecond)
		settings.newConnectionsTotalBurst = math.Max(2000, 4*float64(perSecond))
	}
	perSecond = resolveRequestGuardValue(guards.RequestsPerSecondPerConnection, requestGuardDefaultTCPRequestsPerSecond)
	if perSecond > 0 {
		settings.tcpRequestsRate = float64(perSecond)
		settings.tcpRequestsBurst = 2 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.RequestBytesPerSecondPerConnection, requestGuardDefaultTCPBytesPerSecond)
	if perSecond > 0 {
		settings.tcpBytesRate = float64(perSecond)
		settings.tcpBytesBurst = 4 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.BusinessRequestsPerSecondPerConnection, requestGuardDefaultTCPBusinessPerSecond)
	if perSecond > 0 {
		settings.tcpBusinessRate = float64(perSecond)
		settings.tcpBusinessBurst = 2 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.ScreenRequestsPerSecondPerConnection, requestGuardDefaultTCPScreenPerSecond)
	if perSecond > 0 {
		settings.tcpScreenRate = float64(perSecond)
		settings.tcpScreenBurst = 2 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.ScreenBytesPerSecondPerConnection, requestGuardDefaultTCPScreenBytesPerSec)
	if perSecond > 0 {
		settings.tcpScreenBytesRate = float64(perSecond)
		settings.tcpScreenBytesBurst = 3 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.UDPDatagramsPerSecondPerSource, requestGuardDefaultUDPDatagramsPerSecond)
	if perSecond > 0 {
		settings.udpSourceRate = float64(perSecond)
		settings.udpSourceBurst = 2 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.UDPDatagramsPerSecondTotal, requestGuardDefaultUDPTotalPerSecond)
	if perSecond > 0 {
		settings.udpTotalRate = float64(perSecond)
		settings.udpTotalBurst = 2 * float64(perSecond)
	}
	perSecond = resolveRequestGuardValue(guards.HTTPRequestsPerSecondPerSource, requestGuardDefaultHTTPRequestsPerSecond)
	if perSecond > 0 {
		settings.httpSourceRate = float64(perSecond)
		settings.httpSourceBurst = 2 * float64(perSecond)
	}
	return settings
}

// defaultConcurrentPasswordVerifications deliberately spends a small fraction
// of the machine. Native proof verification is a database read plus HMAC, but
// every login also does account lookups, so the gate stays narrow; the GM
// Basic-auth verifier (a full PBKDF2) applies the same residual-core rule.
// A 2-core host runs one at a time; larger hosts scale to the hard cap of four.
func defaultConcurrentPasswordVerifications() int {
	limit := runtime.GOMAXPROCS(0) / 4
	if limit < 1 {
		limit = 1
	}
	if limit > requestGuardDefaultConcurrentVerifyMax {
		limit = requestGuardDefaultConcurrentVerifyMax
	}
	return limit
}

// tokenBucket is a single-key bucket. It is not safe for concurrent use; the
// per-connection TCP budget relies on one reader goroutine per socket.
type tokenBucket struct {
	tokens  float64
	rate    float64
	burst   float64
	updated time.Time
	ready   bool
}

func (bucket *tokenBucket) configure(rate, burst float64) {
	bucket.rate, bucket.burst = rate, burst
}

func (bucket *tokenBucket) allow(now time.Time, cost float64) bool {
	if bucket.burst <= 0 || bucket.rate <= 0 {
		return true
	}
	if !bucket.ready {
		bucket.tokens, bucket.updated, bucket.ready = bucket.burst, now, true
	} else if elapsed := now.Sub(bucket.updated).Seconds(); elapsed > 0 {
		bucket.tokens = math.Min(bucket.burst, bucket.tokens+elapsed*bucket.rate)
		bucket.updated = now
	}
	if bucket.tokens < cost {
		return false
	}
	bucket.tokens -= cost
	return true
}

type tokenBucketEntry struct {
	tokens  float64
	updated time.Time
}

// tokenBucketTable holds one bucket per key with a hard entry cap and no usage
// reset through eviction. Existing keys are never removed to make room, so a
// source that overspent keeps its debt until the bucket refills on its own.
// A full table first prunes entries that owe nothing (or expired); if debtors
// still fill it, unknown keys are rejected (overflow) until their debt clears.
// Rotating source addresses therefore cannot buy a fresh burst by evicting
// themselves or a live player.
type tokenBucketTable struct {
	mu         sync.Mutex
	rate       float64
	burst      float64
	capacity   int
	idleTTL    time.Duration
	pruneEvery time.Duration
	entries    map[string]*tokenBucketEntry
	lastPrune  time.Time
	overflow   uint64
}

func newTokenBucketTable(rate, burst float64, capacity int, idleTTL time.Duration) *tokenBucketTable {
	if rate <= 0 || burst < 1 || capacity < 1 {
		return nil
	}
	if idleTTL <= 0 {
		// A debt-free bucket needs at most burst/rate seconds to refill.
		idleTTL = time.Duration(4*burst/rate)*time.Second + 30*time.Second
	}
	pruneEvery := requestGuardMinPruneInterval
	if capacity > requestGuardTableCapacity {
		pruneEvery = time.Second
	}
	return &tokenBucketTable{
		rate: rate, burst: burst, capacity: capacity, idleTTL: idleTTL, pruneEvery: pruneEvery,
		entries: make(map[string]*tokenBucketEntry, min(capacity, 4096)),
	}
}

// effectiveTokens is the balance the bucket would hold at now. It is computed
// without mutating the entry so a full table can judge debt cheaply.
func (table *tokenBucketTable) effectiveTokens(entry *tokenBucketEntry, now time.Time) float64 {
	if entry == nil {
		return 0
	}
	if elapsed := now.Sub(entry.updated).Seconds(); elapsed > 0 {
		return math.Min(table.burst, entry.tokens+elapsed*table.rate)
	}
	// A backwards clock never refunds budget.
	return entry.tokens
}

// clean reports whether the source owes nothing at now, i.e. whether its
// balance would already be back at burst. idleTTL is deliberately not part of
// this decision: a fixed TTL must never erase debt that needs longer than the
// TTL to repay (for example new_connections_per_minute_per_ip=1 gives a burst
// of 10 that needs 600s, while the TCP table TTL is 300s).
func (table *tokenBucketTable) clean(entry *tokenBucketEntry, now time.Time) bool {
	if entry == nil {
		return false
	}
	return table.effectiveTokens(entry, now) >= table.burst-1e-9
}

// pruneLocked deletes entries that carry no debt. It runs at most once per
// prune interval and stops early once it frees enough room, so a full table
// under flood cannot turn every packet into a full-map scan.
func (table *tokenBucketTable) pruneLocked(now time.Time) {
	if !table.lastPrune.IsZero() && now.Sub(table.lastPrune) < table.pruneEvery {
		return
	}
	table.lastPrune = now
	target := max(1, table.capacity/64)
	freed := 0
	for key, entry := range table.entries {
		if table.clean(entry, now) {
			delete(table.entries, key)
			freed++
			if freed >= target {
				return
			}
		}
	}
}

func (table *tokenBucketTable) allow(key string, now time.Time, cost float64) bool {
	if table == nil {
		return true
	}
	if cost < 1 {
		cost = 1
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	entry := table.entries[key]
	if entry == nil {
		if len(table.entries) >= table.capacity {
			table.pruneLocked(now)
			if len(table.entries) >= table.capacity {
				table.overflow++
				return false
			}
		}
		entry = &tokenBucketEntry{tokens: table.burst, updated: now}
		table.entries[key] = entry
	} else if elapsed := now.Sub(entry.updated).Seconds(); elapsed > 0 {
		entry.tokens = math.Min(table.burst, entry.tokens+elapsed*table.rate)
		entry.updated = now
	}
	if entry.tokens < cost {
		return false
	}
	entry.tokens -= cost
	return true
}

func (table *tokenBucketTable) overflowCount() uint64 {
	if table == nil {
		return 0
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	return table.overflow
}

// boundedCounterTable tracks live per-source counts. Entries exist only while a
// source holds at least one slot, so len(counts) is the number of live sources.
// A full table therefore means every slot is occupied: new sources fail closed
// instead of evicting a live one. There is deliberately no ring or eviction
// path; a release always frees the entry, which keeps the map hard-bounded by
// capacity through arbitrary acquire/release churn.
type boundedCounterTable struct {
	mu       sync.Mutex
	capacity int
	counts   map[string]int
}

func newBoundedCounterTable(capacity int) *boundedCounterTable {
	if capacity < 1 {
		return nil
	}
	return &boundedCounterTable{capacity: capacity, counts: make(map[string]int, capacity)}
}

func (table *boundedCounterTable) acquire(key string, limit int) bool {
	if table == nil {
		return true
	}
	table.mu.Lock()
	defer table.mu.Unlock()
	count, exists := table.counts[key]
	if exists {
		if limit > 0 && count >= limit {
			return false
		}
		table.counts[key] = count + 1
		return true
	}
	if len(table.counts) >= table.capacity {
		return false
	}
	table.counts[key] = 1
	return true
}

func (table *boundedCounterTable) release(key string) {
	if table == nil || key == "" {
		return
	}
	table.mu.Lock()
	if count, exists := table.counts[key]; exists {
		if count <= 1 {
			delete(table.counts, key)
		} else {
			table.counts[key] = count - 1
		}
	}
	table.mu.Unlock()
}

// requestLimitClass identifies an aggregated rejection counter. Each class
// emits at most one diagnostic per interval, so a flood cannot produce one log
// line per packet.
const (
	requestLimitClassNewConnection = iota
	requestLimitClassUnauthenticatedConnections
	requestLimitClassUnauthenticatedPerSource
	requestLimitClassLoginAttempts
	requestLimitClassVerifyGate
	requestLimitClassTCPFrames
	requestLimitClassTCPBytes
	requestLimitClassTCPBusiness
	requestLimitClassTCPScreen
	requestLimitClassUDPSource
	requestLimitClassUDPTotal
	requestLimitClassHTTPRequests
	requestLimitClassHTTPConnections
	requestLimitClassHTTPAuth
	requestLimitClassCount
)

var requestLimitClassNames = [requestLimitClassCount]string{
	requestLimitClassNewConnection:              "tcp_new_connection_rate",
	requestLimitClassUnauthenticatedConnections: "unauthenticated_tcp_total",
	requestLimitClassUnauthenticatedPerSource:   "unauthenticated_tcp_per_source",
	requestLimitClassLoginAttempts:              "login_attempt_rate",
	requestLimitClassVerifyGate:                 "password_verification_concurrency",
	requestLimitClassTCPFrames:                  "tcp_connection_request_rate",
	requestLimitClassTCPBytes:                   "tcp_connection_byte_rate",
	requestLimitClassTCPBusiness:                "tcp_business_request_rate",
	requestLimitClassTCPScreen:                  "tcp_screen_frame_rate",
	requestLimitClassUDPSource:                  "udp_source_datagram_rate",
	requestLimitClassUDPTotal:                   "udp_total_datagram_rate",
	requestLimitClassHTTPRequests:               "http_source_request_rate",
	requestLimitClassHTTPConnections:            "http_listener_connection_limit",
	requestLimitClassHTTPAuth:                   "http_auth_failure_rate",
}

type requestLimitCounters [requestLimitClassCount]atomic.Uint64
type requestLimitLogClocks [requestLimitClassCount]atomic.Int64

// requestGuardRuntime owns every shared ingress budget for one Server. It is
// created lazily because several tests build Server literals directly.
type requestGuardRuntime struct {
	settings requestGuardSettings

	unauthenticated       atomic.Int64
	unauthenticatedByHost *boundedCounterTable
	newConnectionsByHost  *tokenBucketTable
	newConnectionsTotal   *tokenBucketTable
	loginAttemptsByHost   *tokenBucketTable
	udpSources            *tokenBucketTable
	udpTotal              *tokenBucketTable
	httpSources           *tokenBucketTable
	verifyGate            chan struct{}
	verifyWaiters         atomic.Int32

	acceptSockets atomic.Uint64
	closedSockets atomic.Uint64

	rejections    requestLimitCounters
	rejectionLogs requestLimitLogClocks
}

func (server *Server) requestGuard() *requestGuardRuntime {
	server.requestGuardOnce.Do(func() {
		settings := server.requestGuardSettings()
		runtime := &requestGuardRuntime{settings: settings}
		if settings.unauthenticatedPerIP > 0 {
			runtime.unauthenticatedByHost = newBoundedCounterTable(requestGuardTableCapacity)
		}
		runtime.newConnectionsByHost = newTokenBucketTable(settings.newConnectionsRate, settings.newConnectionsBurst, requestGuardTableCapacity, 5*time.Minute)
		runtime.newConnectionsTotal = newTokenBucketTable(settings.newConnectionsTotalRate, settings.newConnectionsTotalBurst, 1, time.Minute)
		runtime.loginAttemptsByHost = newTokenBucketTable(settings.loginRate, settings.loginBurst, requestGuardTableCapacity, 5*time.Minute)
		runtime.udpSources = newTokenBucketTable(settings.udpSourceRate, settings.udpSourceBurst, requestGuardUDPSourceCap, requestGuardUDPSourceTTL)
		runtime.udpTotal = newTokenBucketTable(settings.udpTotalRate, settings.udpTotalBurst, 1, time.Minute)
		runtime.httpSources = newTokenBucketTable(settings.httpSourceRate, settings.httpSourceBurst, requestGuardTableCapacity, time.Minute)
		if settings.concurrentVerifies > 0 {
			runtime.verifyGate = make(chan struct{}, settings.concurrentVerifies)
		}
		server.requestGuardState = runtime
	})
	return server.requestGuardState
}

func (server *Server) logRequestLimitRejection(class int, detail string) {
	if class < 0 || class >= requestLimitClassCount {
		return
	}
	guard := server.requestGuard()
	total := guard.rejections[class].Add(1)
	now := time.Now().UnixNano()
	last := guard.rejectionLogs[class].Load()
	if last != 0 && now-last < int64(requestLimitLogInterval) {
		return
	}
	if !guard.rejectionLogs[class].CompareAndSwap(last, now) {
		return
	}
	server.log(logEvent{
		Level: "warn", Event: "request_limit_rejected",
		Result: requestLimitClassNames[class], ErrorContext: detail,
		MessageLength: int(total % 1_000_000),
	})
}

// requestLimitSummary reports cumulative rejection counters for operators. It
// is emitted from the existing ten-second UDP health tick and only when at
// least one layer has rejected something.
func (server *Server) requestLimitSummary() (string, bool) {
	guard := server.requestGuard()
	parts := make([]string, 0, requestLimitClassCount+1)
	any := false
	for class := 0; class < requestLimitClassCount; class++ {
		if total := guard.rejections[class].Load(); total != 0 {
			any = true
			parts = append(parts, fmt.Sprintf("%s=%d", requestLimitClassNames[class], total))
		}
	}
	if !any {
		return "", false
	}
	parts = append(parts, fmt.Sprintf("unauthenticated_tcp_active=%d", guard.unauthenticated.Load()))
	if overflow := guard.udpSources.overflowCount(); overflow != 0 {
		parts = append(parts, fmt.Sprintf("udp_source_table_overflow=%d", overflow))
	}
	return strings.Join(parts, " "), true
}

// acquireVerifySlot serializes expensive password derivations. The wait queue
// itself is capped, so a flood cannot park one goroutine per attempt for the
// whole timeout; excess attempts are rejected immediately.
func (server *Server) acquireVerifySlot() bool {
	guard := server.requestGuard()
	if guard.verifyGate == nil {
		return true
	}
	select {
	case guard.verifyGate <- struct{}{}:
		return true
	default:
	}
	if guard.verifyWaiters.Add(1) > requestGuardVerifyWaiters {
		guard.verifyWaiters.Add(-1)
		server.logRequestLimitRejection(requestLimitClassVerifyGate, "password_verification_queue_full")
		return false
	}
	defer guard.verifyWaiters.Add(-1)
	timer := time.NewTimer(requestGuardVerifyWait)
	defer timer.Stop()
	select {
	case guard.verifyGate <- struct{}{}:
		return true
	case <-timer.C:
		server.logRequestLimitRejection(requestLimitClassVerifyGate, "password_verification_wait_timeout")
		return false
	case <-server.done:
		return false
	}
}

func (server *Server) releaseVerifySlot() {
	guard := server.requestGuard()
	if guard.verifyGate == nil {
		return
	}
	select {
	case <-guard.verifyGate:
	default:
	}
}

// allowLoginAttempt charges the per-source budget shared by Hello, Proof and
// Register. It runs before any database lookup or password derivation.
func (server *Server) allowLoginAttempt(remote string) bool {
	guard := server.requestGuard()
	if guard.loginAttemptsByHost.allow(remoteHost(remote), time.Now(), 1) {
		return true
	}
	server.logRequestLimitRejection(requestLimitClassLoginAttempts, "login_attempt_source_budget")
	return false
}

// admitUnauthenticatedConnection reserves one unauthenticated handshake slot
// for a newly accepted socket. Only a completed proof, a live game login or a
// validated spectator ticket converts the slot; a claimed UIN never does.
// The per-source budgets are charged first: a source that has already exceeded
// its own allowance must not keep draining the shared total ban.
func (server *Server) admitUnauthenticatedConnection(remote string) (func(), bool) {
	guard := server.requestGuard()
	now := time.Now()
	host := remoteHost(remote)
	// Source admission first: traffic that is already over its own source
	// budget must not consume the shared total bucket other players rely on.
	if !guard.newConnectionsByHost.allow(host, now, 1) {
		server.logRequestLimitRejection(requestLimitClassNewConnection, "new_connection_source_budget")
		return nil, false
	}
	if !guard.unauthenticatedByHost.acquire(host, guard.settings.unauthenticatedPerIP) {
		server.logRequestLimitRejection(requestLimitClassUnauthenticatedPerSource, "unauthenticated_source_concurrency")
		return nil, false
	}
	if !guard.newConnectionsTotal.allow("tcp-total", now, 1) {
		guard.unauthenticatedByHost.release(host)
		server.logRequestLimitRejection(requestLimitClassNewConnection, "new_connection_total_budget")
		return nil, false
	}
	if limit := guard.settings.maxUnauthenticatedTCP; limit > 0 {
		for {
			active := guard.unauthenticated.Load()
			if active >= int64(limit) {
				guard.unauthenticatedByHost.release(host)
				server.logRequestLimitRejection(requestLimitClassUnauthenticatedConnections, "unauthenticated_total_concurrency")
				return nil, false
			}
			if guard.unauthenticated.CompareAndSwap(active, active+1) {
				break
			}
		}
	}
	guard.acceptSockets.Add(1)
	var once sync.Once
	release := func() {
		once.Do(func() {
			guard.unauthenticatedByHost.release(host)
			if guard.settings.maxUnauthenticatedTCP > 0 {
				guard.unauthenticated.Add(-1)
			}
			guard.closedSockets.Add(1)
		})
	}
	return release, true
}

// noteSessionAuthenticated retires the unauthenticated slot once the session
// has proven its identity (completed challenge proof, live game login or a
// validated spectator ticket). Safe to call repeatedly.
func (server *Server) noteSessionAuthenticated(session *connectionSession) {
	if session == nil || session.authAdmissionReleased.Load() {
		return
	}
	if !session.authAdmissionReleased.CompareAndSwap(false, true) {
		return
	}
	if session.releaseAuthAdmission != nil {
		session.releaseAuthAdmission()
	}
}

func (server *Server) releaseSessionAdmission(session *connectionSession) {
	if session == nil {
		return
	}
	session.authAdmissionReleased.Store(true)
	if session.releaseAuthAdmission != nil {
		session.releaseAuthAdmission()
		session.releaseAuthAdmission = nil
	}
}

// validateRequestGuardSettings rejects configurations that would either grow
// unbounded work or contradict the documented 0=default/-1=disabled contract.
func (config Config) validateRequestGuardSettings() error {
	check := func(name string, value, minimum, maximum int) error {
		if value == 0 || value == -1 {
			return nil
		}
		if value < minimum || value > maximum {
			return fmt.Errorf("request_guards.%s must be 0 (default), -1 (disabled) or between %d and %d", name, minimum, maximum)
		}
		return nil
	}
	guards := config.RequestGuards
	if err := check("max_unauthenticated_tcp_connections", guards.MaxUnauthenticatedTCPConnections, 1, 65536); err != nil {
		return err
	}
	if err := check("max_unauthenticated_connections_per_ip", guards.MaxUnauthenticatedConnectionsPerIP, 1, 65536); err != nil {
		return err
	}
	if err := check("new_connections_per_minute_per_ip", guards.NewConnectionsPerMinutePerIP, 1, 600000); err != nil {
		return err
	}
	if err := check("new_connections_per_second_total", guards.NewConnectionsPerSecondTotal, 1, 100000); err != nil {
		return err
	}
	if err := check("login_attempts_per_minute_per_ip", guards.LoginAttemptsPerMinutePerIP, 1, 600000); err != nil {
		return err
	}
	if err := check("max_concurrent_password_verifications", guards.MaxConcurrentPasswordVerifications, 1, 64); err != nil {
		return err
	}
	if err := check("requests_per_second_per_connection", guards.RequestsPerSecondPerConnection, 1, 100000); err != nil {
		return err
	}
	if err := check("request_bytes_per_second_per_connection", guards.RequestBytesPerSecondPerConnection, 1, 1<<30); err != nil {
		return err
	}
	if err := check("business_requests_per_second_per_connection", guards.BusinessRequestsPerSecondPerConnection, 1, 100000); err != nil {
		return err
	}
	if err := check("screen_requests_per_second_per_connection", guards.ScreenRequestsPerSecondPerConnection, 1, 1000); err != nil {
		return err
	}
	if err := check("screen_bytes_per_second_per_connection", guards.ScreenBytesPerSecondPerConnection, 1, 1<<30); err != nil {
		return err
	}
	if err := check("udp_datagrams_per_second_per_source", guards.UDPDatagramsPerSecondPerSource, 1, 1000000); err != nil {
		return err
	}
	if err := check("udp_datagrams_per_second_total", guards.UDPDatagramsPerSecondTotal, 1, 1<<24); err != nil {
		return err
	}
	if err := check("http_requests_per_second_per_source", guards.HTTPRequestsPerSecondPerSource, 1, 100000); err != nil {
		return err
	}
	if err := check("gm_http_max_connections", guards.GMHTTPMaxConnections, 1, 4096); err != nil {
		return err
	}
	if err := check("content_http_max_connections", guards.ContentHTTPMaxConnections, 1, 4096); err != nil {
		return err
	}
	if err := check("mobile_spectator_max_connections", guards.MobileSpectatorMaxConnections, 1, 4096); err != nil {
		return err
	}
	return nil
}
