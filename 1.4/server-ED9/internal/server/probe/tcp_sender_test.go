package probe

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

type observedSendConn struct {
	net.Conn
	entered       chan struct{}
	once          sync.Once
	closes        atomic.Int32
	chunk         int
	deadlineError error
	writeError    error
	zeroWrite     bool
}

func (connection *observedSendConn) SetWriteDeadline(deadline time.Time) error {
	if connection.deadlineError != nil {
		return connection.deadlineError
	}
	return connection.Conn.SetWriteDeadline(deadline)
}

func (connection *observedSendConn) Write(data []byte) (int, error) {
	connection.once.Do(func() { close(connection.entered) })
	if connection.writeError != nil {
		return 0, connection.writeError
	}
	if connection.zeroWrite {
		return 0, nil
	}
	if connection.chunk > 0 && len(data) > connection.chunk {
		data = data[:connection.chunk]
	}
	return connection.Conn.Write(data)
}

func (connection *observedSendConn) Close() error {
	connection.closes.Add(1)
	return connection.Conn.Close()
}

func newSenderTestServer(t *testing.T) *Server {
	t.Helper()
	server, err := New(Config{MaxPacketSize: 4096})
	if err != nil {
		t.Fatal(err)
	}
	server.logWriter = io.Discard
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	return server
}

func attachSenderTestConnection(t *testing.T, server *Server, id string) (*observedSendConn, net.Conn, *tcpSender) {
	t.Helper()
	left, right := net.Pipe()
	connection := &observedSendConn{Conn: left, entered: make(chan struct{})}
	t.Cleanup(func() { _ = right.Close() })
	session := &connectionSession{Profile: game.DefaultPlayerProfile()}
	if !server.registerLiveSession(session, connection, id, "local", "remote") {
		t.Fatal("registration failed")
	}
	return connection, right, server.tcpSenderFor(connection, id, "local", "remote")
}

func awaitSenderSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("sender did not finish in time")
	}
}

// Focused fixtures construct Server literals without a process lifecycle.
// Their transport workers still need an explicit stop before test cleanup.
func cleanupTestTCPSenders(t testing.TB, server *Server) {
	t.Helper()
	t.Cleanup(func() {
		server.liveMu.RLock()
		var senders []*tcpSender
		for _, sender := range server.tcpSenders {
			senders = append(senders, sender)
		}
		server.liveMu.RUnlock()
		for _, sender := range senders {
			sender.stop("", "", "")
		}
		for _, sender := range senders {
			select {
			case <-sender.exited:
			case <-time.After(time.Second):
				t.Error("fixture left a running TCP writer")
			}
		}
	})
}

