package probe

import (
	"net/http"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
)

type transportHTTPWriter struct {
	http.ResponseWriter
	counter *transportTrafficCounters
}

func (writer transportHTTPWriter) Unwrap() http.ResponseWriter { return writer.ResponseWriter }

func (writer transportHTTPWriter) Write(data []byte) (int, error) {
	n, err := writer.ResponseWriter.Write(data)
	delta := transportLaneReport{}
	if n > 0 && n <= len(data) {
		delta.OutputWrites, delta.OutputBytes = 1, uint64(n)
	}
	if err != nil || n != len(data) {
		delta.WriteErrors = 1
	}
	writer.counter.record(time.Now(), trafficSpectatorHTTP, delta)
	return n, err
}

// Fixed lanes, not maps keyed by rooms/accounts/IPs. These are payload bytes
// accepted by the local socket, not NIC bandwidth or peer delivery receipts.
const (
	trafficAdventureUDP = iota
	trafficCompetitiveUDP
	trafficChatUDP
	trafficOtherUDP
	trafficChatTCP
	trafficSpectatorTCP
	trafficSpectatorHTTP
	trafficDirectControlUDP
	trafficLaneCount
)

var trafficLaneNames = [trafficLaneCount]string{
	"adventure_udp_relay", "competitive_udp_relay", "chat_udp_relay", "other_udp_relay",
	"chat_tcp", "spectator_tcp", "spectator_http",
	"authenticated_direct_probe_udp",
}

// The UDP health timer and first packet have different start times. A first
// flush can occur near 20s, so keep enough bounded slots for that real window.
// Pauses longer than this still explicitly mark the exported bins incomplete.
const transportSecondSlots = 32

type transportLaneReport struct {
	InputPackets       uint64    `json:"input_packets"`
	InputBytes         uint64    `json:"input_payload_bytes"`
	OutputWrites       uint64    `json:"output_writes"`
	OutputBytes        uint64    `json:"output_payload_bytes"`
	WriteErrors        uint64    `json:"write_errors"`
	OuterRepeats       uint64    `json:"repeated_native_outer_sequences"`
	AuditRetries       uint64    `json:"audit_retries"`
	DirectBytes        uint64    `json:"confirmed_offloaded_payload_bytes"`
	InputSizeBuckets   [6]uint64 `json:"input_size_buckets_le_64_128_256_512_1024_over"`
	OutputSizeBuckets  [6]uint64 `json:"output_size_buckets_le_64_128_256_512_1024_over"`
	PeakSecondOutBytes uint64    `json:"peak_utc_second_output_payload_bytes"`
}

type transportTrafficReport struct {
	Start              time.Time                       `json:"start_utc"`
	End                time.Time                       `json:"end_utc"`
	WindowMS           int64                           `json:"window_ms"`
	Lanes              map[string]transportLaneReport  `json:"lanes"`
	OutputSecondBins   map[string][]transportSecondBin `json:"output_utc_second_bins"`
	SecondBinsComplete bool                            `json:"output_utc_second_bins_complete"`
	Coverage           string                          `json:"coverage"`
	PeakMeaning        string                          `json:"peak_meaning"`
}

type transportSecondBin struct {
	UTCSecond    int64  `json:"utc_second"`
	OutputBytes  uint64 `json:"output_payload_bytes"`
	OutputWrites uint64 `json:"output_writes"`
}

type transportTrafficCounters struct {
	mu      sync.Mutex
	start   time.Time
	totals  [trafficLaneCount]transportLaneReport
	seconds [trafficLaneCount][transportSecondSlots]int64
	bytes   [trafficLaneCount][transportSecondSlots]uint64
	writes  [trafficLaneCount][transportSecondSlots]uint64
}

func trafficSizeBucket(size uint64) int {
	for i, upper := range [...]uint64{64, 128, 256, 512, 1024} {
		if size <= upper {
			return i
		}
	}
	return 5
}

func (counter *transportTrafficCounters) record(now time.Time, lane int, delta transportLaneReport) {
	if lane < 0 || lane >= trafficLaneCount {
		return
	}
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.start.IsZero() {
		counter.start = now
	}
	total := &counter.totals[lane]
	total.InputPackets += delta.InputPackets
	total.InputBytes += delta.InputBytes
	total.OutputWrites += delta.OutputWrites
	total.OutputBytes += delta.OutputBytes
	total.WriteErrors += delta.WriteErrors
	total.OuterRepeats += delta.OuterRepeats
	total.AuditRetries += delta.AuditRetries
	total.DirectBytes += delta.DirectBytes
	// Callers record one physical input or output write at a time. Aggregate
	// retry/offload updates deliberately do not enter packet-size histograms.
	if delta.InputPackets == 1 {
		total.InputSizeBuckets[trafficSizeBucket(delta.InputBytes)]++
	}
	if delta.OutputWrites == 1 {
		total.OutputSizeBuckets[trafficSizeBucket(delta.OutputBytes)]++
	}
	if delta.OutputBytes > 0 {
		second := now.Unix()
		slot := int((second%transportSecondSlots + transportSecondSlots) % transportSecondSlots)
		if second != counter.seconds[lane][slot] {
			counter.seconds[lane][slot], counter.bytes[lane][slot], counter.writes[lane][slot] = second, 0, 0
		}
		counter.bytes[lane][slot] += delta.OutputBytes
		counter.writes[lane][slot] += delta.OutputWrites
		total.PeakSecondOutBytes = max(total.PeakSecondOutBytes, counter.bytes[lane][slot])
	}
}

