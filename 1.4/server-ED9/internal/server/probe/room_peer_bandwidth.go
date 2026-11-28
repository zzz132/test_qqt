package probe

import (
	"sync"
	"time"
)

// Counts actual successful relay writes, not acknowledgements or delivery to
// the player. The IPv4+UDP estimate excludes TCP, downloads and link overhead.
type roomPeerBandwidthReport struct {
	WindowMS              int64   `json:"window_ms"`
	SourceDatagrams       uint64  `json:"source_datagrams"`
	InputBytes            uint64  `json:"input_bytes"`
	Datagrams             uint64  `json:"datagrams"`
	CompactedDatagrams    uint64  `json:"compacted_datagrams"`
	PayloadBytes          uint64  `json:"payload_bytes"`
	RouteBytesSaved       uint64  `json:"route_bytes_saved"`
	CompressedDatagrams   uint64  `json:"compressed_datagrams"`
	CompressionBytesSaved uint64  `json:"compression_bytes_saved"`
	WriteErrors           uint64  `json:"write_errors"`
	PayloadMbps           float64 `json:"payload_mbps"`
	IPv4UDPEstimateMbps   float64 `json:"ipv4_udp_estimate_mbps"`
	SavedMbps             float64 `json:"saved_mbps"`
}

type roomPeerBandwidthCounters struct {
	mu     sync.Mutex
	start  time.Time
	totals roomPeerBandwidthReport
}

// One bounded aggregation per incoming multicast, not one log per recipient.
func (counter *roomPeerBandwidthCounters) record(now time.Time, traffic roomPeerBandwidthReport) {
	if traffic.SourceDatagrams == 0 {
		return
	}
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.start.IsZero() {
		counter.start = now
	}
	counter.totals.SourceDatagrams += traffic.SourceDatagrams
	counter.totals.InputBytes += traffic.InputBytes
	counter.totals.Datagrams += traffic.Datagrams
	counter.totals.CompactedDatagrams += traffic.CompactedDatagrams
	counter.totals.PayloadBytes += traffic.PayloadBytes
	counter.totals.RouteBytesSaved += traffic.RouteBytesSaved
	counter.totals.CompressedDatagrams += traffic.CompressedDatagrams
	counter.totals.CompressionBytesSaved += traffic.CompressionBytesSaved
	counter.totals.WriteErrors += traffic.WriteErrors
}

func (counter *roomPeerBandwidthCounters) take(now time.Time) (roomPeerBandwidthReport, bool) {
	counter.mu.Lock()
	defer counter.mu.Unlock()
	if counter.start.IsZero() || now.Sub(counter.start) < 10*time.Second {
		return roomPeerBandwidthReport{}, false
	}
	report := counter.totals
	report.WindowMS = now.Sub(counter.start).Milliseconds()
	seconds := now.Sub(counter.start).Seconds()
	report.PayloadMbps = float64(report.PayloadBytes) * 8 / seconds / 1e6
	report.IPv4UDPEstimateMbps = float64(report.PayloadBytes+28*report.Datagrams) * 8 / seconds / 1e6
	report.SavedMbps = float64(report.RouteBytesSaved) * 8 / seconds / 1e6
	counter.start = now
	counter.totals = roomPeerBandwidthReport{}
	return report, report.SourceDatagrams != 0
}

func (server *Server) flushRoomPeerBandwidth(now time.Time) {
	server.flushRoomPeerCompressionControl(now)
	if report, ready := server.roomPeerBandwidth.take(now); ready {
		server.log(logEvent{Level: "info", Event: "room_peer_udp_bandwidth_summary",
			AggregateScope: "server", Network: "udp", RoomPeerBandwidth: &report})
	}
	if report, ready := server.transportTraffic.take(now); ready {
		server.log(logEvent{Level: "info", Event: "transport_traffic_summary",
			AggregateScope: "server_covered_payload_paths", TransportTraffic: &report})
	}
}
