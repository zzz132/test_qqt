package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"testing"
	"time"
)

// Read the public JSON report rather than new Go fields, so the same assertions
// compile against the frozen preimage. A missing metric is a business failure,
// not a compiler failure or a fabricated red execution.
func solHReportFields(t *testing.T, queue *udpReceiveQueue) map[string]any {
	t.Helper()
	queue.mu.Lock()
	data, err := json.Marshal(queue.report)
	queue.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func solHMetric(t *testing.T, fields map[string]any, name string) uint64 {
	t.Helper()
	value, exists := fields[name]
	if !exists {
		t.Fatalf("missing measured stage %q; enqueue counts cannot substitute for socket reads", name)
	}
	number, ok := value.(float64)
	if !ok || number < 0 || number != float64(uint64(number)) {
		t.Fatalf("invalid stage %q: %v", name, value)
	}
	return uint64(number)
}

func solHReader(t *testing.T, queue *udpReceiveQueue, maxPacketSize int) (*net.UDPConn, *net.UDPConn, context.CancelFunc, <-chan struct{}, *error) {
	t.Helper()
	listener, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var readerError error
	go func() {
		defer close(done)
		readerError = readUDPIntoQueue(ctx, listener, maxPacketSize, queue)
	}()
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("reader did not stop within the existing one-second bound")
		}
	})
	return listener, client, cancel, done, &readerError
}

func solHWrite(t *testing.T, client, listener *net.UDPConn, data []byte) {
	t.Helper()
	if n, err := client.WriteToUDP(data, listener.LocalAddr().(*net.UDPAddr)); err != nil || n != len(data) {
		t.Fatalf("ordinary source write: n=%d expected=%d err=%v", n, len(data), err)
	}
}

func TestSolHSocketReadAndEnqueueCancellationAreSeparate(t *testing.T) {
	queue := newUDPReceiveQueue(1, 16)
	listener, client, cancel, done, readerError := solHReader(t, queue, 16)
	solHWrite(t, client, listener, []byte("first"))
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.ReceivedDatagrams == 1
	})
	solHWrite(t, client, listener, []byte("second"))
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Backpressure == 1
	})
	cancel()
	_ = listener.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full producer did not cancel")
	}
	if *readerError != nil {
		t.Fatal(*readerError)
	}
	fields := solHReportFields(t, queue)
	for name, want := range map[string]uint64{
		"socket_read_datagrams": 2, "socket_read_bytes": 11,
		"enqueue_attempts": 2, "received_datagrams": 1,
		"enqueue_canceled_datagrams": 1, "enqueue_canceled_bytes": 6,
		"dequeued_datagrams": 0, "processed_datagrams": 0,
	} {
		if got := solHMetric(t, fields, name); got != want {
			t.Fatalf("%s=%d want %d", name, got, want)
		}
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.count != 1 || queue.bytes != 5 || queue.report.PeakPackets != 1 {
		t.Fatal("cancellation changed the admitted tail or its memory bound")
	}
}

func TestSolHCanceledBackpressureKeepsElapsedWait(t *testing.T) {
	queue := newUDPReceiveQueue(1, 16)
	if !queue.push(t.Context(), udpReceivedPacket{data: []byte("first"), length: 5}) {
		t.Fatal("first enqueue failed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- queue.push(ctx, udpReceivedPacket{data: []byte("next"), length: 4}) }()
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Backpressure == 1
	})
	for began := time.Now(); time.Since(began) < time.Millisecond; {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case accepted := <-done:
		if accepted {
			t.Fatal("cancelled enqueue was admitted")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled producer was not joined")
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.report.BackpressureMS <= 0 {
		t.Fatalf("cancelled final wait was lost: backpressure=%d elapsed_ms=%f", queue.report.Backpressure, queue.report.BackpressureMS)
	}
}

func TestSolHOversizedReadsKeepByteBudgetAndZeroLengthDatagrams(t *testing.T) {
	queue := newUDPReceiveQueue(4, 8)
	listener, client, cancel, done, readerError := solHReader(t, queue, 8)
	solHWrite(t, client, listener, []byte{})
	solHWrite(t, client, listener, bytes.Repeat([]byte{'x'}, 64))
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.ReceivedDatagrams == 2
	})
	cancel()
	_ = listener.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle reader did not stop")
	}
	if *readerError != nil {
		t.Fatal(*readerError)
	}
	fields := solHReportFields(t, queue)
	for name, want := range map[string]uint64{
		"socket_read_datagrams": 2, "socket_read_bytes": 64,
		"socket_oversized_datagrams": 1, "enqueue_attempts": 2,
		"received_datagrams": 2, "received_bytes": 64,
		"enqueue_canceled_datagrams": 0,
	} {
		if got := solHMetric(t, fields, name); got != want {
			t.Fatalf("%s=%d want %d", name, got, want)
		}
	}
	for index, want := range []int{0, 64} {
		packet, ok := queue.pop()
		if !ok || packet.length != want || len(packet.data) != 0 || packet.remote == nil {
			t.Fatalf("packet %d lost zero-length/oversize/address semantics: %+v", index, packet)
		}
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.count != 0 || queue.bytes != 0 || queue.report.PeakBytes != 0 {
		t.Fatal("oversized data was copied into the bounded queue")
	}
}

