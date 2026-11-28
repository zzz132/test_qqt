package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/server/persistence"
)

// A full table must not reset a source that still owes budget, and rotating
// keys must not evict each other into a fresh burst.
func TestRequestGuardTableKeepsDebtInsteadOfResettingIt(t *testing.T) {
	table := newTokenBucketTable(1, 4, 2, time.Minute)
	now := time.Now()
	for index := 0; index < 4; index++ {
		if !table.allow("source-a", now, 1) {
			t.Fatalf("burst attempt %d was rejected", index)
		}
	}
	if table.allow("source-a", now, 1) {
		t.Fatal("spent source kept spending")
	}
	if !table.allow("source-b", now, 1) {
		t.Fatal("second source was rejected inside the cap")
	}
	if table.allow("source-c", now, 1) {
		t.Fatal("full table of debtors admitted an unknown key instead of failing closed")
	}
	if table.allow("source-a", now, 1) {
		t.Fatal("rotating keys reset an existing source's debt")
	}
	if !table.allow("source-a", now.Add(2*time.Minute), 1) {
		t.Fatal("refilled source stayed blocked")
	}
}

// Astra P1a: a source that spent one token is debt-free as soon as the bucket
// would have refilled, without needing a second request from that source. A
// fixed TTL must not clear debt that needs longer than the TTL to repay.
func TestRequestGuardTableUsesElapsedRefillAndKeepsSlowDebt(t *testing.T) {
	fast := newTokenBucketTable(4, 2, 2, time.Minute)
	now := time.Now()
	full := []string{"first", "second"}
	for _, key := range full {
		if !fast.allow(key, now, 1) {
			t.Fatalf("%s was rejected", key)
		}
	}
	if fast.allow("third", now, 1) {
		t.Fatal("full table admitted an unknown key while both buckets still owed a token")
	}
	// 250ms refills one token at 4/s, so both slots are debt-free and reusable.
	if !fast.allow("third", now.Add(250*time.Millisecond), 1) {
		t.Fatal("debt-free slots were not reclaimed by elapsed refill")
	}

	// new_connections_per_minute_per_ip=1 resolves to burst 10 at 1/60 per
	// second: debt needs 600s, which is longer than the 300s table TTL.
	slow := newTokenBucketTable(1.0/60, 10, 1, 5*time.Minute)
	for index := 0; index < 10; index++ {
		if !slow.allow("slow", now, 1) {
			t.Fatalf("slow burst attempt %d rejected", index)
		}
	}
	// 301s is deliberately past the 300s table TTL but still before the 600s
	// this source needs to repay its 10-token burst. The old TTL-expiry rule
	// would have reclaimed the slot here; the elapsed-refill rule must not.
	later := now.Add(301 * time.Second)
	if slow.allow("unknown", later, 1) {
		t.Fatal("TTL erased debt that still needed 600s to repay")
	}
	if !slow.allow("unknown", now.Add(601*time.Second), 1) {
		t.Fatal("slow debt was never repaid")
	}
}

// Only a proven identity retires the handshake slot; concurrency caps are per
// source and total, and release is idempotent.
func TestUnauthenticatedAdmissionBoundsPerSourceAndTotal(t *testing.T) {
	server := &Server{logWriter: io.Discard, config: Config{RequestGuards: RequestGuardConfig{
		MaxUnauthenticatedConnectionsPerIP: 2, MaxUnauthenticatedTCPConnections: 3,
	}}}
	releaseA, ok := server.admitUnauthenticatedConnection("203.0.113.5:1000")
	if !ok {
		t.Fatal("first source was refused")
	}
	releaseB, ok := server.admitUnauthenticatedConnection("203.0.113.5:1001")
	if !ok {
		t.Fatal("second socket from the same source was refused inside the cap")
	}
	if _, ok := server.admitUnauthenticatedConnection("203.0.113.5:1002"); ok {
		t.Fatal("per-source unauthenticated cap was not enforced")
	}
	releaseC, ok := server.admitUnauthenticatedConnection("203.0.113.6:1000")
	if !ok {
		t.Fatal("second source was refused before the total cap")
	}
	if _, ok := server.admitUnauthenticatedConnection("203.0.113.7:1000"); ok {
		t.Fatal("total unauthenticated cap was not enforced")
	}
	releaseA()
	releaseA()
	guard := server.requestGuard()
	if active := guard.unauthenticated.Load(); active != 2 {
		t.Fatalf("active unauthenticated slots = %d, want 2", active)
	}
	releaseD, ok := server.admitUnauthenticatedConnection("203.0.113.7:1000")
	if !ok {
		t.Fatal("released capacity was not reusable")
	}
	releaseB()
	releaseC()
	releaseD()
	if active := guard.unauthenticated.Load(); active != 0 {
		t.Fatalf("slots leaked: %d", active)
	}
}

