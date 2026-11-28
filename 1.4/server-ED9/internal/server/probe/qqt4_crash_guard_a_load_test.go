package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// This bounded regression has no configurable destination, rate or payload.
// It uses only synthetic registered peers and sockets bound to loopback by the
// existing fixture. Opt-in keeps the thirty-second check out of routine suites.
type qqt4CrashGuardALoadLog struct {
	lines, bytes, reliableRejected atomic.Uint64
}

func (output *qqt4CrashGuardALoadLog) Write(data []byte) (int, error) {
	output.lines.Add(1)
	output.bytes.Add(uint64(len(data)))
	var event logEvent
	if json.Unmarshal(data, &event) == nil && event.Event == "match_input_rejected_summary" {
		var kind int
		var count uint64
		if _, err := fmt.Sscanf(event.Result, "kind_%d_rejections_%d", &kind, &count); err == nil && kind == int(qqt4ReliableGameEventInput) {
			output.reliableRejected.Add(count)
		}
	}
	return len(data), nil
}

func TestQQT4CrashGuardABoundedMixedLoad(t *testing.T) {
	if os.Getenv("QQT4_CRASH_GUARD_LOAD") != "1" {
		t.Skip("explicit thirty-second loopback load acceptance only")
	}
	baselineGoroutines := runtime.NumGoroutine()
	runtime.GC()
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)
	baselineHeap := memory.HeapAlloc
	f, battle := qqt4LeaveFixture(t)
	f.server.capture = nil
	output := &qqt4CrashGuardALoadLog{}
	f.server.logWriter = output
	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			f.server.roomReadyTimeouts.close()
			f.server.roomActors.close()
			f.server.stopTCP(f.sender.connection)
			f.server.stopTCP(f.peer.connection)
			f.server.unregisterLiveSession(f.sender.connection)
			f.server.unregisterLiveSession(f.peer.connection)
			f.listener.Close()
			f.source.Close()
			f.target.Close()
		})
	}
	defer cleanup()
	goodMessage := qqt2AuthorityBomb(t, 1, game.PlayerUseBomb)
	goodUDP, _ := qqt4LeaveBatch(t, 1, goodMessage)
	badUDP, _ := qqt4LeaveBatch(t, 3, qqt2AuthoritySkill(t)) // unregistered author
	makeReliable := func(body []byte) []byte {
		payload, err := game.MarshalGameEventPayload(f.sender.UIN, 17, game.PlayerUseBomb, body)
		if err != nil {
			t.Fatal(err)
		}
		return testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, f.sender.Profile.PlayerID, f.sender.UIN, payload)
	}
	goodReliable, badReliable := makeReliable(goodMessage.Data), makeReliable(nil)
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTGameEventRelay: true}}
	dispatchReliable := func(wire []byte) bool {
		return f.server.handleTCPMessage(f.sender.connection, config, f.sender, "qqt4-bounded-load", "loopback", f.sender.remoteAddress, wire)
	}
	if !dispatchReliable(goodReliable) {
		t.Fatal("normal reliable warm-up failed")
	}
	f.send(t, goodUDP, 10)
	f.read(t, goodUDP, true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	var badUDPHandled, badReliableHandled atomic.Uint64
	errors := make(chan string, 2)
	for _, udp := range []bool{true, false} {
		workers.Add(1)
		go func(udp bool) {
			defer workers.Done()
			ticker := time.NewTicker(5 * time.Millisecond)
			defer ticker.Stop()
			for requests := 0; requests < 7000; requests++ {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				if udp {
					f.send(t, badUDP, 11)
					badUDPHandled.Add(1)
				} else {
					if !dispatchReliable(badReliable) {
						errors <- "invalid reliable input closed the healthy synthetic connection"
						cancel()
						return
					}
					badReliableHandled.Add(1)
				}
			}
		}(udp)
	}
	join := func() {
		cancel()
		joined := make(chan struct{})
		go func() { workers.Wait(); close(joined) }()
		select {
		case <-joined:
		case <-time.After(3 * time.Second):
			t.Error("bounded workers did not stop after cancellation")
		}
	}
	defer join()
	health := time.NewTicker(20 * time.Millisecond)
	defer health.Stop()
	metrics := time.NewTicker(time.Second)
	defer metrics.Stop()
	started := time.Now()
	var latencies []time.Duration
	var peakHeap uint64
	peakGoroutines, peakQueue, peakPackets, peakActiveWrites := 0, 0, 0, 0
	sequence := uint32(11)
run:
	for {
		select {
		case problem := <-errors:
			t.Fatal(problem)
		case <-ctx.Done():
			break run
		case <-health.C:
			before := time.Now()
			if !dispatchReliable(goodReliable) {
				t.Fatal("healthy reliable round-trip stopped")
			}
			f.send(t, goodUDP, sequence)
			f.read(t, goodUDP, true)
			sequence++
			latencies = append(latencies, time.Since(before))
		case <-metrics.C:
			runtime.ReadMemStats(&memory)
			peakHeap = max(peakHeap, memory.HeapAlloc)
			peakGoroutines = max(peakGoroutines, runtime.NumGoroutine())
			f.server.roomActors.mu.RLock()
			peakQueue = max(peakQueue, len(f.server.roomActors.shards[7%roomActorShardCount].commands))
			f.server.roomActors.mu.RUnlock()
			f.server.liveMu.RLock()
			for _, sender := range f.server.tcpSenders {
				sender.mu.Lock()
				peakPackets = max(peakPackets, sender.packets)
				if sender.active != nil {
					peakActiveWrites = max(peakActiveWrites, 1)
				}
				sender.mu.Unlock()
			}
			f.server.liveMu.RUnlock()
			if memory.HeapAlloc > baselineHeap+(128<<20) || runtime.NumGoroutine() > baselineGoroutines+64 || peakQueue > roomActorQueueSize || peakPackets > tcpSendMaxPackets {
				t.Fatal("synthetic load exceeded its predeclared resource envelope")
			}
		}
	}
	join()
	select {
	case problem := <-errors:
		t.Fatal(problem)
	default:
	}
	if time.Since(started) < 29*time.Second || len(latencies) < 1000 {
		t.Fatalf("load did not maintain healthy progress: elapsed=%s samples=%d", time.Since(started), len(latencies))
	}
	f.server.roomPeerRejections.mu.Lock()
	udpRejected := f.server.roomPeerRejections.counts[roomPeerUDPRejectUnauthorizedMulticast]
	f.server.roomPeerRejections.mu.Unlock()
	f.server.matchInputRejections.mu.Lock()
	reliableTail := f.server.matchInputRejections.buckets[qqt4ReliableGameEventInput].count
	f.server.matchInputRejections.mu.Unlock()
	if udpRejected != badUDPHandled.Load() || reliableTail+output.reliableRejected.Load() != badReliableHandled.Load() {
		t.Fatalf("handler rejection counts differ: udp=%d/%d reliable=%d/%d", udpRejected, badUDPHandled.Load(), reliableTail+output.reliableRejected.Load(), badReliableHandled.Load())
	}
	if qqt4CrashGuardAOutputHighWater(f) != sequence-1 || !battle.HasParticipant(1) || !battle.HasParticipant(2) || !battle.IsArbitrator(1) {
		t.Fatal("rejected input altered membership, arbitrator or healthy output sequence")
	}
	if output.lines.Load() > uint64(len(latencies))*4+100 {
		t.Fatal("diagnostic output grew with invalid request count")
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	percentile := func(p int) float64 { return float64(latencies[(len(latencies)-1)*p/100]) / float64(time.Millisecond) }
	if percentile(99) > 250 {
		t.Fatalf("healthy p99 latency exceeded 250 ms: %.3f", percentile(99))
	}
	cleanup()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > baselineGoroutines+4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	runtime.GC()
	runtime.ReadMemStats(&memory)
	if runtime.NumGoroutine() > baselineGoroutines+4 || memory.HeapAlloc > baselineHeap+(32<<20) {
		t.Fatal("synthetic resources did not recover after cleanup")
	}
	stats, err := json.Marshal(map[string]any{
		"seconds": time.Since(started).Seconds(), "healthy_tcp_dispatch_and_udp_deliveries": len(latencies),
		"udp_rejected": udpRejected, "reliable_rejected": reliableTail + output.reliableRejected.Load(),
		"p50_ms": percentile(50), "p95_ms": percentile(95), "p99_ms": percentile(99),
		"goroutines_baseline": baselineGoroutines, "goroutines_peak_sampled": peakGoroutines, "goroutines_after": runtime.NumGoroutine(),
		"go_heap_baseline_bytes": baselineHeap, "go_heap_peak_sampled_bytes": peakHeap, "go_heap_after_gc_bytes": memory.HeapAlloc,
		"actor_queue_peak_sampled": peakQueue, "tcp_packets_peak_sampled": peakPackets, "tcp_active_writes_peak_sampled": peakActiveWrites,
		"log_lines": output.lines.Load(), "log_bytes": output.bytes.Load(), "sample_interval_seconds": 1,
		"os_process_peak_memory": "not measured", "external_or_gui_client": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("QQT4_LOAD_STATS=%s", stats)
}