func TestTCPSenderSlowPlayerDoesNotBlockHundredHealthyPlayers(t *testing.T) {
	server := newSenderTestServer(t)
	slow, _, slowSender := attachSenderTestConnection(t, server, "slow")
	// Keep this peer blocked until every healthy peer has finished. A shared
	// broadcaster waiting for the slow socket cannot pass this test.
	template := testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xffff, 1, 1000001, make([]byte, 16))
	addIdentity := func(sender *tcpSender, uin uint32) {
		sender.session.setUIN(uin)
		sender.session.liveSectionID.Store(1)
		sender.session.notePacket(template)
	}
	addIdentity(slowSender, 1000001)
	var connections []*observedSendConn
	reads := make(chan error, 100)
	for i := 0; i < 100; i++ {
		connection, peer, sender := attachSenderTestConnection(t, server, fmt.Sprintf("healthy-%d", i))
		addIdentity(sender, uint32(1000002+i))
		connections = append(connections, connection)
		go func() {
			_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
			data := make([]byte, len("noticereply"))
			_, err := io.ReadFull(peer, data)
			if err == nil && string(data) != "noticereply" {
				err = fmt.Errorf("wire order = %q", data)
			}
			reads <- err
		}()
	}
	broadcastDone := make(chan struct{})
	go func() {
		_ = runRoomActor(server, 1, "test-broadcast", func() error {
			server.broadcastSectionNotification(1, 0, "isolation", 0, func([]byte) ([]byte, error) { return []byte("notice"), nil })
			return nil
		})
		close(broadcastDone)
	}()
	awaitSenderSignal(t, broadcastDone)
	awaitSenderSignal(t, slow.entered)
	if err := runRoomActor(server, 65, "same-shard-health", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	responses := make(chan bool, 100)
	for _, connection := range connections {
		go func() { responses <- server.writeTCP(connection, "", "", "", []byte("reply"), "response") }()
	}
	for range connections {
		select {
		case ok := <-responses:
			if !ok {
				t.Fatal("healthy response failed")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("healthy response waited for slow player")
		}
		if err := <-reads; err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-slowSender.done:
		t.Fatal("slow connection ended before isolation was demonstrated")
	default:
	}
	server.stopTCP(slow)
	awaitSenderSignal(t, slowSender.exited)
}

func TestTCPSenderBoundsIncludeActiveWrite(t *testing.T) {
	for _, limit := range []string{"packets", "bytes"} {
		t.Run(limit, func(t *testing.T) {
			server := newSenderTestServer(t)
			var output bytes.Buffer
			server.logWriter = &output
			connection, _, sender := attachSenderTestConnection(t, server, "bounded")
			if limit == "packets" {
				sender.maxPackets = 2
			} else {
				sender.maxBytes = 4
			}
			first, second := make(chan bool, 1), make(chan bool, 1)
			if !sender.enqueue([]byte("ab"), "first", first) {
				t.Fatal("first enqueue failed")
			}
			awaitSenderSignal(t, connection.entered)
			if !sender.enqueue([]byte("cd"), "second", second) || sender.enqueue([]byte("e"), "overflow", nil) {
				t.Fatal("queue limits were not enforced")
			}
			if <-first || <-second {
				t.Fatal("cancelled write reported success")
			}
			awaitSenderSignal(t, sender.exited)
			if sender.packets != 0 || sender.bytes != 0 || sender.queue != nil || sender.active != nil {
				t.Fatal("closed sender retained queued data")
			}
			for i := 0; i < 100; i++ {
				if sender.enqueue([]byte("retry"), "retry", nil) {
					t.Fatal("closed sender accepted a retry")
				}
			}
			if connection.closes.Load() != 1 || strings.Count(output.String(), "tcp_send_connection_failed") != 1 || !strings.Contains(output.String(), "queue_limit") {
				t.Fatalf("failure was not recorded once: %s", output.String())
			}
		})
	}
}

func TestTCPSenderWireOrderCopiesAndPartialWrites(t *testing.T) {
	server := newSenderTestServer(t)
	connection, peer, sender := attachSenderTestConnection(t, server, "partial")
	connection.chunk = 2
	data := []byte("one")
	if !sender.enqueue(data, "one", nil) {
		t.Fatal("enqueue failed")
	}
	awaitSenderSignal(t, connection.entered)
	copy(data, "BAD")
	if !sender.enqueue([]byte("two"), "two", nil) {
		t.Fatal("second enqueue failed")
	}
	read := make(chan string, 1)
	go func() {
		_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		data := make([]byte, len("onetworeply"))
		_, _ = io.ReadFull(peer, data)
		read <- string(data)
	}()
	if !server.writeTCP(connection, "partial", "local", "remote", []byte("reply"), "reply") {
		t.Fatal("response failed")
	}
	if got := <-read; got != "onetworeply" {
		t.Fatalf("wire order/copy = %q", got)
	}
}

func TestTCPSenderTimeoutCancelsWholeQueue(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "timeout")
	sender.timeout = 80 * time.Millisecond
	first, second := make(chan bool, 1), make(chan bool, 1)
	sender.enqueue([]byte("first"), "first", first)
	awaitSenderSignal(t, connection.entered)
	sender.enqueue([]byte("second"), "second", second)
	awaitSenderSignal(t, sender.exited)
	if <-first || <-second || connection.closes.Load() != 1 {
		t.Fatal("timeout did not cancel and close exactly once")
	}
}

func TestTCPSenderRejectsExpiredQueuedPacket(t *testing.T) {
	server := newSenderTestServer(t)
	var output bytes.Buffer
	server.logWriter = &output
	connection, peer, sender := attachSenderTestConnection(t, server, "expired")
	sender.enqueue([]byte("first"), "first", nil)
	awaitSenderSignal(t, connection.entered)
	complete := make(chan bool, 1)
	sender.enqueue([]byte("expired"), "expired", complete)
	sender.mu.Lock()
	sender.queue[0].accepted = time.Now().Add(-tcpSendTimeout)
	sender.mu.Unlock()
	if _, err := io.ReadFull(peer, make([]byte, len("first"))); err != nil {
		t.Fatal(err)
	}
	awaitSenderSignal(t, sender.exited)
	if <-complete || !strings.Contains(output.String(), "packet_expired") {
		t.Fatalf("expired packet was delivered: %s", output.String())
	}
}

