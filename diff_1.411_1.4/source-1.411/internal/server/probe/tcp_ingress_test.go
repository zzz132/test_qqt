package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
)

func tcpIngressTestServer(t *testing.T, config Config) *Server {
	t.Helper()
	config.CaptureRoot = t.TempDir()
	if config.MaxPacketSize == 0 {
		config.MaxPacketSize = 1024
	}
	if config.IdleTimeoutMS == 0 {
		config.IdleTimeoutMS = 5000
	}
	server, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	server.logWriter = io.Discard
	ctx, cancel := context.WithCancel(context.Background())
	if err := server.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := server.Wait(); err != nil {
			t.Error(err)
		}
		if active := server.tcpIngress.active.Load(); active != 0 {
			t.Errorf("TCP slots leaked after shutdown: %d", active)
		}
	})
	return server
}

func tcpIngressTestDial(t *testing.T, address string) net.Conn {
	t.Helper()
	client, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func tcpIngressTestWait(t *testing.T, description string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(description)
}

func tcpIngressTestClosed(t *testing.T, client net.Conn) {
	t.Helper()
	_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
	buffer := make([]byte, 1)
	n, err := client.Read(buffer)
	var netErr net.Error
	if n != 0 || err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Fatalf("want server-side close, got bytes=%d error=%v", n, err)
	}
}

func tcpIngressTestEcho(t *testing.T, client net.Conn, value byte) {
	t.Helper()
	_ = client.SetDeadline(time.Now().Add(time.Second))
	if _, err := client.Write([]byte{value}); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 1)
	if _, err := io.ReadFull(client, got); err != nil || got[0] != value {
		t.Fatalf("healthy echo = %x, %v; want %x", got, err, value)
	}
}

func tcpIngressTestCaptured(t *testing.T, server *Server) []capture.Record {
	t.Helper()
	file, err := os.Open(filepath.Join(server.SessionPath(), "capture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var frames []capture.Record
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var record capture.Record
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Direction == "client_to_server" {
			frames = append(frames, record)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return frames
}

func TestTCPIngressConfigDefaultsAndExplicitBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		config string
		limit  int
		ms     int
	}{
		{"legacy", "", 4096, 10000},
		{"explicit-zero", `,"max_tcp_connections":0,"tcp_frame_timeout_ms":0`, 4096, 10000},
		{"custom", `,"max_tcp_connections":37,"tcp_frame_timeout_ms":800`, 37, 800},
		{"upper-bound", `,"max_tcp_connections":65536,"tcp_frame_timeout_ms":300000`, 65536, 300000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			data := `{"listeners":[{"name":"fixture","network":"tcp","address":"127.0.0.1:0","response":{}}]` + tc.config + `}`
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			config, err := LoadConfig(path)
			if err != nil {
				t.Fatal(err)
			}
			if config.tcpMaxConnections() != tc.limit || config.tcpFrameTimeout() != time.Duration(tc.ms)*time.Millisecond {
				t.Fatalf("effective TCP settings = %d/%s", config.tcpMaxConnections(), config.tcpFrameTimeout())
			}
		})
	}
}

func TestTCPIngressRejectsInvalidSettingsBeforeOpeningResources(t *testing.T) {
	for _, tc := range []Config{
		{MaxTCPConnections: -1}, {MaxTCPConnections: 65537},
		{TCPFrameTimeoutMS: -1}, {TCPFrameTimeoutMS: 99}, {TCPFrameTimeoutMS: 300001},
	} {
		t.Run(time.Duration(tc.MaxTCPConnections+tc.TCPFrameTimeoutMS).String(), func(t *testing.T) {
			captureRoot := filepath.Join(t.TempDir(), "not-created")
			tc.CaptureRoot = captureRoot
			if server, err := New(tc); err == nil {
				_ = server.Close()
				t.Fatal("invalid TCP ingress settings accepted")
			}
			if _, err := os.Stat(captureRoot); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid config opened resources: %v", err)
			}
		})
	}
}

func TestTCPIngressSlotsRemainBoundedDuringConcurrentAcquisition(t *testing.T) {
	var state tcpIngressState
	var successes atomic.Int64
	var violations atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 64; j++ {
				if state.acquire(4) {
					successes.Add(1)
					if state.active.Load() > 4 {
						violations.Add(1)
					}
					state.release()
				}
			}
		}()
	}
	wg.Wait()
	if successes.Load() == 0 || violations.Load() != 0 || state.active.Load() != 0 {
		t.Fatalf("successes=%d violations=%d leaked=%d", successes.Load(), violations.Load(), state.active.Load())
	}
}

func TestTCPIngressRejectionLogsAreThrottledAndCountsAreExact(t *testing.T) {
	var state tcpIngressState
	var emitted atomic.Int64
	var wg sync.WaitGroup
	now := time.Unix(100, 0)
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, emit := state.reject(now); emit {
				emitted.Add(1)
			}
		}()
	}
	wg.Wait()
	if emitted.Load() != 1 || state.rejected.Load() != 1000 {
		t.Fatalf("logs=%d rejected=%d", emitted.Load(), state.rejected.Load())
	}
	if total, emit := state.reject(now.Add(time.Second)); total != 1001 || !emit {
		t.Fatalf("next interval = %d/%v", total, emit)
	}
}