// Called with mu held. Export disjoint per-window increments for at most 32
// UTC seconds per lane; never an unbounded map of all historical seconds.
// A delayed flush can overwrite a slot. In that case totals/maxima remain,
// but incomplete bins must not be presented as an exact natural-second peak.
func (counter *transportTrafficCounters) outputSecondBins() (map[string][]transportSecondBin, bool) {
	result := make(map[string][]transportSecondBin)
	complete := true
	for lane, total := range counter.totals {
		var size, writes uint64
		for slot, bytes := range counter.bytes[lane] {
			if bytes == 0 {
				continue
			}
			count := counter.writes[lane][slot]
			result[trafficLaneNames[lane]] = append(result[trafficLaneNames[lane]], transportSecondBin{
				UTCSecond: counter.seconds[lane][slot], OutputBytes: bytes, OutputWrites: count})
			size += bytes
			writes += count
		}
		if size != total.OutputBytes || writes != total.OutputWrites {
			complete = false
		}
	}
	return result, complete
}

func (counter *transportTrafficCounters) take(now time.Time) (transportTrafficReport, bool) {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.start.IsZero() || now.Sub(counter.start) < 10*time.Second {
		return transportTrafficReport{}, false
	}
	report := transportTrafficReport{Start: counter.start.UTC(), End: now.UTC(), WindowMS: now.Sub(counter.start).Milliseconds(),
		Lanes:       make(map[string]transportLaneReport, trafficLaneCount),
		Coverage:    "validated native UDP multicast relay; authenticated direct probe control; chat-prefixed TCP responses; PC spectator frames; mobile spectator stream payload writes; excludes other TCP/HTTP/control/NIC/TLS headers",
		PeakMeaning: "legacy peak field is max within this report's partial UTC seconds; sum disjoint complete output_utc_second_bins for the same UTC second across reports to recover the observed calendar-second payload peak; first/last selection seconds can be partial; incomplete bounded bins cannot prove an exact peak; not an instantaneous NIC peak"}
	report.OutputSecondBins, report.SecondBinsComplete = counter.outputSecondBins()
	for i, total := range counter.totals {
		if total != (transportLaneReport{}) {
			report.Lanes[trafficLaneNames[i]] = total
		}
	}
	counter.totals = [trafficLaneCount]transportLaneReport{}
	// Do not carry a partial calendar second into the next reporting window:
	// counters are disjoint increments, not overlapping moving totals.
	counter.seconds = [trafficLaneCount][transportSecondSlots]int64{}
	counter.bytes = [trafficLaneCount][transportSecondSlots]uint64{}
	counter.writes = [trafficLaneCount][transportSecondSlots]uint64{}
	counter.start = now
	return report, len(report.Lanes) != 0
}

func (server *Server) roomTrafficLane(roomID uint16) int {
	if state, ok := server.worldState().Room(roomID); ok {
		switch state.Snapshot().Settings.GameType {
		case roomstate.GameTypeAdventure:
			return trafficAdventureUDP
		case roomstate.GameTypeCompetitiveNoItem, roomstate.GameTypeCompetitiveItem, roomstate.GameTypeCompetitiveLoot:
			return trafficCompetitiveUDP
		case roomstate.GameTypeChat:
			return trafficChatUDP
		}
	}
	return trafficOtherUDP
}

// A fixed histogram gives upper bounds rather than claiming exact quantiles.
type transportLatencyHistogram [12]uint64

var transportLatencyBoundsMS = [11]float64{0.1, 0.25, 0.5, 1, 2, 5, 10, 25, 50, 100, 1000}

func (histogram *transportLatencyHistogram) add(milliseconds float64) {
	for i, upper := range transportLatencyBoundsMS {
		if milliseconds <= upper {
			histogram[i]++
			return
		}
	}
	histogram[11]++
}

func (histogram transportLatencyHistogram) upper(percent uint64, maximum float64) float64 {
	var total, cumulative uint64
	for _, count := range histogram {
		total += count
	}
	if total == 0 {
		return 0
	}
	threshold := (total*percent + 99) / 100
	for i, count := range histogram {
		cumulative += count
		if cumulative >= threshold {
			if i < len(transportLatencyBoundsMS) {
				return min(transportLatencyBoundsMS[i], maximum)
			}
			return maximum
		}
	}
	return maximum
}
