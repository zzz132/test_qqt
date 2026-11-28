package probe

import (
	"crypto/rand"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const (
	roomPeerCompressionLease    = 30 * time.Second
	roomPeerCompressionPending  = 8 * time.Second
	roomPeerCompressionCapacity = 4096
	// Authenticated small packets generally cannot repay the 34-byte envelope.
	// Avoid decrypting/compressing high-frequency ACK and single-event packets.
	roomPeerCompressionMinimum = 160
)

type roomPeerCompressionCapability struct {
	owner    *connectionSession
	security *adventureLoginSecurity
	endpoint roomPeerUDPEndpoint
	roomID   uint16
	control  game.RelayCompressionControl
	sealer   *game.RelayCompressionSealer
	touched  time.Time
}

type roomPeerCompressionChallenge struct {
	capability roomPeerCompressionCapability
	challenge  [16]byte
}

type roomPeerCompressionHelloBudget struct {
	identity [16]byte
	start    time.Time
	count    uint8
}

type roomPeerCompressionRegistry struct {
	mu                                    sync.Mutex
	caps                                  map[uint32]*roomPeerCompressionCapability
	pending                               map[uint32]*roomPeerCompressionChallenge
	helloBudget                           map[uint32]roomPeerCompressionHelloBudget
	count                                 atomic.Int32
	controlInput, controlOutput           uint64
	controlInputBytes, controlOutputBytes uint64
	controlWriteErrors                    uint64
	window                                time.Time
	pruned                                time.Time
}

func (registry *roomPeerCompressionRegistry) pruneLocked(now time.Time) {
	if !registry.pruned.IsZero() && now.Sub(registry.pruned) < time.Second {
		return
	}
	registry.pruned = now
	for uin, cap := range registry.caps {
		if now.Sub(cap.touched) >= roomPeerCompressionLease || cap.owner.transportClosed.Load() || cap.owner.moderationKicked.Load() || cap.owner.adventureSecurity.Load() != cap.security {
			delete(registry.caps, uin)
		}
	}
	for uin, pending := range registry.pending {
		cap := &pending.capability
		if now.Sub(cap.touched) >= roomPeerCompressionPending || cap.owner.transportClosed.Load() || cap.owner.moderationKicked.Load() || cap.owner.adventureSecurity.Load() != cap.security {
			delete(registry.pending, uin)
		}
	}
	for uin, budget := range registry.helloBudget {
		if now.Sub(budget.start) >= time.Second {
			delete(registry.helloBudget, uin)
		}
	}
	registry.count.Store(int32(len(registry.caps)))
}

// This independent per-login window survives capability/socket revocation.
// Changing nonces must not bypass the challenge CPU/response bound. A small
// burst permits ordinary reconnects; excess controls only fall back to raw.
func (registry *roomPeerCompressionRegistry) allowHelloLocked(p game.RelayCompressionControl, now time.Time) bool {
	budget, found := registry.helloBudget[p.UIN]
	if !found && len(registry.helloBudget) >= roomPeerCompressionCapacity {
		return false
	}
	if !found || budget.identity != p.Identity || now.Sub(budget.start) >= time.Second {
		budget = roomPeerCompressionHelloBudget{identity: p.Identity, start: now}
	}
	if budget.count >= 4 {
		return false
	}
	budget.count++
	if registry.helloBudget == nil {
		registry.helloBudget = make(map[uint32]roomPeerCompressionHelloBudget)
	}
	registry.helloBudget[p.UIN] = budget
	return true
}

// TCP logout holds owner.mu before waiting for the per-sender UDP mutex. Never
// block on that mutex in reverse order from an independent UDP worker. A busy
// actor simply keeps raw relay / retries the optional capability later.
func compressionStage(owner *connectionSession) uint32 {
	if owner == nil || !owner.mu.TryLock() {
		return 0
	}
	defer owner.mu.Unlock()
	return owner.gameplayGameID()
}

func sameCompressionEndpoint(a, b roomPeerUDPEndpoint) bool {
	return a.Session == b.Session && a.PlayerID == b.PlayerID && a.Connection == b.Connection &&
		a.Address != nil && b.Address != nil && a.Address.IP.Equal(b.Address.IP) && a.Address.Port == b.Address.Port
}

// The recovery handshake establishes the endpoint; this exchange only adds an
// encoding capability. It cannot move an endpoint or replace a room identity.
func (server *Server) handleRoomPeerCompression(connection *net.UDPConn, remote *net.UDPAddr, data []byte) {
	registry := &server.roomPeerCompression
	registry.recordControl(len(data), 0, false)
	if server.config.DisableRoomPeerCompression || connection == nil || remote == nil {
		return
	}
	p, err := game.DecodeRelayCompressionControl(data)
	if err != nil || (p.Kind != game.RelayCompressionHello && p.Kind != game.RelayCompressionConfirm) {
		return
	}
	// Unlike registration/recovery, this extension may only use an already
	// confirmed endpoint. Reject strangers in O(1), before the legacy fallback
	// resolver could scan the entire live-session list for an unknown account.
	server.roomPeerUDPMu.Lock()
	registered, exists := server.roomPeerUDPPresence[p.UIN]
	server.roomPeerUDPMu.Unlock()
	if !exists || registered.Session == nil || registered.PlayerID != p.PlayerID || registered.Connection != connection ||
		registered.Address == nil || !registered.Address.IP.Equal(remote.IP) || registered.Address.Port != remote.Port ||
		registered.Session.transportClosed.Load() || registered.Session.moderationKicked.Load() ||
		registered.Session.liveUIN.Load() != p.UIN || registered.Session.routingPlayerID() != p.PlayerID || remoteHost(registered.Session.remoteAddress) != remote.IP.String() {
		return
	}
	header := game.LegacyUDPControlHeader{UIN: p.UIN, PlayerID: p.PlayerID}
	sender, err := server.validateLegacyUDPSender(header, remote)
	if err != nil {
		return
	}
	mutex := server.roomPeerUDPSenderMutex(p.UIN)
	mutex.Lock()
	defer mutex.Unlock()
	sender, err = server.validateLegacyUDPSender(header, remote)
	if err != nil || sender.transportClosed.Load() || sender.moderationKicked.Load() {
		return
	}
	security := sender.adventureSecurity.Load()
	if security == nil || security.replay == nil || security.identity != p.Identity {
		return
	}
	p, err = security.replay.OpenRelayCompressionControl(data)
	if err != nil {
		return
	}
	roomID := uint16(sender.liveRoomID.Load())
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 ||
		!snapshotHasRoomPeer(snapshot, p.PlayerID) || compressionStage(sender) != p.GameID {
		return
	}
	server.roomPeerUDPMu.Lock()
	endpoint, found := server.roomPeerUDPPresence[p.UIN]
	server.roomPeerUDPMu.Unlock()
	if !found || endpoint.Session != sender || endpoint.PlayerID != p.PlayerID || endpoint.Connection != connection ||
		endpoint.Address == nil || !endpoint.Address.IP.Equal(remote.IP) || endpoint.Address.Port != remote.Port {
		return
	}
	now := time.Now()
	registry.mu.Lock()
	// A HELLO only offers a decoder. A fresh challenge returned by the currently
	// owning socket is required before any compressed data may be sent.
	registry.pruneLocked(now)
	cap := registry.caps[p.UIN]
	if sender.liveUIN.Load() != p.UIN || sender.liveRoomID.Load() != uint32(roomID) || sender.routingPlayerID() != p.PlayerID ||
		sender.adventureSecurity.Load() != security || sender.transportClosed.Load() || sender.moderationKicked.Load() || compressionStage(sender) != p.GameID {
		registry.mu.Unlock()
		return
	}
	if p.Kind == game.RelayCompressionConfirm {
		pending := registry.pending[p.UIN]
		if pending == nil {
			registry.mu.Unlock()
			return
		}
		candidate := &pending.capability
		expected := candidate.control
		expected.Kind, expected.Nonce = game.RelayCompressionConfirm, pending.challenge
		if p != expected || candidate.owner != sender || candidate.security != security || candidate.roomID != roomID ||
			!sameCompressionEndpoint(candidate.endpoint, endpoint) || now.Sub(candidate.touched) >= roomPeerCompressionPending ||
			(cap == nil && len(registry.caps) >= roomPeerCompressionCapacity) {
			registry.mu.Unlock()
			return
		}
		if registry.caps == nil {
			registry.caps = make(map[uint32]*roomPeerCompressionCapability)
		}
		// Lease time is challenge issuance, never confirmation arrival. A delayed
		// CONFIRM cannot extend the server beyond the client's 30-second drain.
		registry.caps[p.UIN] = candidate
		delete(registry.pending, p.UIN) // duplicate CONFIRMs cannot renew the lease
		registry.count.Store(int32(len(registry.caps)))
		registry.mu.Unlock()
		return
	}
	pending := registry.pending[p.UIN]
	if (cap != nil && cap.control.Nonce == p.Nonce && now.Sub(cap.touched) < time.Second) ||
		(pending != nil && pending.capability.control.Nonce == p.Nonce && now.Sub(pending.capability.touched) < time.Second) {
		registry.mu.Unlock()
		return
	}
	// Counter admission precedes AES setup/random challenge creation. Consume a
	// valid but limited offer without enabling it; retries use a larger counter.
	if !security.replay.AcceptRelayCompressionControl(p) {
		registry.mu.Unlock()
		return
	}
	delete(registry.pending, p.UIN)
	if cap != nil && (cap.control.Nonce != p.Nonce || cap.control.GameID != p.GameID || !sameCompressionEndpoint(cap.endpoint, endpoint)) {
		delete(registry.caps, p.UIN)
	}
	registry.count.Store(int32(len(registry.caps)))
	// A full table may refuse an offer, but must not preserve the old decoder
	// after its owner authenticated a changed context. Raw remains available.
	if len(registry.pending) >= roomPeerCompressionCapacity ||
		(registry.caps[p.UIN] == nil && len(registry.caps) >= roomPeerCompressionCapacity) {
		registry.mu.Unlock()
		return
	}
	if !registry.allowHelloLocked(p, now) {
		registry.mu.Unlock()
		return
	}
	var sealer *game.RelayCompressionSealer
	if cap != nil && cap.owner == sender && cap.security == security && cap.roomID == roomID &&
		sameCompressionEndpoint(cap.endpoint, endpoint) && cap.control.GameID == p.GameID && cap.control.Nonce == p.Nonce {
		sealer = cap.sealer
	} else {
		sealer, err = security.replay.NewRelayCompressionSealer(p)
	}
	var challenge [16]byte
	if err == nil {
		_, err = rand.Read(challenge[:])
	}
	if err != nil || challenge == ([16]byte{}) {
		registry.count.Store(int32(len(registry.caps)))
		registry.mu.Unlock()
		return
	}
	if registry.pending == nil {
		registry.pending = make(map[uint32]*roomPeerCompressionChallenge)
	}
	registry.pending[p.UIN] = &roomPeerCompressionChallenge{capability: roomPeerCompressionCapability{owner: sender, security: security, endpoint: endpoint, roomID: roomID, control: p, sealer: sealer, touched: now}, challenge: challenge}
	registry.count.Store(int32(len(registry.caps)))
	registry.mu.Unlock()
	// ACK nonce is the server's random challenge. Its counter binds it to the
	// client's exact most recent HELLO, whose own nonce remains the data context.
	p.Nonce = challenge
	ack, err := security.replay.SealRelayCompressionAck(p)
	if err != nil {
		return
	}
	n, err := connection.WriteToUDP(ack, remote)
	registry.recordControl(0, n, err != nil || n != len(ack))
}

func (server *Server) revokeRoomPeerCompression(uin uint32) {
	registry := &server.roomPeerCompression
	registry.mu.Lock()
	delete(registry.caps, uin)
	delete(registry.pending, uin)
	registry.count.Store(int32(len(registry.caps)))
	registry.mu.Unlock()
}

// Called only by the ordinary UDP relay worker, never while a TCP actor holds
// target.Session.mu. Absent capability and small packets stay on the cheap path.
func (server *Server) compressRoomPeerPayload(target roomPeerUDPEndpoint, roomID uint16, raw []byte, now time.Time) ([]byte, bool) {
	return server.compressRoomPeerPayloadPrepared(target, roomID, raw, now, nil)
}

// Lives on the stack of a single immediate multicast. Never stores capabilities,
// login keys or sealers, and is discarded before the next source datagram.
type qqt1RelayEncodeBatch struct {
	prepared  *game.PreparedRelayCodec
	attempted bool
}

func (batch *qqt1RelayEncodeBatch) encode(raw []byte) ([]byte, bool) {
	if !batch.attempted {
		batch.prepared, _ = game.PrepareRelayCodec(raw)
		batch.attempted = true
	}
	if encoded, matched := batch.prepared.Encode(raw); matched {
		return encoded, encoded != nil
	}
	// Compaction normally changes headers only, but a different or malformed
	// body must never reuse another recipient's encoding or plaintext index.
	return game.EncodeRelayCodec(raw)
}

func (server *Server) compressRoomPeerPayloadPrepared(target roomPeerUDPEndpoint, roomID uint16, raw []byte, now time.Time, batch *qqt1RelayEncodeBatch) ([]byte, bool) {
	registry := &server.roomPeerCompression
	if server.config.DisableRoomPeerCompression || registry.count.Load() == 0 || len(raw) < roomPeerCompressionMinimum || len(raw) > 1024 || target.Session == nil {
		return raw, false
	}
	uin := target.Session.liveUIN.Load()
	registry.mu.Lock()
	cap := registry.caps[uin]
	registry.mu.Unlock()
	if cap == nil || now.Sub(cap.touched) >= roomPeerCompressionLease || cap.roomID != roomID || !sameCompressionEndpoint(cap.endpoint, target) {
		return raw, false
	}
	owner := cap.owner
	if owner != target.Session || owner.liveUIN.Load() != cap.control.UIN || owner.liveRoomID.Load() != uint32(roomID) ||
		owner.routingPlayerID() != cap.control.PlayerID || owner.adventureSecurity.Load() != cap.security || owner.transportClosed.Load() ||
		owner.moderationKicked.Load() || compressionStage(owner) != cap.control.GameID {
		return raw, false
	}
	server.roomPeerUDPMu.Lock()
	current, found := server.roomPeerUDPPresence[uin]
	server.roomPeerUDPMu.Unlock()
	if !found || !sameCompressionEndpoint(current, target) {
		return raw, false
	}
	var encoded []byte
	var ok bool
	if batch == nil {
		encoded, ok = game.EncodeRelayCodec(raw)
	} else {
		encoded, ok = batch.encode(raw)
	}
	if !ok || len(encoded)+game.RelayCompressionOverhead >= len(raw) {
		return raw, false
	}
	sealed, selected, err := cap.sealer.Seal(encoded, len(raw))
	if err != nil || !selected {
		return raw, false
	}
	return sealed, true
}

func (registry *roomPeerCompressionRegistry) recordControl(input, output int, failed bool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.window.IsZero() {
		registry.window = time.Now()
	}
	if input > 0 {
		registry.controlInput++
		registry.controlInputBytes += uint64(input)
	}
	if output > 0 {
		registry.controlOutput++
		registry.controlOutputBytes += uint64(output)
	}
	if failed {
		registry.controlWriteErrors++
	}
}

func (server *Server) flushRoomPeerCompressionControl(now time.Time) {
	registry := &server.roomPeerCompression
	registry.mu.Lock()
	registry.pruneLocked(now)
	if registry.window.IsZero() || now.Sub(registry.window) < 10*time.Second {
		registry.mu.Unlock()
		return
	}
	input, output, inputBytes, outputBytes, failures := registry.controlInput, registry.controlOutput, registry.controlInputBytes, registry.controlOutputBytes, registry.controlWriteErrors
	window := now.Sub(registry.window).Milliseconds()
	registry.window = now
	registry.controlInput, registry.controlOutput, registry.controlInputBytes, registry.controlOutputBytes, registry.controlWriteErrors = 0, 0, 0, 0, 0
	registry.mu.Unlock()
	if input == 0 && output == 0 {
		return
	}
	server.log(logEvent{Level: "info", Event: "room_peer_compression_control_summary", Network: "udp", AggregateScope: "server_compression_control_only",
		Result: fmt.Sprintf("window_ms_%d_input_packets_%d_bytes_%d_output_packets_%d_bytes_%d_write_errors_%d", window, input, inputBytes, output, outputBytes, failures)})
}
