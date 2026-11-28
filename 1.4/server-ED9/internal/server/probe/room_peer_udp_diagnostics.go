package probe

import (
	"fmt"
	"sync"
)

const (
	roomPeerUDPRejectUnauthorizedMulticast = iota
	roomPeerUDPRejectUnauthorizedHandshake
	roomPeerUDPRejectStaleMatch
	roomPeerUDPRejectOversizedDatagram
	roomPeerUDPRejectInputBudget
	roomPeerUDPRejectInvalidControl
	roomPeerUDPRejectInvalidCompactHandshake
	roomPeerUDPRejectUnauthorizedCompactHandshake
	roomPeerUDPRejectUnauthorizedPresence
	roomPeerUDPRejectKindCount
)

// Fixed buckets prevent unauthenticated datagrams from growing a map keyed by
// arbitrary IPs/UINs. Keep the first example, then count without packet disk I/O.
type roomPeerUDPRejectionDiagnostics struct {
	mu      sync.Mutex
	counts  [roomPeerUDPRejectKindCount]uint64
	samples [roomPeerUDPRejectKindCount]logEvent
}

func (server *Server) recordRoomPeerUDPRejection(kind int, sample logEvent) {
	diagnostics := &server.roomPeerRejections
	diagnostics.mu.Lock()
	diagnostics.counts[kind]++
	first := diagnostics.counts[kind] == 1
	if first {
		diagnostics.samples[kind] = sample
	}
	diagnostics.mu.Unlock()
	if first {
		server.log(sample)
	}
}

// Called by the UDP health loop every ten seconds, including idle read timeouts.
// Each kind emits at most one example and one summary in that window.
func (server *Server) flushRoomPeerUDPRejections() {
	diagnostics := &server.roomPeerRejections
	diagnostics.mu.Lock()
	counts, samples := diagnostics.counts, diagnostics.samples
	diagnostics.counts = [roomPeerUDPRejectKindCount]uint64{}
	diagnostics.samples = [roomPeerUDPRejectKindCount]logEvent{}
	diagnostics.mu.Unlock()
	for kind, count := range counts {
		if count <= 1 {
			continue // The single example already logged the whole window.
		}
		sample := samples[kind]
		sample.Event += "_summary"
		sample.AggregateScope = "all_senders_in_rejection_bucket"
		sample.Result = fmt.Sprintf("%s_packets_%d", sample.Result, count)
		sample.ErrorContext = "" // Preserve error details only in the first example.
		server.log(sample)
	}
}