func TestTCPIngressCapAcrossListenersPreservesHealthyPlayersAndReusesSlots(t *testing.T) {
	server := tcpIngressTestServer(t, Config{MaxTCPConnections: 2, IdleTimeoutMS: 15000,
		Listeners: []ListenerConfig{
			{Name: "game", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true}},
			{Name: "shop", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true}},
		}})
	addresses := server.Addresses()
	healthy := tcpIngressTestDial(t, addresses[0].Address)
	other := tcpIngressTestDial(t, addresses[1].Address)
	tcpIngressTestEcho(t, healthy, 1)
	tcpIngressTestEcho(t, other, 2)
	for i := 0; i < 100; i++ {
		rejected := tcpIngressTestDial(t, addresses[i%2].Address)
		tcpIngressTestClosed(t, rejected)
		_ = rejected.Close()
	}
	if active := server.tcpIngress.active.Load(); active != 2 || server.tcpIngress.rejected.Load() != 100 {
		t.Fatalf("active=%d rejected=%d", active, server.tcpIngress.rejected.Load())
	}
	tcpIngressTestEcho(t, healthy, 3)
	_ = other.Close()
	tcpIngressTestWait(t, "departed connection did not release its slot", func() bool { return server.tcpIngress.active.Load() == 1 })
	replacement := tcpIngressTestDial(t, addresses[1].Address)
	tcpIngressTestEcho(t, replacement, 4)
	t.Log("100 over-cap sockets refused across two listeners; healthy echo and slot reuse passed")
}

func TestTCPIngressSilentFirstPacketTimesOutAndReleasesSlot(t *testing.T) {
	server := tcpIngressTestServer(t, Config{MaxTCPConnections: 1, TCPFrameTimeoutMS: 250,
		Listeners: []ListenerConfig{{Name: "echo", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{EchoAfterReceive: true}}}})
	address := server.Addresses()[0].Address
	silent := tcpIngressTestDial(t, address)
	tcpIngressTestClosed(t, silent)
	tcpIngressTestWait(t, "silent first packet retained its TCP slot", func() bool { return server.tcpIngress.active.Load() == 0 })
	healthy := tcpIngressTestDial(t, address)
	tcpIngressTestEcho(t, healthy, 17)
}

func TestTCPIngressPartialHeaderDripCannotRenewFirstFrame(t *testing.T) {
	server := tcpIngressTestServer(t, Config{TCPFrameTimeoutMS: 250,
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	if _, err := client.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := client.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := client.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	tcpIngressTestClosed(t, client)
}

func tcpIngressTestBodyDrip(t *testing.T, client net.Conn) {
	t.Helper()
	if _, err := client.Write([]byte{0, 0, 4, 0}); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if _, err := client.Write([]byte{0}); err != nil {
					return
				}
			}
		}
	}()
	defer func() { close(stop); <-done }()
	tcpIngressTestClosed(t, client)
}