// Astra P1b: a source that already exhausted its own budget must not keep
// consuming the shared total bucket and lock out a fresh legitimate source.
func TestExhaustedSourceDoesNotDrainSharedBudgets(t *testing.T) {
	server := &Server{logWriter: io.Discard, config: Config{RequestGuards: RequestGuardConfig{
		NewConnectionsPerMinutePerIP: 60, NewConnectionsPerSecondTotal: 300,
		MaxUnauthenticatedConnectionsPerIP: 64, MaxUnauthenticatedTCPConnections: 256,
	}}}
	guard := server.requestGuard()
	// One noisy TCP source: 5000 attempts, far beyond the minimum 2000-token
	// shared burst. The old order charged the shared bucket for every rejected
	// socket, so the fresh sources below would have been refused.
	for index := 0; index < 5000; index++ {
		if release, ok := server.admitUnauthenticatedConnection("203.0.113.20:2000"); ok {
			release()
		}
	}
	admitted := 0
	for index := 0; index < 100; index++ {
		release, ok := server.admitUnauthenticatedConnection(fmt.Sprintf("198.51.100.%d:3000", index%250))
		if ok {
			admitted++
			release()
		}
	}
	if admitted != 100 {
		t.Fatalf("fresh TCP sources admitted %d/100 after the noisy source", admitted)
	}

	// One noisy UDP endpoint: 600000 datagrams, beyond the 524288-token shared
	// burst. Only source-admitted datagrams may charge the shared bucket.
	noisy := &net.UDPAddr{IP: net.ParseIP("203.0.113.20"), Port: 2000}
	now := time.Now()
	for index := 0; index < 600000; index++ {
		server.allowUDPSource(noisy, now)
	}
	if !server.allowUDPSource(&net.UDPAddr{IP: net.ParseIP("203.0.113.21"), Port: 3000}, now) {
		t.Fatal("a fresh UDP endpoint was refused after the noisy endpoint's rejections")
	}
	fresh := 0
	for port := 4000; port < 4100; port++ {
		if server.allowUDPSource(&net.UDPAddr{IP: net.ParseIP("203.0.113.21"), Port: port}, now) {
			fresh++
		}
	}
	if fresh != 100 {
		t.Fatalf("fresh UDP endpoints admitted %d/100 after the noisy endpoint", fresh)
	}
	// The shared bucket must not have been drained by the rejected tail.
	if guard.udpTotal.allow("udp-total", now, 1) == false {
		t.Fatal("shared UDP bucket was exhausted by rejected datagrams")
	}
}

