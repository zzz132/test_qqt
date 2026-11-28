package probe

// Opt-in, bounded, paced loopback measurement. The same encrypted datagram is
// passed to both existing compaction settings. This is not a public load test,
// direct-mode benchmark, actual game scene, or a claim about 1200 players.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"
)

type qqt2PacedResult struct {
	Mode                 string                  `json:"mode"`
	Players              int                     `json:"players"`
	EventSHA             string                  `json:"plaintext_event_sha256"`
	EncryptedInputSHA    string                  `json:"encrypted_input_sha256"`
	ReceivedPackets      uint64                  `json:"received_packets"`
	ReceivedPayloadBytes uint64                  `json:"received_payload_bytes"`
	LegacyPendingPackets uint64                  `json:"legacy_pending_packets"`
	LegacyPendingBytes   uint64                  `json:"legacy_pending_bytes"`
	Traffic              roomPeerBandwidthReport `json:"production_counter"`
	Transport            transportTrafficReport  `json:"production_transport"`
	RelayReadP50MS       float64                 `json:"handler_plus_loopback_read_p50_ms"`
	RelayReadP95MS       float64                 `json:"handler_plus_loopback_read_p95_ms"`
	RelayReadP99MS       float64                 `json:"handler_plus_loopback_read_p99_ms"`
	RelayReadMaxMS       float64                 `json:"handler_plus_loopback_read_max_ms"`
	StartedUTC           time.Time               `json:"started_utc"`
	FinishedUTC          time.Time               `json:"finished_utc"`
	TraceWallSeconds     float64                 `json:"trace_wall_seconds"`
	PeakLanePayloadMbps  float64                 `json:"single_lane_utc_second_payload_peak_mbps"`
	MaximumPacerLagMS    float64                 `json:"maximum_pacer_lag_ms"`
}