func TestSolHDequeueAndHandlerReturnRemainDifferentStages(t *testing.T) {
	queue := newUDPReceiveQueue(2, 8)
	buffer := []byte("one")
	if !queue.push(t.Context(), udpReceivedPacket{data: buffer, length: 3, receivedAt: time.Now()}) {
		t.Fatal("enqueue failed")
	}
	copy(buffer, "bad")
	packet, ok := queue.pop()
	if !ok || !bytes.Equal(packet.data, []byte("one")) {
		t.Fatal("reader-owned data escaped without an independent copy")
	}
	fields := solHReportFields(t, queue)
	if solHMetric(t, fields, "dequeued_datagrams") != 1 || solHMetric(t, fields, "processed_datagrams") != 0 {
		t.Fatal("a dequeue was counted as a completed handler")
	}
	queue.handled(packet, time.Now(), time.Now())
	fields = solHReportFields(t, queue)
	if solHMetric(t, fields, "dequeued_datagrams") != 1 || solHMetric(t, fields, "processed_datagrams") != 1 {
		t.Fatal("handler return did not finish exactly one dequeued packet")
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	for _, slot := range queue.packets {
		if slot.data != nil || slot.remote != nil || slot.length != 0 {
			t.Fatal("consumed queue slot retains payload/address ownership")
		}
	}
}

func TestSolHReportsResetCountersWithoutErasingQueueState(t *testing.T) {
	queue := newUDPReceiveQueue(2, 8)
	queue.push(t.Context(), udpReceivedPacket{data: []byte{1}, length: 1})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if queue.push(ctx, udpReceivedPacket{data: []byte{2}, length: 1}) {
		t.Fatal("pre-cancelled enqueue was admitted")
	}
	firstAt := time.Now().Add(11 * time.Second)
	first, ok := queue.takeReport(firstAt)
	if !ok || first.QueuePackets != 1 || first.QueueBytes != 1 {
		t.Fatal("window boundary erased the pending tail")
	}
	data, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if solHMetric(t, fields, "enqueue_attempts") != 2 || solHMetric(t, fields, "enqueue_canceled_datagrams") != 1 {
		t.Fatal("window omitted pre-cancelled push")
	}
	packet, ok := queue.pop()
	if !ok || !bytes.Equal(packet.data, []byte{1}) {
		t.Fatal("tail changed across the report reset")
	}
	queue.handled(packet, time.Now(), time.Now())
	second, ok := queue.takeReport(firstAt.Add(11 * time.Second))
	if !ok || second.ReceivedDatagrams != 0 || second.Processed != 1 || second.QueuePackets != 0 || second.PeakPackets != 1 {
		t.Fatal("cross-window event counters or retained high-water mark changed")
	}
	if _, ready := queue.takeReport(firstAt.Add(22 * time.Second)); ready {
		t.Fatal("empty report became non-empty after reset")
	}
}

func TestSolHProductionConsumerKeepsOrderedEchoAndEmptyTail(t *testing.T) {
	server := &Server{config: Config{MaxPacketSize: 128}, logWriter: io.Discard}
	queue := newUDPReceiveQueue(32, 4096)
	listener, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.serveUDPQueued(ctx, listener, ListenerConfig{Name: "sol-H-ordinary-echo", Response: ResponseConfig{EchoAfterReceive: true}}, queue)
	}()
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("production consumer did not stop")
		}
	})
	for index := range 32 {
		payload := []byte(fmt.Sprintf("ordinary-%04d", index))
		solHWrite(t, client, listener, payload)
		if got := recoveryTestRead(t, client); !bytes.Equal(got, payload) {
			t.Fatalf("echo %d lost or reordered bytes: %q", index, got)
		}
	}
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Processed == 32
	})
	cancel()
	_ = listener.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("joined echo consumer did not stop")
	}
	fields := solHReportFields(t, queue)
	for _, name := range []string{"socket_read_datagrams", "enqueue_attempts", "received_datagrams", "dequeued_datagrams", "processed_datagrams"} {
		if got := solHMetric(t, fields, name); got != 32 {
			t.Fatalf("%s=%d want 32", name, got)
		}
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.count != 0 || queue.bytes != 0 || queue.report.PeakPackets > 32 || queue.report.PeakBytes > 4096 {
		t.Fatal("normal completion did not retain the packet/byte bounds and empty tail")
	}
	// This drains while the listener is live. Cancellation still must NOT
	// forward a queued tail; the existing full-shutdown regression remains run.
}
