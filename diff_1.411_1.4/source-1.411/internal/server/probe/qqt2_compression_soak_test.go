package probe

import (
	"encoding/json"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Opt-in natural-clock acceptance of repeated 30-second decoder leases. A
// receiver misses renewal for 40 seconds each minute, then resumes its existing
// context. This is local Go-to-Go exact-wire acceptance, not a game scene or
// independent x86 run. No production settings or player database are loaded.
func TestQQT2CompressionRenewalSoak(t *testing.T) {
	value := os.Getenv("QQT2_COMPRESSION_SOAK_SECONDS")
	if value == "" {
		t.Skip("set QQT2_COMPRESSION_SOAK_SECONDS=65..1800 for real-clock lease coverage")
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 65 || seconds > 1800 {
		t.Fatal("soak duration must be 65..1800 seconds")
	}
	m := qqt2NewCompressionMatrix(t, 8, false)
	m.allowRawFallback = true
	started := time.Now()
	nextRenewal := make([]time.Time, 8)
	for i := range nextRenewal {
		nextRenewal[i] = started.Add(10 * time.Second)
	}
	type summary struct {
		SecondsRequested            int     `json:"seconds_requested"`
		ElapsedSeconds              float64 `json:"elapsed_seconds"`
		Ticks                       uint64  `json:"ticks"`
		Copies                      uint64  `json:"copies"`
		Compressed                  uint64  `json:"compressed"`
		Raw                         uint64  `json:"raw"`
		PayloadBytes                uint64  `json:"udp_payload_bytes"`
		Renewals                    uint64  `json:"completed_renewals"`
		SuppressedRenewals          uint64  `json:"suppressed_renewals"`
		ExpiredLeaseRawChecks       uint64  `json:"expired_lease_raw_checks"`
		ActiveLeaseCompressedChecks uint64  `json:"active_lease_compressed_checks"`
		MaxTickLatenessMS           float64 `json:"max_tick_lateness_ms"`
		MaxSampledHeapBytes         uint64  `json:"max_sampled_go_heap_bytes"`
		FinalGoroutines             int     `json:"final_goroutines"`
		GameSceneExecuted           bool    `json:"game_scene_executed"`
	}
	result := summary{SecondsRequested: seconds}
	lastMinute := -1
	for tick := 0; ; tick++ {
		due := started.Add(time.Duration(tick) * 50 * time.Millisecond)
		if !due.Before(started.Add(time.Duration(seconds) * time.Second)) {
			break
		}
		if delay := time.Until(due); delay > 0 {
			time.Sleep(delay)
		}
		now := time.Now()
		elapsed := now.Sub(started)
		late := now.Sub(due).Seconds() * 1000
		if late > result.MaxTickLatenessMS {
			result.MaxTickLatenessMS = late
		}
		minute, phase := int(elapsed/time.Minute), int(elapsed/time.Second)%60
		suppressed := minute % 8
		for i := range m.f.players {
			if now.Before(nextRenewal[i]) {
				continue
			}
			nextRenewal[i] = now.Add(10 * time.Second)
			if i == suppressed && phase >= 10 && phase < 50 {
				result.SuppressedRenewals++
				continue
			}
			context := m.contexts[i]
			context.Counter++
			m.acks[i] = compressionTestHello(t, m.f, i, context)
			m.contexts[i] = context
			result.Renewals++
		}
		m.round(t, uint32(tick+1), 77, "real_clock_lease")
		for _, d := range m.deliveries {
			result.Copies++
			result.PayloadBytes += uint64(len(d.Wire) / 2)
			if d.Compressed {
				result.Compressed++
			} else {
				result.Raw++
			}
			// Avoid a boundary-timing assertion at exactly 30 seconds. Test
			// stable expired/active regions using the receiver's actual wire.
			if d.Recipient-1 == suppressed && phase >= 36 && phase <= 44 {
				if d.Compressed {
					t.Fatal("expired receiver lease still emitted compressed data")
				}
				result.ExpiredLeaseRawChecks++
			} else if phase >= 56 && phase <= 59 {
				if !d.Compressed {
					t.Fatal("periodic renewal did not restore compression")
				}
				result.ActiveLeaseCompressedChecks++
			}
		}
		// Keep only this tick's wire fixture in memory; the long run retains
		// counters, not millions of copies of synthetic packet contents.
		m.deliveries = m.deliveries[:0]
		result.Ticks++
		if minute != lastMinute {
			lastMinute = minute
			var memory runtime.MemStats
			runtime.ReadMemStats(&memory)
			if memory.HeapAlloc > result.MaxSampledHeapBytes {
				result.MaxSampledHeapBytes = memory.HeapAlloc
			}
			t.Logf("soak_elapsed_seconds=%.3f ticks=%d copies=%d compressed=%d raw=%d renewals=%d heap_bytes=%d", elapsed.Seconds(), result.Ticks, result.Copies, result.Compressed, result.Raw, result.Renewals, memory.HeapAlloc)
		}
	}
	result.ElapsedSeconds = time.Since(started).Seconds()
	result.FinalGoroutines = runtime.NumGoroutine()
	stats := m.f.server.roomPeerBandwidth.totals
	if stats.Datagrams != result.Copies || stats.PayloadBytes != result.PayloadBytes ||
		result.Copies != result.Ticks*56 || result.Compressed+result.Raw != result.Copies ||
		result.ExpiredLeaseRawChecks == 0 || result.ActiveLeaseCompressedChecks == 0 {
		t.Fatal("soak did not reconcile exact UDP deliveries and lease transitions")
	}
	if m.f.server.roomPeerCompression.count.Load() > 8 {
		t.Fatal("receiver capabilities exceeded the eight live peers")
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, "compression-renewal-soak-counters.json", data)
	t.Logf("soak_complete %s", data)
}
