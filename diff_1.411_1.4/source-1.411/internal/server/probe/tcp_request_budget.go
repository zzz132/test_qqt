package probe

// Per-connection TCP request budget. High-frequency gameplay input, ordinary
// business commands and the ticket-authenticated spectator image channel are
// charged separately so that a large image frame or a 256 FPS input batch never
// consumes the budget meant for stateful commands, and vice versa.
// A claimed account number (session.authProofUIN, a UIN in an envelope, or the
// QSV1 magic) never widens a budget. Only a completed challenge proof, a live
// game login or a validated screen ticket retires the unauthenticated slot.

import (
	"encoding/binary"
	"time"

	"qqtang/internal/protocol/game"
)

const (
	// Denied frames are dropped; a connection is closed only after a
	// continuous stream of denials, so a single transient burst cannot kick a
	// player. One accepted frame resets the counter.
	tcpBudgetCloseAfterDenials = 256
	tcpScreenMagicOffset       = 4
	tcpScreenMagic             = "QSV1"
	tcpScreenTicketMinimum     = 73
	tcpScreenTicketStart       = 9
	tcpScreenTicketEnd         = 73
)

type tcpFrameClass int

const (
	tcpFrameInput tcpFrameClass = iota
	tcpFrameBusiness
	tcpFrameScreen
)

type tcpIngressBudget struct {
	configured  bool
	messages    tokenBucket
	bytes       tokenBucket
	business    tokenBucket
	screen      tokenBucket
	screenBytes tokenBucket
	denials     int
}

func (budget *tcpIngressBudget) configure(settings requestGuardSettings) {
	budget.messages.configure(settings.tcpRequestsRate, settings.tcpRequestsBurst)
	budget.bytes.configure(settings.tcpBytesRate, settings.tcpBytesBurst)
	budget.business.configure(settings.tcpBusinessRate, settings.tcpBusinessBurst)
	budget.screen.configure(settings.tcpScreenRate, settings.tcpScreenBurst)
	budget.screenBytes.configure(settings.tcpScreenBytesRate, settings.tcpScreenBytesBurst)
	budget.configured = true
}

// spectatorScreenTicketValid reports whether a QSV1 frame carries a live
// capability: the ticket must exist, come from the grant owner's host, have
// been refreshed inside the heartbeat window, and the owner must still be a
// live session with matching room/game state. Ticket presence alone is never
// authentication. The caller still performs the authoritative validation in
// spectatorScreenReply; this only selects the frame budget.
func (server *Server) spectatorScreenTicketValid(remote string, data []byte) bool {
	if len(data) < tcpScreenTicketMinimum || len(data) > tcpScreenTicketMinimum+screenMaxJPEG ||
		int(binary.BigEndian.Uint32(data)) != len(data) {
		return false
	}
	now := time.Now()
	server.screenMu.Lock()
	grant := server.screenGrants[string(data[tcpScreenTicketStart:tcpScreenTicketEnd])]
	valid := grant != nil && grant.owner != nil &&
		remoteHost(remote) == remoteHost(grant.owner.remoteAddress) &&
		now.Sub(grant.lastSeen) <= 20*time.Second &&
		server.screenGrantFailure(grant) == ""
	server.screenMu.Unlock()
	return valid
}

// primaryAuthenticated reports whether this session is a real logged-in game
// connection. It is the only basis for the native input lane: the compact
// RoomFast envelope is a public discriminator that an anonymous socket can
// copy byte-for-byte, so the shape alone must never buy the higher budget.
//
// Both identities are read atomically on purpose. admitTCPIngressFrame runs
// outside session.mu, while continuation promotion/cleanup writes UIN under
// continuation.mu; reading the plain UIN field here would be a data race.
// boundUIN is set for auxiliary/continuation sockets too, so liveUIN must still
// equal it: only a claimed primary login has both.
func primaryAuthenticated(session *connectionSession) bool {
	if session == nil {
		return false
	}
	bound := session.boundUIN.Load()
	return bound != 0 && session.liveUIN.Load() == bound
}

func tcpFrameClassOf(session *connectionSession, data []byte) tcpFrameClass {
	if len(data) >= tcpScreenMagicOffset+len(tcpScreenMagic) &&
		string(data[tcpScreenMagicOffset:tcpScreenMagicOffset+len(tcpScreenMagic)]) == tcpScreenMagic {
		return tcpFrameScreen
	}
	// Anonymous, auxiliary and not-yet-claimed sockets stay on the business
	// budget even when they present a well-formed RoomFast envelope.
	if primaryAuthenticated(session) && game.LooksLikeRoomFastPacket(data) {
		return tcpFrameInput
	}
	return tcpFrameBusiness
}

// admitTCPIngressFrame charges the connection budget before capture, decoding
// or any database work. The caller drops the frame when it returns false and
// closes the connection only when closeConnection is set.
func (server *Server) admitTCPIngressFrame(session *connectionSession, remote string, data []byte) (allowed bool, closeConnection bool) {
	if session == nil {
		return true, false
	}
	guard := server.requestGuard()
	budget := &session.ingress
	if !budget.configured {
		budget.configure(guard.settings)
	}
	now := time.Now()
	class := tcpFrameClassOf(session, data)
	if class == tcpFrameScreen {
		if server.spectatorScreenTicketValid(remote, data) {
			// A validated ticket is a proven capability tied to a live,
			// authenticated owner on the same host. Retire the handshake slot
			// so a legitimate spectator socket is not counted as unauthenticated.
			server.noteSessionAuthenticated(session)
		} else {
			// The magic alone proves nothing. Charge it like any other
			// unauthenticated command; the handler will close on failure.
			class = tcpFrameBusiness
		}
	}
	deny := func(counter int, detail string) (bool, bool) {
		budget.denials++
		server.logRequestLimitRejection(counter, detail)
		return false, budget.denials >= tcpBudgetCloseAfterDenials
	}
	switch class {
	case tcpFrameScreen:
		if !budget.screen.allow(now, 1) {
			return deny(requestLimitClassTCPScreen, "spectator_frame_rate")
		}
		if !budget.screenBytes.allow(now, float64(len(data))) {
			return deny(requestLimitClassTCPScreen, "spectator_frame_bytes")
		}
	default:
		if !budget.messages.allow(now, 1) {
			return deny(requestLimitClassTCPFrames, "connection_request_rate")
		}
		if !budget.bytes.allow(now, float64(len(data))) {
			return deny(requestLimitClassTCPBytes, "connection_byte_rate")
		}
		if class == tcpFrameBusiness && !budget.business.allow(now, 1) {
			return deny(requestLimitClassTCPBusiness, "business_request_rate")
		}
	}
	budget.denials = 0
	return true, false
}
