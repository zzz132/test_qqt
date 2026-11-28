package probe

import (
	"fmt"
	"sync"
	"time"
)

type qqt4TCPDiagnosticKind uint8

const (
	qqt4TCPOpenDiagnostic qqt4TCPDiagnosticKind = iota
	qqt4TCPCloseDiagnostic
	qqt4TCPIPBanDiagnostic
	qqt4TCPDeadlineDiagnostic
	qqt4TCPFrameDiagnostic
	qqt4TCPFrameTimeoutDiagnostic
	qqt4TCPIdleDiagnostic
	qqt4TCPReadDiagnostic
	qqt4TCPDiagnosticKindCount
)

// These transport diagnostics are not account audits or cheating verdicts.
// Fixed counters cannot grow with attacker-selected addresses or connection IDs.
type qqt4TCPIngressDiagnostics struct {
	mu    sync.Mutex
	total [qqt4TCPDiagnosticKindCount]uint64
	last  [qqt4TCPDiagnosticKindCount]time.Time
}

func (state *qqt4TCPIngressDiagnostics) take(kind qqt4TCPDiagnosticKind, now time.Time) (uint64, bool, bool) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.total[kind] != ^uint64(0) {
		state.total[kind]++
	}
	first := state.last[kind].IsZero()
	if !first && now.Sub(state.last[kind]) < 10*time.Second {
		return state.total[kind], false, false
	}
	state.last[kind] = now
	return state.total[kind], first, true
}

func qqt4TCPHasIdentifiedSession(session *connectionSession) bool {
	return session != nil && (session.liveUIN.Load() != 0 || session.authProofUIN.Load() != 0 || session.authNavigationUIN.Load() != 0)
}

func (server *Server) logQQT4TCPIngressEvent(kind qqt4TCPDiagnosticKind, identified bool, sample logEvent) {
	if identified {
		server.log(sample) // Preserve detailed diagnostics for identified sessions.
		return
	}
	total, first, emit := server.tcpIngress.diagnostics.take(kind, time.Now())
	if !emit {
		return
	}
	if !first {
		scope := "all_unidentified_tcp_connections"
		if kind == qqt4TCPOpenDiagnostic {
			scope = "all_new_tcp_connections"
		}
		// A cumulative global total must not inherit a sample's account, address,
		// listener or connection ID. Consumers use deltas, never sum these totals.
		sample = logEvent{Level: sample.Level, Event: sample.Event + "_summary", Network: "tcp",
			Result: fmt.Sprintf("records_total_%d", total), AggregateScope: scope}
	}
	server.log(sample)
}