// The QSV1 magic alone is not authentication: an unbound frame is charged to
// the ordinary command budget, while a live ticket retires the handshake slot
// and uses the separate image-frame budget.
func TestSpectatorScreenBudgetRequiresLiveTicket(t *testing.T) {
	owner := &connectionSession{remoteAddress: "127.0.0.1:40000"}
	owner.UIN = 7
	owner.liveUIN.Store(7)
	ticket := strings.Repeat("a", 64)
	server := &Server{
		logWriter: io.Discard,
		config:    Config{RequestGuards: RequestGuardConfig{BusinessRequestsPerSecondPerConnection: 1}},
		screenGrants: map[string]*spectatorScreenGrant{
			ticket: {owner: owner, uin: 7, lastSeen: time.Now(), replay: &contests.Replay{}},
		},
	}
	frame := func(ticket string) []byte {
		data := make([]byte, 96)
		binary.BigEndian.PutUint32(data, uint32(len(data)))
		copy(data[4:8], "QSV1")
		copy(data[9:73], ticket)
		data[8] = 'Q'
		return data
	}
	release, ok := server.admitUnauthenticatedConnection("127.0.0.1:40000")
	if !ok {
		t.Fatal("admission fixture was refused")
	}
	session := &connectionSession{releaseAuthAdmission: release}
	if allowed, _ := server.admitTCPIngressFrame(session, "127.0.0.1:40000", frame(ticket)); !allowed {
		t.Fatal("validated ticket frame was rejected")
	}
	if !session.authAdmissionReleased.Load() {
		t.Fatal("validated ticket did not retire the unauthenticated slot")
	}
	// The same ticket from another host is not a capability.
	other := &connectionSession{releaseAuthAdmission: func() {}}
	if allowed, _ := server.admitTCPIngressFrame(other, "198.51.100.4:40001", frame(ticket)); !allowed {
		t.Fatal("foreign-host frame should be charged, not silently dropped")
	}
	if other.authAdmissionReleased.Load() {
		t.Fatal("foreign-host ticket retired the unauthenticated slot")
	}
	// Unbound QSV1 frames consume the ordinary command budget, so a flood is
	// bounded even though the magic is present.
	stranger := &connectionSession{}
	denied := false
	for index := 0; index < 8; index++ {
		allowed, _ := server.admitTCPIngressFrame(stranger, "198.51.100.5:40002", frame(strings.Repeat("b", 64)))
		if !allowed {
			denied = true
			break
		}
	}
	if !denied {
		t.Fatal("unbound QSV1 frames were never limited")
	}
}

// roomFastProbeFrame returns the smallest frame the production classifier
// accepts as a compact RoomFast (native gameplay/heartbeat) packet.
func roomFastProbeFrame() []byte {
	frame := make([]byte, 23)
	frame[16] = 1 // compact room-fast marker
	frame[17] = 5 // single-recipient ST header
	frame[18] = 0x00
	frame[19] = 0x65
	frame[20] = 1
	return frame
}

// The gameplay lane must stay open at a native 256 FPS cadence. This calls the
// same admission function the socket loop calls for every frame, so a change
// that accidentally routed RoomFast input into the business budget fails here.
// (A fully logged-in room session is required for the dispatch beyond this
// boundary; that end-to-end case is listed as the next verification step.)
func TestRoomFastInputLaneIsNotRateLimited(t *testing.T) {
	server := &Server{logWriter: io.Discard, config: Config{RequestGuards: RequestGuardConfig{BusinessRequestsPerSecondPerConnection: 1}}}
	// Only a real primary login (bound and live identities agree) unlocks the
	// native input lane; the compact envelope alone is a public discriminator.
	session := &connectionSession{}
	session.boundUIN.Store(1_000_001)
	session.liveUIN.Store(1_000_001)
	input := roomFastProbeFrame()
	for index := 0; index < 320; index++ {
		if allowed, _ := server.admitTCPIngressFrame(session, "127.0.0.1:40000", input); !allowed {
			t.Fatalf("native input frame %d was rejected", index)
		}
	}
	if rejected := server.requestGuard().rejections[requestLimitClassTCPFrames].Load(); rejected != 0 {
		t.Fatalf("native input counted as a connection-rate rejection: %d", rejected)
	}
	business := []byte{0x51}
	delivered := 0
	for index := 0; index < 8; index++ {
		if allowed, _ := server.admitTCPIngressFrame(session, "127.0.0.1:40000", business); allowed {
			delivered++
		}
	}
	if delivered >= 8 {
		t.Fatalf("business lane was not limited: %d/8 admitted", delivered)
	}
	if delivered == 0 {
		t.Fatal("business lane dropped every request")
	}
	if rejected := server.requestGuard().rejections[requestLimitClassTCPBusiness].Load(); rejected == 0 {
		t.Fatal("business rejection was not counted")
	}
}

