package probe

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

const (
	qqt1QURReceived = iota
	qqt1QURDecodeReject
	qqt1QUROwnerMissing
	qqt1QUROwnerAmbiguous
	qqt1QURSecurityChanged
	qqt1QURReplayReject
	qqt1QURChallengeSent
	qqt1QURConfirmCommitted
	qqt1QURAckSent
	qqt1QURSendFailed
	qqt1QURCounterCount
)

var qqt1QURCounterNames = [...]string{
	"received", "decode_reject", "owner_missing", "owner_ambiguous", "security_changed",
	"replay_reject", "challenge_sent", "confirm_committed", "ack_sent", "send_failed",
}

// Fixed process-wide storage: no per-account allocation and no packet logging.
type qqt1UDPRecoveryDiagnostics struct {
	counts    [qqt1QURCounterCount]atomic.Uint64
	lastFlush atomic.Int64
}

func (server *Server) recordQQT1QUROwnerReject(err error) {
	kind := qqt1QUROwnerMissing
	// Diagnostic classification only; the existing owner decision is unchanged.
	if err.Error() == "UDP recovery has ambiguous live ownership" {
		kind = qqt1QUROwnerAmbiguous
	}
	server.qqt1UDPRecovery.counts[kind].Add(1)
}

func (server *Server) flushQQT1UDPRecovery(now time.Time) {
	d := &server.qqt1UDPRecovery
	previous := d.lastFlush.Load()
	if previous != 0 && now.UnixNano()-previous < int64(10*time.Second) {
		return
	}
	if !d.lastFlush.CompareAndSwap(previous, now.UnixNano()) {
		return
	}
	var result strings.Builder
	for kind, name := range qqt1QURCounterNames {
		if kind != 0 {
			result.WriteByte(' ')
		}
		fmt.Fprintf(&result, "%s_%d", name, d.counts[kind].Swap(0))
	}
	// Emit zero windows too: native UDP without QUR is the incident we need to
	// distinguish. Existing UDP health polling drives this, never a new timer.
	server.log(logEvent{Level: "info", Event: "qqt1_udp_recovery_summary", Network: "udp",
		AggregateScope: "all_listeners_all_senders_since_previous_flush", Result: result.String()})
}
