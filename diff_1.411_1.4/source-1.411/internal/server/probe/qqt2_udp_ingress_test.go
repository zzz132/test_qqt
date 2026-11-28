package probe

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Hold the producer after a space wake-up, before it observes cancellation.
// The consumer can finish its prior window in this legitimate interleaving.
type qqt2IngressWindowContext struct {
	context.Context
	calls   int
	entered chan struct{}
	resume  chan struct{}
}

func (ctx *qqt2IngressWindowContext) Err() error {
	ctx.calls++
	if ctx.calls == 2 {
		close(ctx.entered)
		<-ctx.resume
	}
	return ctx.Context.Err()
}

func TestQQT2UDPIngressCanceledWaitAcrossReportWindow(t *testing.T) {
	queue := newUDPReceiveQueue(1, 16)
	queue.push(t.Context(), udpReceivedPacket{data: []byte("first"), length: 5})
	inner, cancel := context.WithCancel(t.Context())
	gate := &qqt2IngressWindowContext{Context: inner, entered: make(chan struct{}), resume: make(chan struct{})}
	var once sync.Once
	release := func() { once.Do(func() { close(gate.resume) }) }
	done := make(chan bool, 1)
	go func() {
		defer close(done)
		done <- queue.push(gate, udpReceivedPacket{data: []byte("last"), length: 4})
	}()
	t.Cleanup(func() {
		cancel()
		release()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("producer did not stop during cleanup")
		}
	})
	waitUDPCondition(t, func() bool { queue.mu.Lock(); defer queue.mu.Unlock(); return queue.report.Backpressure == 1 })
	packet, ok := queue.pop()
	if !ok {
		t.Fatal("missing original admitted packet")
	}
	queue.handled(packet, time.Now(), time.Now())
	select {
	case <-gate.entered:
	case <-time.After(time.Second):
		t.Fatal("producer did not reach the window fence")
	}
	// Ensure a positive measured wait even with coarse Windows clock resolution.
	for began := time.Now(); time.Since(began) < time.Millisecond; {
		time.Sleep(time.Millisecond)
	}
	firstAt := time.Now().Add(11 * time.Second)
	first, ok := queue.takeReport(firstAt)
	if !ok || first.QueuePackets != 0 || first.EnqueueAttempts != 2 || first.Processed != 1 {
		t.Fatalf("first report: %+v", first)
	}
	cancel()
	release()
	select {
	case accepted := <-done:
		if accepted {
			t.Fatal("cancelled producer admitted a packet")
		}
	case <-time.After(time.Second):
		t.Fatal("producer leaked")
	}
	second, ok := queue.takeReport(firstAt.Add(11 * time.Second))
	if !ok || second.EnqueueCanceledDatagrams != 1 || second.EnqueueCanceledBytes != 4 || second.BackpressureMS <= 0 {
		t.Fatalf("late cancellation-only window was discarded: ready=%v report=%+v", ok, second)
	}
	if second.EnqueueAttempts != 0 || second.ReceivedDatagrams != 0 || second.Processed != 0 || second.QueuePackets != 0 {
		t.Fatalf("double counted previous window: %+v", second)
	}
	if _, ok := queue.takeReport(firstAt.Add(22 * time.Second)); ok {
		t.Fatal("empty window emitted again")
	}
}