// Astra P2: an anonymous socket that copies the RoomFast envelope gets only the
// business budget, and a provisional proof identity does not unlock more.
func TestAnonymousRoomFastEnvelopeGetsBusinessBudget(t *testing.T) {
	server := &Server{logWriter: io.Discard, config: Config{RequestGuards: RequestGuardConfig{BusinessRequestsPerSecondPerConnection: 1}}}
	input := roomFastProbeFrame()
	proofSession := &connectionSession{}
	proofSession.authProofUIN.Store(1_000_001)
	boundOnly := &connectionSession{auxiliary: true}
	boundOnly.boundUIN.Store(1_000_001)
	mismatched := &connectionSession{}
	mismatched.boundUIN.Store(1_000_001)
	mismatched.liveUIN.Store(1_000_002)
	for name, session := range map[string]*connectionSession{
		"anonymous":           {},
		"proof_claimed":       proofSession,
		"auxiliary":           {UIN: 1_000_001, auxiliary: true},
		"bound_without_live":  boundOnly,
		"bound_live_mismatch": mismatched,
	} {
		admitted := 0
		for index := 0; index < 8; index++ {
			if allowed, _ := server.admitTCPIngressFrame(session, "127.0.0.1:40001", input); allowed {
				admitted++
			}
		}
		if admitted == 8 {
			t.Fatalf("%s socket received the native input budget", name)
		}
		if admitted == 0 {
			t.Fatalf("%s socket was blocked entirely", name)
		}
	}
}

// A business-command flood over a real loopback socket drops requests without
// closing the connection, and a later request still succeeds. Each frame waits
// for its own echo so every write is one dispatch, not a coalesced read.
func TestTCPBusinessFrameFloodIsDroppedWithoutClosingConnection(t *testing.T) {
	server := tcpIngressTestServer(t, Config{
		RequestGuards: RequestGuardConfig{BusinessRequestsPerSecondPerConnection: 1},
		Listeners: []ListenerConfig{{
			Name: "echo", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true},
		}},
	})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	delivered := 0
	for index := 0; index < 8; index++ {
		_ = client.SetDeadline(time.Now().Add(time.Second))
		if _, err := client.Write([]byte{byte(index)}); err != nil {
			t.Fatalf("write %d: %v", index, err)
		}
		_ = client.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
		echo := make([]byte, 1)
		if _, err := io.ReadFull(client, echo); err == nil {
			delivered++
		}
	}
	if delivered >= 8 {
		t.Fatalf("business flood was not limited: %d/8 echoed", delivered)
	}
	if delivered == 0 {
		t.Fatal("business budget dropped every request")
	}
	if rejected := server.requestGuard().rejections[requestLimitClassTCPBusiness].Load(); rejected == 0 {
		t.Fatal("business rejection was not counted")
	}
	// Drain delayed echoes, let the bucket refill, then prove the socket is
	// still usable rather than closed by the limiter.
	drain := make([]byte, 32)
	for {
		_ = client.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := client.Read(drain); err != nil {
			break
		}
	}
	time.Sleep(1200 * time.Millisecond)
	tcpIngressTestEcho(t, client, 0x5A)
}