func TestTCPSenderConcurrentCloseWakesAllWaiters(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "close")
	var completions []chan bool
	for i := 0; i < 32; i++ {
		complete := make(chan bool, 1)
		if !sender.enqueue([]byte("pending"), "pending", complete) {
			t.Fatal("enqueue failed")
		}
		completions = append(completions, complete)
	}
	awaitSenderSignal(t, connection.entered)
	var closers sync.WaitGroup
	for i := 0; i < 8; i++ {
		closers.Go(func() { server.stopTCP(connection) })
	}
	closers.Wait()
	awaitSenderSignal(t, sender.exited)
	for _, complete := range completions {
		select {
		case ok := <-complete:
			if ok {
				t.Fatal("closed write succeeded")
			}
		case <-time.After(time.Second):
			t.Fatal("close left a blocked waiter")
		}
	}
	if connection.closes.Load() != 1 {
		t.Fatalf("connection closed %d times", connection.closes.Load())
	}
}

func TestTCPSenderShutdownInterruptsBlockedWrite(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "shutdown")
	result := make(chan bool, 1)
	go func() {
		result <- server.writeTCP(connection, "shutdown", "local", "remote", []byte("blocked"), "reply")
	}()
	awaitSenderSignal(t, connection.entered)
	closed := make(chan struct{})
	go func() { _ = server.Close(); close(closed) }()
	awaitSenderSignal(t, closed)
	awaitSenderSignal(t, sender.exited)
	if <-result || server.enqueueTCP(connection, "shutdown", "local", "remote", []byte("late"), "late") {
		t.Fatal("shutdown accepted or completed pending data")
	}
}

func TestTCPSenderFinalNoticesPrecedeEOF(t *testing.T) {
	server := newSenderTestServer(t)
	connection, peer, sender := attachSenderTestConnection(t, server, "final")
	sender.enqueue([]byte("notice"), "notice", nil)
	sender.enqueue([]byte("reply"), "reply", nil)
	server.closeTCPAfterFlush(connection)
	if sender.enqueue([]byte("late"), "late", nil) {
		t.Fatal("draining sender accepted new data")
	}
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	data, err := io.ReadAll(peer)
	if err != nil || string(data) != "noticereply" {
		t.Fatalf("final data = %q, err = %v", data, err)
	}
	awaitSenderSignal(t, sender.exited)
}

func TestTCPSenderTransportFailuresCloseOnce(t *testing.T) {
	for _, failure := range []string{"deadline", "write", "zero_write"} {
		t.Run(failure, func(t *testing.T) {
			server := newSenderTestServer(t)
			var output bytes.Buffer
			server.logWriter = &output
			connection, _, sender := attachSenderTestConnection(t, server, failure)
			switch failure {
			case "deadline":
				connection.deadlineError = errors.New("test deadline failure")
			case "write":
				connection.writeError = errors.New("test write failure")
			case "zero_write":
				connection.zeroWrite = true
			}
			if server.writeTCP(connection, failure, "local", "remote", []byte("packet"), "response") {
				t.Fatal("failed transport reported success")
			}
			awaitSenderSignal(t, sender.exited)
			for i := 0; i < 10; i++ {
				if server.enqueueTCP(connection, failure, "local", "remote", []byte("retry"), "retry") {
					t.Fatal("failed transport accepted a retry")
				}
			}
			if connection.closes.Load() != 1 || strings.Count(output.String(), "tcp_send_connection_failed") != 1 {
				t.Fatalf("failure handling repeated: %s", output.String())
			}
		})
	}
}

func TestTCPSenderStaleSnapshotCannotReviveUnregisteredConnection(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "retired")
	server.unregisterLiveSession(connection)
	awaitSenderSignal(t, sender.exited)
	if server.enqueueTCP(connection, "retired", "local", "remote", []byte("stale"), "stale") {
		t.Fatal("stale broadcast revived an unregistered connection")
	}
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	if len(server.tcpSenders) != 0 {
		t.Fatal("retired sender was retained or recreated")
	}
}