func TestTCPIngressPartialBodyDripCannotRenewFrame(t *testing.T) {
	server := tcpIngressTestServer(t, Config{TCPFrameTimeoutMS: 250,
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	tcpIngressTestBodyDrip(t, client)
}

func TestTCPIngressLaterPartialFrameHasItsOwnFixedDeadline(t *testing.T) {
	server := tcpIngressTestServer(t, Config{CapturePackets: true, TCPFrameTimeoutMS: 250,
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	if _, err := client.Write([]byte{0, 0, 0, 4}); err != nil {
		t.Fatal(err)
	}
	tcpIngressTestWait(t, "initial complete packet not dispatched", func() bool { return len(tcpIngressTestCaptured(t, server)) == 1 })
	time.Sleep(300 * time.Millisecond)
	tcpIngressTestBodyDrip(t, client)
}

func TestTCPIngressCompletePacketsKeepNormalIdleTimeout(t *testing.T) {
	server := tcpIngressTestServer(t, Config{CapturePackets: true, TCPFrameTimeoutMS: 100,
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	for i := 1; i <= 2; i++ {
		if _, err := client.Write([]byte{0, 0, 0, 4}); err != nil {
			t.Fatal(err)
		}
		count := i
		tcpIngressTestWait(t, "complete packet not dispatched", func() bool { return len(tcpIngressTestCaptured(t, server)) == count })
		time.Sleep(150 * time.Millisecond)
	}
	if server.tcpIngress.active.Load() != 1 {
		t.Fatal("complete packets left the first/partial deadline active")
	}
}

func TestTCPIngressSlowDispatchPreservesNextPartialFrame(t *testing.T) {
	const frameBudget = 300 * time.Millisecond
	server := tcpIngressTestServer(t, Config{CapturePackets: true, TCPFrameTimeoutMS: int(frameBudget.Milliseconds()),
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	session := districtTestSession(t, server, client)

	// Hold the first dispatch while the client finishes sending the second
	// frame. Capturing the first frame precedes taking the session lock.
	func() {
		session.mu.Lock()
		defer session.mu.Unlock()
		if _, err := client.Write([]byte{0, 0, 0, 4, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		tcpIngressTestWait(t, "first frame was not read", func() bool { return len(tcpIngressTestCaptured(t, server)) == 1 })
		if _, err := client.Write([]byte{5, 1}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(frameBudget + 100*time.Millisecond)
	}()
	tcpIngressTestWait(t, "buffered second frame was not delivered after slow dispatch", func() bool {
		return len(tcpIngressTestCaptured(t, server)) == 2
	})
	if _, err := client.Write([]byte{0, 0, 0, 5, 2}); err != nil {
		t.Fatal(err)
	}
	tcpIngressTestWait(t, "connection did not accept a subsequent frame", func() bool {
		return len(tcpIngressTestCaptured(t, server)) == 3
	})
	frames := tcpIngressTestCaptured(t, server)
	for i, want := range []string{"00000004", "0000000501", "0000000502"} {
		if frames[i].Hex != want {
			t.Fatalf("frame %d = %s, want %s", i, frames[i].Hex, want)
		}
	}
}

func TestTCPIngressFragmentedAndCoalescedFramesKeepWireOrder(t *testing.T) {
	server := tcpIngressTestServer(t, Config{CapturePackets: true, TCPFrameTimeoutMS: 1000,
		Listeners: []ListenerConfig{{Name: "framed", Network: "tcp", Address: "127.0.0.1:0", Response: ResponseConfig{QQTLoginSuccess: true}}}})
	client := tcpIngressTestDial(t, server.Addresses()[0].Address)
	if _, err := client.Write([]byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(25 * time.Millisecond)
	if _, err := client.Write([]byte{0, 4, 0, 0, 0, 4, 0, 0, 0, 8, 1}); err != nil {
		t.Fatal(err)
	}
	tcpIngressTestWait(t, "coalesced complete frames not dispatched", func() bool { return len(tcpIngressTestCaptured(t, server)) == 2 })
	time.Sleep(25 * time.Millisecond)
	if _, err := client.Write([]byte{2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	tcpIngressTestWait(t, "trailing partial frame not dispatched", func() bool { return len(tcpIngressTestCaptured(t, server)) == 3 })
	frames := tcpIngressTestCaptured(t, server)
	for i, want := range []string{"00000004", "00000004", "0000000801020304"} {
		if frames[i].Hex != want {
			t.Fatalf("frame %d = %s, want %s", i, frames[i].Hex, want)
		}
	}
}

type tcpIngressTemporaryError struct{}

func (tcpIngressTemporaryError) Error() string   { return "synthetic temporary accept error" }
func (tcpIngressTemporaryError) Timeout() bool   { return false }
func (tcpIngressTemporaryError) Temporary() bool { return true }

type tcpIngressTestListener struct {
	net.Listener
	errorsLeft atomic.Int64
	always     bool
	called     chan struct{}
	once       sync.Once
}

func (listener *tcpIngressTestListener) Accept() (net.Conn, error) {
	listener.once.Do(func() {
		if listener.called != nil {
			close(listener.called)
		}
	})
	if listener.always || listener.errorsLeft.Add(-1) >= 0 {
		return nil, tcpIngressTemporaryError{}
	}
	return listener.Listener.Accept()
}

func TestTCPIngressTemporaryAcceptFailureRecovers(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server, err := New(Config{CaptureRoot: t.TempDir(), MaxPacketSize: 64, IdleTimeoutMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	server.logWriter = io.Discard
	defer server.Close()
	retrying := &tcpIngressTestListener{Listener: listener}
	retrying.errorsLeft.Store(2)
	server.closers = append(server.closers, retrying)
	server.wg.Add(1)
	go server.serveTCP(context.Background(), retrying, ListenerConfig{Name: "retrying", Response: ResponseConfig{EchoAfterReceive: true}})
	client := tcpIngressTestDial(t, listener.Addr().String())
	tcpIngressTestEcho(t, client, 99)
	if server.firstErr != nil {
		t.Fatal(server.firstErr)
	}
}

func TestTCPIngressTemporaryAcceptBackoffStopsOnCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	server, err := New(Config{CaptureRoot: t.TempDir(), MaxPacketSize: 64, IdleTimeoutMS: 5000})
	if err != nil {
		t.Fatal(err)
	}
	server.logWriter = io.Discard
	defer server.Close()
	retrying := &tcpIngressTestListener{Listener: listener, always: true, called: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server.wg.Add(1)
	finished := make(chan struct{})
	go func() {
		server.serveTCP(ctx, retrying, ListenerConfig{Name: "cancel-retry"})
		close(finished)
	}()
	<-retrying.called
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("temporary-accept backoff ignored cancellation")
	}
	if server.firstErr != nil {
		t.Fatal(server.firstErr)
	}
}