func TestQQT2PacedRelayWire(t *testing.T) {
	if os.Getenv("QQT2_PACED_MATRIX") != "1" {
		t.Skip("opt in with QQT2_PACED_MATRIX=1; about 11 seconds per player-count")
	}
	count, err := strconv.Atoi(os.Getenv("QQT2_PACED_PLAYERS"))
	if err != nil || (count != 2 && count != 3 && count != 4 && count != 8) {
		t.Fatal("QQT2_PACED_PLAYERS must be 2, 3, 4 or 8")
	}
	if os.Getenv("QQT2_MATRIX_OUTPUT") == "" {
		t.Fatal("QQT2_MATRIX_OUTPUT is required for retained paced evidence")
	}
	const events = 64
	const interval = 160 * time.Millisecond
	rooms := []*qqt2MatrixRoom{qqt2NewMatrixRoom(t, count), qqt2NewMatrixRoom(t, count)}
	rooms[0].server.config.DisableRoomPeerRouteCompaction = true
	logs := make([]bytes.Buffer, 2)
	results := []qqt2PacedResult{{Mode: "uncompacted", Players: count}, {Mode: "compacted", Players: count}}
	timings := make([][]float64, 2)
	for i, r := range rooms {
		r.server.logWriter = &logs[i]
	}
	plainHash, encryptedHash := sha256.New(), sha256.New()
	start := time.Now()
	maxLag := time.Duration(0)
	for index := 1; index <= events; index++ {
		target := start.Add(time.Duration(index-1) * interval)
		if remaining := time.Until(target); remaining > 0 {
			time.Sleep(remaining)
		}
		maxLag = max(maxLag, time.Since(target))
		for sender := range rooms[0].players {
			packet, plain, _ := rooms[0].packet(t, sender, index, 77)
			plainHash.Write(plain)
			encryptedHash.Write(packet)
			// Alternate order to avoid always giving one setting the first slot.
			for order := 0; order < 2; order++ {
				variant := (order + index) % 2
				begin := time.Now()
				out := rooms[variant].relay(t, sender, packet)
				timings[variant] = append(timings[variant], float64(time.Since(begin))/float64(time.Millisecond))
				for _, raw := range out {
					results[variant].ReceivedPackets++
					results[variant].ReceivedPayloadBytes += uint64(len(raw))
				}
			}
		}
	}
	// Complete the actual trace interval. Do not fabricate time.Now()+11s.
	if remaining := time.Until(start.Add(events * interval)); remaining > 0 {
		time.Sleep(remaining)
	}
	for i, r := range rooms {
		finish := time.Now()
		r.server.flushRoomPeerBandwidth(finish)
		result := &results[i]
		result.StartedUTC, result.FinishedUTC = start.UTC(), finish.UTC()
		result.TraceWallSeconds = finish.Sub(start).Seconds()
		result.EventSHA, result.EncryptedInputSHA = hex.EncodeToString(plainHash.Sum(nil)), hex.EncodeToString(encryptedHash.Sum(nil))
		result.MaximumPacerLagMS = float64(maxLag) / float64(time.Millisecond)
		var foundGlobal, foundTransport bool
		scanner := bufio.NewScanner(bytes.NewReader(logs[i].Bytes()))
		for scanner.Scan() {
			var event struct {
				Event     string                  `json:"event"`
				Global    roomPeerBandwidthReport `json:"room_peer_bandwidth"`
				Transport transportTrafficReport  `json:"transport_traffic"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			if event.Event == "room_peer_udp_bandwidth_summary" {
				if foundGlobal {
					t.Fatal("unexpected overlapping global summaries")
				}
				result.Traffic, foundGlobal = event.Global, true
			}
			if event.Event == "transport_traffic_summary" {
				result.Transport, foundTransport = event.Transport, true
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if !foundGlobal || !foundTransport {
			t.Fatal("real elapsed reporting window did not produce counters")
		}
		want := uint64(events * count * (count - 1))
		if result.ReceivedPackets != want || result.Traffic.Datagrams != want || result.Traffic.PayloadBytes != result.ReceivedPayloadBytes || result.Traffic.WriteErrors != 0 {
			t.Fatal("actual loopback delivery differs from production output counters")
		}
		// Every multicast in this fixture uses a single fixed game-type lane.
		// Never add independent per-lane peaks as though they were simultaneous.
		if len(result.Transport.Lanes) != 1 {
			t.Fatalf("expected one payload lane, got %d", len(result.Transport.Lanes))
		}
		for _, lane := range result.Transport.Lanes {
			if lane.OutputBytes != result.ReceivedPayloadBytes || lane.OutputWrites != want {
				t.Fatal("transport counters differ from actual loopback bytes")
			}
			result.PeakLanePayloadMbps = float64(lane.PeakSecondOutBytes) * 8 / 1e6
		}
		for _, stat := range r.server.roomPeerRelayStats {
			result.LegacyPendingPackets += stat.Packets
			result.LegacyPendingBytes += stat.Bytes
		}
		sort.Float64s(timings[i])
		quantile := func(p int) float64 { return timings[i][(len(timings[i])*p+99)/100-1] }
		result.RelayReadP50MS, result.RelayReadP95MS, result.RelayReadP99MS = quantile(50), quantile(95), quantile(99)
		result.RelayReadMaxMS = timings[i][len(timings[i])-1]
		qqt2MatrixWrite(t, fmt.Sprintf("paced-%dp-%s.jsonl", count, result.Mode), logs[i].Bytes())
		t.Logf("%s players=%d received=%d bytes=%d wall=%.3fs UTC-second payload peak=%.6f Mbps handler+read p99=%.3fms lag=%.3fms", result.Mode, count, result.ReceivedPackets, result.ReceivedPayloadBytes, result.TraceWallSeconds, result.PeakLanePayloadMbps, result.RelayReadP99MS, result.MaximumPacerLagMS)
	}
	data, err := json.MarshalIndent(struct {
		Scope   string            `json:"scope"`
		Events  int               `json:"events_per_sender"`
		PaceMS  int               `json:"event_interval_ms"`
		Results []qqt2PacedResult `json:"results"`
	}{"paired, alternating, production handler plus real loopback, one fixed room per variant; paced fixture not native scene/NAT/public load; process CPU includes both variants and harness", events, int(interval / time.Millisecond), results}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	qqt2MatrixWrite(t, fmt.Sprintf("paced-%dp.json", count), data)
}