// UDP budgets are per observed endpoint, so one noisy member of a shared NAT
// cannot silence another member of the same address.
func TestUDPBudgetIsPerEndpointNotPerAddress(t *testing.T) {
	server := tcpIngressTestServer(t, Config{
		RequestGuards: RequestGuardConfig{UDPDatagramsPerSecondPerSource: 1},
		Listeners: []ListenerConfig{{
			Name: "udp", Network: "udp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true},
		}},
	})
	address := server.Addresses()[0].Address
	dial := func() *net.UDPConn {
		socket, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = socket.Close() })
		return socket
	}
	destination, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		t.Fatal(err)
	}
	flood := dial()
	for index := 0; index < 12; index++ {
		if _, err := flood.WriteToUDP([]byte{byte(index)}, destination); err != nil {
			t.Fatal(err)
		}
	}
	if echoes := readUDPEchoes(t, flood, 300*time.Millisecond); echoes > 4 {
		t.Fatalf("flooding endpoint received %d echoes", echoes)
	}
	other := dial()
	if _, err := other.WriteToUDP([]byte{9}, destination); err != nil {
		t.Fatal(err)
	}
	if echoes := readUDPEchoes(t, other, 500*time.Millisecond); echoes != 1 {
		t.Fatalf("second endpoint from the same address received %d echoes, want 1", echoes)
	}
}

func readUDPEchoes(t *testing.T, socket *net.UDPConn, window time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(window)
	echoes := 0
	buffer := make([]byte, 64)
	for time.Now().Before(deadline) {
		_ = socket.SetReadDeadline(deadline)
		if _, _, err := socket.ReadFromUDP(buffer); err != nil {
			break
		}
		echoes++
	}
	return echoes
}

