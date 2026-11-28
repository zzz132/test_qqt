package probe

import (
	"crypto/rand"
	"fmt"
	"time"
)

const memoryMonitorHealthLimit uint64 = 128
const memoryMonitorHealthInterval = 30 * time.Second

// This state belongs to the trusted password grant, never to a socket, READY,
// producer or game. Only grantSecureAccountAuth creates a fresh production
// adventureLoginSecurity. All accesses require memoryMonitorMu.
type memoryMonitorLoginState struct {
	lifetime        [16]byte
	healthLastWrite time.Time
	healthOrdinal   uint64
	healthReceipts  map[string]memoryMonitorHealthReceipt
	changeLastWrite map[string]time.Time
}

type memoryMonitorHealthReceipt struct {
	scopeSHA256, fingerprint, connectionID, eventID string
	ordinal                                      uint64
}

// Lock order: session.mu -> grant.memoryMonitorMu -> brief existing registry /
// world/replay checks. No authMu caller acquires memoryMonitorMu. In particular
// authentication, revocation and ordinary room operations never wait for the
// database while holding authMu. The database timeout only serializes this
// grant's monitor writes. It does not serialize other users' monitors.
func (security *adventureLoginSecurity) lockMemoryMonitorLogin() (*memoryMonitorLoginState, error) {
	if security == nil {
		return nil, fmt.Errorf("missing trusted monitor login")
	}
	security.memoryMonitorMu.Lock()
	state := &security.memoryMonitor
	if state.lifetime == ([16]byte{}) {
		var lifetime [16]byte
		if _, err := rand.Read(lifetime[:]); err != nil {
			security.memoryMonitorMu.Unlock()
			return nil, err
		}
		if lifetime == ([16]byte{}) {
			security.memoryMonitorMu.Unlock()
			return nil, fmt.Errorf("empty monitor login lifetime")
		}
		state.lifetime = lifetime
		state.healthReceipts = make(map[string]memoryMonitorHealthReceipt, 2)
		state.changeLastWrite = make(map[string]time.Time, 2)
	}
	return state, nil
}

func memoryMonitorKnownProtocol(protocol string) bool {
	return protocol == "memorywindow/v1" || protocol == "memorywindow/v2"
}

// A retry of the current health state is not a new row. Across a new socket it
// must first satisfy the login-wide interval, preserving the original Root
// counterexample's no-ACK/seq0 contract. Once admitted it revalidates the stored
// proof with the original ordinal instead of manufacturing another event.
func (state *memoryMonitorLoginState) planHealth(protocol, scopeSHA256, fingerprint, connectionID string, now time.Time) (uint64, bool, string) {
	if !memoryMonitorKnownProtocol(protocol) {
		return 0, false, "health_protocol_unknown"
	}
	prior, found := state.healthReceipts[protocol]
	reuse := found && prior.scopeSHA256 == scopeSHA256 && prior.fingerprint == fingerprint
	if reuse && prior.connectionID == connectionID {
		return prior.ordinal, true, ""
	}
	if !state.healthLastWrite.IsZero() && now.Sub(state.healthLastWrite) < memoryMonitorHealthInterval {
		return 0, false, "health_rate_limited"
	}
	if reuse {
		return prior.ordinal, true, ""
	}
	if state.healthOrdinal >= memoryMonitorHealthLimit {
		return 0, false, "health_exhausted"
	}
	return state.healthOrdinal + 1, false, ""
}

// Call only after a successful durable receipt. A successful DB commit counts
// even if the final authority check suppresses its ACK; a failed transaction
// never reaches this method. A retry cannot extend the successful-write clock.
func (state *memoryMonitorLoginState) commitHealth(protocol, scopeSHA256, fingerprint, connectionID, eventID string, ordinal uint64, reuse bool, now time.Time) {
	if !reuse {
		state.healthOrdinal = ordinal
		state.healthLastWrite = now
	}
	state.healthReceipts[protocol] = memoryMonitorHealthReceipt{
		scopeSHA256: scopeSHA256, fingerprint: fingerprint, connectionID: connectionID,
		eventID: eventID, ordinal: ordinal,
	}
}

func (state *memoryMonitorLoginState) clearHealth(protocol string) {
	delete(state.healthReceipts, protocol) // Recovery never resets ordinal/time.
}

// The caller holds session.mu. This repeats the actual ownership, membership,
// lobby/room/game/stage and current-grant checks rather than treating a prior
// MAC or READY as a lease over future world state. Call before persistence,
// from its BeforeCommit hook, and after commit before publishing any ACK.
func (server *Server) memoryMonitorScopeCurrent(session *connectionSession, scope integrity15Scope) bool {
	if session == nil || session.spectatingRoomID.Load() != 0 ||
		session.transportClosed.Load() || session.moderationKicked.Load() {
		return false
	}
	current, valid := server.currentIntegrity15ScopeWithGrantCheck(session, true)
	return valid && current == scope
}
