package probe

import (
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

func TestTCPSenderDropsSupersededQueuedPacketAndContinues(t *testing.T) {
	server := newSenderTestServer(t)
	connection, peer, sender := attachSenderTestConnection(t, server, "superseded")
	var current atomic.Bool
	current.Store(true)
	var checks atomic.Int32
	guard := func() bool {
		checks.Add(1)
		return current.Load()
	}
	if !sender.enqueue([]byte("first"), "first", nil) {
		t.Fatal("first enqueue failed")
	}
	awaitSenderSignal(t, connection.entered)
	complete := make(chan bool, 1)
	if !sender.enqueueIfCurrent([]byte("old"), "old", complete, guard) {
		t.Fatal("guarded enqueue failed")
	}
	if !server.enqueueTCPIfCurrent(connection, "superseded", "local", "remote", []byte("fresh"), "fresh", func() bool { return true }) {
		t.Fatal("fresh enqueue failed")
	}
	if checks.Load() != 0 {
		t.Fatal("guard ran at enqueue rather than after the blocked write")
	}
	current.Store(false)
	read := make(chan error, 1)
	go func() {
		_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		data := make([]byte, len("firstfreshreply"))
		_, err := io.ReadFull(peer, data)
		if err == nil && string(data) != "firstfreshreply" {
			read <- fmt.Errorf("unexpected guarded wire output: %q", data)
			return
		}
		read <- err
	}()
	if !server.writeTCP(connection, "superseded", "local", "remote", []byte("reply"), "reply") {
		t.Fatal("reply after superseded packet failed")
	}
	if err := <-read; err != nil {
		t.Fatal(err)
	}
	if !<-complete || checks.Load() != 1 {
		t.Fatal("superseded packet did not complete successfully after one check")
	}
	sender.mu.Lock()
	empty := sender.packets == 0 && sender.bytes == 0 && len(sender.queue) == 0 && sender.active == nil
	sender.mu.Unlock()
	if !empty || connection.closes.Load() != 0 {
		t.Fatal("superseded packet leaked accounting or closed transport")
	}
}

func TestTCPSenderGuardedWriteSkipDoesNotTouchSocket(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "guarded-write")
	finished := make(chan bool, 1)
	var unlocked atomic.Bool
	go func() {
		finished <- server.writeTCPIfCurrent(connection, "guarded-write", "local", "remote", []byte("old"), "old", func() bool {
			if sender.mu.TryLock() {
				unlocked.Store(true)
				sender.mu.Unlock()
			}
			return false
		})
	}()
	select {
	case ok := <-finished:
		if !ok {
			t.Fatal("superseded synchronous write reported transport failure")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("superseded synchronous write waited for a socket reader")
	}
	if !unlocked.Load() {
		t.Fatal("guard ran while sender mutex was locked")
	}
	select {
	case <-connection.entered:
		t.Fatal("superseded packet reached socket Write")
	default:
	}
	if connection.closes.Load() != 0 {
		t.Fatal("skipping superseded packet closed transport")
	}
}

func TestTCPSenderCloseWhileGuardRunsCompletesOnlyOnce(t *testing.T) {
	server := newSenderTestServer(t)
	connection, _, sender := attachSenderTestConnection(t, server, "guard-close")
	entered, release := make(chan struct{}), make(chan struct{})
	complete := make(chan bool, 1)
	if !sender.enqueueIfCurrent([]byte("old"), "old", complete, func() bool {
		close(entered)
		<-release
		return false
	}) {
		t.Fatal("guarded enqueue failed")
	}
	awaitSenderSignal(t, entered)
	server.stopTCP(connection)
	close(release)
	awaitSenderSignal(t, sender.exited)
	if <-complete {
		t.Fatal("closed transport reported success")
	}
	select {
	case <-complete:
		t.Fatal("close and guard skip both completed the same packet")
	default:
	}
	if sender.packets != 0 || sender.bytes != 0 || sender.active != nil {
		t.Fatal("close during guard retained queue accounting")
	}
}