// A banned address must not leak its handshake slot, and shutting down with
// open sockets must return every slot.
func TestAdmissionSlotReturnsOnBanAndShutdown(t *testing.T) {
	server, err := New(Config{
		CaptureRoot:   t.TempDir(),
		MaxPacketSize: 1024, IdleTimeoutMS: 5000,
		Listeners: []ListenerConfig{{Name: "echo", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	server.logWriter = io.Discard
	server.ipBansMu.Lock()
	server.ipBans = map[string]persistence.IPBan{"127.0.0.1": {IP: "127.0.0.1", Permanent: true}}
	server.ipBansMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	if err := server.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	dial := func() net.Conn {
		client, err := net.DialTimeout("tcp", server.Addresses()[0].Address, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		return client
	}
	for index := 0; index < 20; index++ {
		tcpIngressTestClosed(t, dial())
	}
	guard := server.requestGuard()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && guard.unauthenticated.Load() != 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if active := guard.unauthenticated.Load(); active != 0 {
		t.Fatalf("banned connections leaked %d handshake slots", active)
	}
	server.ipBansMu.Lock()
	server.ipBans = nil
	server.ipBansMu.Unlock()
	healthy := dial()
	tcpIngressTestEcho(t, healthy, 0x33)
	cancel()
	if err := server.Wait(); err != nil {
		t.Fatal(err)
	}
	if active := guard.unauthenticated.Load(); active != 0 {
		t.Fatalf("shutdown left %d handshake slots", active)
	}
}

// The GM/public HTTP wrapper rejects an over-budget source with 429 before the
// handler runs.
func TestHTTPRequestBudgetRejectsBeforeHandler(t *testing.T) {
	server := &Server{logWriter: io.Discard, config: Config{RequestGuards: RequestGuardConfig{HTTPRequestsPerSecondPerSource: 1}}}
	served := 0
	handler := server.requestLimitHTTP(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		served++
		writer.WriteHeader(http.StatusOK)
	}))
	request := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
	request.RemoteAddr = "203.0.113.9:1234"
	rejected := 0
	for index := 0; index < 10; index++ {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusTooManyRequests {
			rejected++
		}
	}
	if rejected == 0 {
		t.Fatal("HTTP source budget never rejected")
	}
	if served != 2 {
		t.Fatalf("handler ran %d times for a burst of 2", served)
	}
	// A forwarded header must not select the bucket.
	spoofed := httptest.NewRequest(http.MethodGet, "http://example.test/gm/api/health", nil)
	spoofed.RemoteAddr = "203.0.113.10:1234"
	spoofed.Header.Set("X-Forwarded-For", "198.51.100.7")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, spoofed)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unrelated source rejected: %d", recorder.Code)
	}
}

// Slow/kept-alive HTTP connections are capped per listener: a connection over
// the cap is closed instead of spawning another handler goroutine, and a slot
// returns when an earlier connection closes or the listener shuts down.
func TestHTTPListenerConnectionCapReleasesSlots(t *testing.T) {
	server := &Server{
		logWriter: io.Discard,
		config: Config{
			ActivityContentHTTPAddress: "127.0.0.1:0",
			GMHTTPAddress:              "127.0.0.1:0",
			DatabasePath:               filepath.Join(t.TempDir(), "fixture.db"),
			RequestGuards:              RequestGuardConfig{ContentHTTPMaxConnections: 2},
		},
		gmHandler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusOK)
		}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := server.startActivityContentHTTP(ctx); err != nil {
		t.Fatal(err)
	}
	address := ""
	for _, bound := range server.addresses {
		if bound.Name == "activity-content-http" {
			address = bound.Address
		}
	}
	if address == "" {
		t.Fatal("content listener did not start")
	}
	open := func() (net.Conn, bool) {
		conn, err := net.DialTimeout("tcp", address, time.Second)
		if err != nil {
			return nil, false
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.WriteString(conn, "GET /content/activities/x HTTP/1.1\r\nHost: fixture\r\n\r\n"); err != nil {
			_ = conn.Close()
			return nil, false
		}
		buffer := make([]byte, 64)
		n, err := conn.Read(buffer)
		if err != nil || n == 0 {
			_ = conn.Close()
			return nil, false
		}
		return conn, true
	}
	first, ok := open()
	if !ok {
		t.Fatal("first connection was refused")
	}
	t.Cleanup(func() { _ = first.Close() })
	second, ok := open()
	if !ok {
		t.Fatal("second connection was refused inside the cap")
	}
	t.Cleanup(func() { _ = second.Close() })
	if third, ok := open(); ok {
		_ = third.Close()
		t.Fatal("connection over the cap was served instead of closed")
	}
	_ = first.Close()
	deadline := time.Now().Add(2 * time.Second)
	recovered := false
	for time.Now().Before(deadline) {
		if conn, ok := open(); ok {
			_ = conn.Close()
			recovered = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !recovered {
		t.Fatal("closing a connection did not return its listener slot")
	}
	for _, closer := range server.closers {
		_ = closer.Close()
	}
}

// Root review: releases delete the map entry, so a full table means every slot
// is live. The table must fail closed for new sources and stay hard-bounded
// under arbitrary acquire/release churn (no ring eviction path).
func TestBoundedCounterTableKeepsCapacityUnderChurn(t *testing.T) {
	table := newBoundedCounterTable(4)
	size := func() int {
		table.mu.Lock()
		defer table.mu.Unlock()
		return len(table.counts)
	}
	for index := 0; index < 5000; index++ {
		key := fmt.Sprintf("source-%d", index)
		if table.acquire(key, 1) {
			table.release(key)
		}
		if got := size(); got > 4 {
			t.Fatalf("counter table grew past capacity: %d", got)
		}
	}
	releases := make([]func(), 0, 4)
	for index := 0; index < 4; index++ {
		key := fmt.Sprintf("live-%d", index)
		if !table.acquire(key, 1) {
			t.Fatalf("live source %d was refused inside capacity", index)
		}
		releases = append(releases, func() { table.release(key) })
	}
	if table.acquire("overflow", 1) {
		t.Fatal("full table admitted a new source instead of failing closed")
	}
	releases[0]()
	if !table.acquire("after-release", 1) {
		t.Fatal("released slot was not reusable")
	}
	if got := size(); got > 4 {
		t.Fatalf("counter table exceeded capacity after reuse: %d", got)
	}
}
