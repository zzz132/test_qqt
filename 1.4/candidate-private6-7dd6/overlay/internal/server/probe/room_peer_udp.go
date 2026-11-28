package probe

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"qqtang/internal/game/contests"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

// Mode-0 Type-3 candidates are refreshed every three seconds while QQTPPP is
// negotiating, so a short lease rejects stale NAT mappings. Mode-1 Type-1
// presence is different: the 5.2 client stops sending Type-1 after the server
// returns its observed endpoint. That registration therefore follows the
// authenticated TCP session lifetime and must not be expired by this timer.
const (
	roomPeerUDPMode0EndpointLifetime = 15 * time.Second
	roomPeerRelayDiagnosticInterval  = 10 * time.Second
)

type roomPeerUDPKey struct {
	RoomID    uint16
	UIN       uint32
	TargetUIN uint32 // Ordinary mode-0 has an independent socket for each peer.
}

type roomPeerUDPEndpoint struct {
	PlayerID     uint16
	PacketNumber uint32
	Address      *net.UDPAddr
	Connection   *net.UDPConn
	// UDP_RELAY_WATCH_BEGIN
	// Only the resolved local copy carries an anonymous diagnostic slot.
	// Zero means unknown; this does not enter the presence table or wire data.
	relayWatchActor uint8
	// UDP_RELAY_WATCH_END
	// Type-1 presence is authenticated against its owning TCP session once.
	// Keeping that owner avoids scanning every online socket per game datagram.
	Session          *connectionSession
	RecoverySecurity *adventureLoginSecurity // Set only by a completed signed UDP return-path exchange.
	TargetSession    *connectionSession      // Mode-0 counterpart; never inferred from a reused player number.
	TargetPlayerID   uint16
	TargetSecurity   *adventureLoginSecurity // Mode-0 signed proof is bound to both current logins.
	SenderRoomEpoch  uint64
	TargetRoomEpoch  uint64
	Local            string
	Listener         string
	LastUpdated      time.Time
}

type roomPeerRelayDiagnosticKey struct {
	RoomID         uint16
	SenderUIN      uint32
	TargetPlayerID uint16
}

type roomPeerRelayDiagnostic struct {
	WindowStart time.Time
	Packets     uint64
	Bytes       uint64
}

const roomPeerUDPRecentSequenceLimit = 256

var errRoomPeerNoCurrentTarget = errors.New("multicast contains no current room target with mode-1 presence")

// roomPeerUDPSequence keeps the sequence namespace visible to receivers alive
// across authenticated reconnects. NativePacket/OutputPacket are an anchor
// pair for the current connection generation. Their difference is the fixed
// rewrite offset until a server-generated packet occupies the next number.
type roomPeerUDPSequence struct {
	Generation        uint64
	GameID            uint32
	Active            bool
	OutputHighWater   uint32
	HasOutput         bool
	NativeInitialized bool
	NativePacket      uint32
	OutputPacket      uint32
	Recent            map[uint32]uint32
	RecentOrder       []uint32
}

type roomPeerUDPSequenceRewrite struct {
	PreviouslySeen bool
	Original       uint32
	Previous       uint32
	Normalized     uint32
	Generation     uint64
	Rebased        bool
	Detected       bool
}

// handleLegacyUDPControl handles QQTPPP's raw room-peer UDP control protocol.
// It is intentionally separate from the QQT message dispatcher and from
// NetCenter's independently recovered 10-byte relay envelope.
func (server *Server) handleLegacyUDPControl(connection *net.UDPConn, listenerName, connectionID, local string, remote *net.UDPAddr, data []byte) bool {
	if game.IsNPCIntent(data) {
		server.handleNPCIntent(connection, remote, data)
		return true
	}
	if game.IsUDPRendezvousRecovery(data) {
		server.handleUDPRendezvousRecovery(connection, listenerName, connectionID, local, remote, data)
		return true
	}
	if game.IsRelayCompressionControl(data) {
		server.handleRoomPeerCompression(connection, remote, data)
		return true
	}
	if game.IsRelayCompressedData(data) {
		return true // Compression is server-to-client only; never decode client uploads.
	}
	if game.IsPeerTransport(data) {
		server.handlePeerDirectProbe(connection, local, remote, data)
		return true
	}
	if game.IsUDPRecovery(data) {
		server.handleUDPRecovery(connection, listenerName, connectionID, local, remote, data)
		return true
	}
	if isLegacyUDPPeerHandshakeDatagram(data) {
		handshake, err := game.DecodeLegacyUDPPeerHandshake(data)
		if err != nil {
			server.chargeUDPInvalidSource(remote, time.Now())
			server.recordRoomPeerUDPRejection(roomPeerUDPRejectInvalidCompactHandshake, logEvent{
				Level: "warn", Event: "room_peer_udp_handshake_rejected", ConnectionID: connectionID,
				MessageLength: len(data), Result: "invalid_packet", ErrorContext: err.Error(),
				Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
			})
			return true
		}
		server.handleLegacyUDPPeerHandshake(connection, connectionID, local, remote, handshake, data)
		return true
	}
	if !isLegacyUDPControlDatagram(data) {
		return false
	}
	packet, err := game.DecodeLegacyUDPControlPacket(data)
	if err != nil {
		server.chargeUDPInvalidSource(remote, time.Now())
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectInvalidControl, logEvent{
			Level: "warn", Event: "legacy_udp_control_rejected", ConnectionID: connectionID,
			MessageLength: len(data), Result: "invalid_packet", ErrorContext: err.Error(),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return true
	}
	switch packet.Header.Type {
	case game.LegacyUDPPresenceType:
		server.handleLegacyUDPPresence(connection, listenerName, connectionID, local, remote, packet, data)
	case game.LegacyUDPMulticastType:
		server.handleLegacyUDPMulticast(connection, connectionID, local, remote, packet, data)
	case game.LegacyUDPRoomPeerType:
		server.handleLegacyUDPRoomPeer(connection, listenerName, connectionID, local, remote, packet, data)
	}
	return true
}

func isLegacyUDPPeerHandshakeDatagram(data []byte) bool {
	if len(data) != game.LegacyUDPPeerHandshakeSize || int(binary.BigEndian.Uint16(data[0:2])) != len(data) {
		return false
	}
	return data[2] == game.LegacyUDPPeerHandshakeRequest || data[2] == game.LegacyUDPPeerHandshakeResponse
}

// roomPeerMulticastDatagram is a cheap outer-frame classifier used only to
// keep high-FPS Type-2 traffic out of synchronous diagnostics. Authorization
// and target validation still happen in handleLegacyUDPMulticast; the encrypted
// gameplay body is not decoded merely for logging.
func roomPeerMulticastDatagram(data []byte) bool {
	return len(data) >= game.LegacyUDPControlHeaderSize &&
		int(binary.BigEndian.Uint16(data[0:2])) == len(data) &&
		game.LegacyUDPMessageType(binary.BigEndian.Uint16(data[13:15])) == game.LegacyUDPMulticastType
}

// handleLegacyUDPPeerHandshake is a relay fallback for the case where
// QQTPPP selected the rendezvous server as its peer candidate. A native direct
// exchange never reaches this function. The 15-byte frame has no target UIN,
// so its registered source socket selects the peer pair(s). Each destination
// must be that peer's reverse pair, not whichever socket it registered last.
func (server *Server) handleLegacyUDPPeerHandshake(connection *net.UDPConn, connectionID, local string, remote *net.UDPAddr, handshake game.LegacyUDPPeerHandshake, data []byte) {
	if server.handleCompetitiveAIVirtualPeerHandshake(connection, connectionID, local, remote, handshake, data) {
		return
	}
	roomID, targets, err := server.resolveLegacyUDPPeerHandshakeTargetsOnConnection(handshake, remote, connection)
	if err != nil {
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedCompactHandshake, logEvent{
			Level: "warn", Event: "room_peer_udp_handshake_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(handshake.UIN), MessageLength: len(data), Result: "unauthorized",
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	for _, target := range targets {
		if _, err = target.Connection.WriteToUDP(data, target.Address); err != nil {
			server.log(logEvent{
				Level: "error", Event: "room_peer_udp_handshake_write_failed", ConnectionID: connectionID,
				AccountID: fmt.Sprint(handshake.UIN), RoomID: fmt.Sprint(roomID), MessageLength: len(data),
				Result: fmt.Sprintf("target_player_%d", target.PlayerID), ErrorContext: err.Error(), Network: "udp",
				LocalAddress: target.Local, RemoteAddress: target.Address.String(),
			})
			continue
		}
		server.captureRecord(capture.NewRecord(time.Now(), connectionID, "server_to_client", "udp", target.Local, target.Address.String(), data))
		server.log(logEvent{
			Level: "info", Event: "room_peer_udp_handshake_routed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(handshake.UIN), RoomID: fmt.Sprint(roomID), MessageLength: len(data),
			Result: fmt.Sprintf("flags_0x%02x_target_player_%d", handshake.Flags, target.PlayerID), Network: "udp",
			LocalAddress: target.Local, RemoteAddress: target.Address.String(),
		})
	}
}

// handleCompetitiveAIVirtualPeerHandshake answers the native 0x20 direct-peer
// probe on behalf of every server-owned peer in the sender's active match. A
// normal client would return the same 0x21 frame itself; retaining this leg is
// what lets QQTPPP advance from candidate discovery to its non-zero 0x0086.
func (server *Server) handleCompetitiveAIVirtualPeerHandshake(connection *net.UDPConn, connectionID, local string, remote *net.UDPAddr, handshake game.LegacyUDPPeerHandshake, data []byte) bool {
	if connection == nil || remote == nil || handshake.Flags != game.LegacyUDPPeerHandshakeRequest {
		return false
	}
	remoteIP := remote.IP.String()
	server.liveMu.RLock()
	var sender *connectionSession
	for _, live := range server.liveSessions {
		if live == nil || live.moderationKicked.Load() {
			continue
		}
		if live.liveUIN.Load() == handshake.UIN && remoteHost(live.remoteAddress) == remoteIP {
			sender = live
			break
		}
	}
	server.liveMu.RUnlock()
	if sender == nil || sender.liveRoomID.Load() == 0 {
		return false
	}
	runtime := server.competitiveAIRuntimeForGame(sender.gameplayGameID())
	if runtime == nil || sender.liveRoomID.Load() != uint32(runtime.roomID) {
		return false
	}
	humanPlayerID := sender.routingPlayerID()
	runtime.mu.Lock()
	_, human := runtime.humanIDs[humanPlayerID]
	runtime.mu.Unlock()
	if !human {
		return false
	}

	// Keep the same authenticated mode-0 source requirement used by the real
	// relay path. The 15-byte frame has no target identity of its own.
	key := roomPeerUDPKey{RoomID: runtime.roomID, UIN: handshake.UIN}
	server.roomPeerUDPMu.Lock()
	registered, found := server.roomPeerUDPEndpoints[key]
	validSource := found && registered.PlayerID == humanPlayerID && registered.Address != nil &&
		registered.Address.IP.Equal(remote.IP) && registered.Address.Port == remote.Port
	server.roomPeerUDPMu.Unlock()
	if !validSource {
		return false
	}

	serverIP := net.ParseIP(server.config.NetworkSettings.ServerIP).To4()
	localAddress, ok := connection.LocalAddr().(*net.UDPAddr)
	if serverIP == nil || !ok || localAddress.Port <= 0 || localAddress.Port > 65535 {
		server.log(logEvent{Level: "error", Event: "competitive_ai_peer_handshake_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(handshake.UIN), RoomID: fmt.Sprint(runtime.roomID), MessageLength: len(data), ErrorContext: "authoritative UDP endpoint is unavailable", Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
		return true
	}
	var endpoint game.LegacyUDPEndpoint
	copy(endpoint.IPv4[:], serverIP)
	endpoint.Port = uint16(localAddress.Port)
	for _, projection := range runtime.roomProjections {
		response, err := (game.LegacyUDPPeerHandshake{Flags: game.LegacyUDPPeerHandshakeResponse, UIN: projection.UIN, Endpoint: endpoint}).Encode()
		if err == nil {
			_, err = connection.WriteToUDP(response, remote)
		}
		if err != nil {
			server.log(logEvent{Level: "error", Event: "competitive_ai_peer_handshake_failed", ConnectionID: connectionID, AccountID: fmt.Sprint(handshake.UIN), RoomID: fmt.Sprint(runtime.roomID), MessageLength: len(data), Result: fmt.Sprintf("virtual_player_%d", projection.PlayerID), ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
			continue
		}
		server.captureRecord(capture.NewRecord(time.Now(), connectionID, "server_to_client", "udp", local, remote.String(), response))
		server.log(logEvent{Level: "info", Event: "competitive_ai_peer_handshake_ready", ConnectionID: connectionID, AccountID: fmt.Sprint(handshake.UIN), RoomID: fmt.Sprint(runtime.roomID), MessageLength: len(response), Result: fmt.Sprintf("virtual_player_%d", projection.PlayerID), Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
	}
	return true
}

func (server *Server) resolveLegacyUDPPeerHandshakeTargets(handshake game.LegacyUDPPeerHandshake, remote *net.UDPAddr) (uint16, []roomPeerUDPEndpoint, error) {
	return server.resolveLegacyUDPPeerHandshakeTargetsOnConnection(handshake, remote, nil)
}

func (server *Server) resolveLegacyUDPPeerHandshakeTargetsOnConnection(handshake game.LegacyUDPPeerHandshake, remote *net.UDPAddr, connection *net.UDPConn) (uint16, []roomPeerUDPEndpoint, error) {
	if remote == nil {
		return 0, nil, fmt.Errorf("observed endpoint is absent")
	}
	now := time.Now()
	server.roomPeerUDPMu.Lock()
	server.pruneRoomPeerUDPEndpointsLocked(now)
	presence := server.roomPeerUDPPresence[handshake.UIN]
	type pairCandidate struct {
		key            roomPeerUDPKey
		source, target roomPeerUDPEndpoint
	}
	candidates := make([]pairCandidate, 0, game.LegacyUDPMaxTargets-1)
	for key, endpoint := range server.roomPeerUDPEndpoints {
		if key.UIN != handshake.UIN || key.TargetUIN == 0 || !roomPeerUDPEndpointAddressMatches(endpoint, remote) {
			continue
		}
		reverse := roomPeerUDPKey{RoomID: key.RoomID, UIN: key.TargetUIN, TargetUIN: key.UIN}
		if target, found := server.roomPeerUDPEndpoints[reverse]; found {
			candidates = append(candidates, pairCandidate{key: key, source: endpoint, target: target})
		}
	}
	server.roomPeerUDPMu.Unlock()
	var roomID uint16
	targets := make([]roomPeerUDPEndpoint, 0, game.LegacyUDPMaxTargets-1)
	for _, pair := range candidates {
		validation, err := server.resolveRoomPeerUDPParticipants(game.LegacyUDPControlPacket{
			Header:   game.LegacyUDPControlHeader{UIN: pair.key.UIN, PlayerID: pair.source.PlayerID},
			RoomPeer: &game.LegacyUDPRoomPeerPayload{TargetUIN: pair.key.TargetUIN, TargetPlayerID: pair.source.TargetPlayerID},
		})
		if err != nil || !roomPeerUDPPairMatchesParticipants(pair.key, pair.source, validation, now) {
			continue
		}
		if pair.source.RecoverySecurity != nil {
			if !roomPeerUDPPairProofMatches(pair.key, pair.source, validation, connection, remote, now) {
				continue
			}
		} else if !qqt1UDPSourceMatches(validation.Sender, presence, handshake.UIN, remote.IP) {
			continue
		}
		reverse := roomPeerUDPKey{RoomID: pair.key.RoomID, UIN: pair.key.TargetUIN, TargetUIN: pair.key.UIN}
		reverseValidation := roomPeerUDPValidation{RoomID: validation.RoomID, Sender: validation.Target, Target: validation.Sender}
		if !roomPeerUDPPairMatchesParticipants(reverse, pair.target, reverseValidation, now) {
			continue
		}
		roomID = validation.RoomID
		targets = append(targets, pair.target)
	}
	if len(targets) == 0 {
		return 0, nil, fmt.Errorf("sender UIN %d endpoint %s has no current mode-0 peer pair", handshake.UIN, remote)
	}
	return roomID, targets, nil
}

func isLegacyUDPControlDatagram(data []byte) bool {
	if len(data) < game.LegacyUDPControlHeaderSize || len(data) > game.LegacyUDPMaxDatagramSize {
		return false
	}
	if int(binary.BigEndian.Uint16(data[0:2])) != len(data) {
		return false
	}
	switch game.LegacyUDPMessageType(binary.BigEndian.Uint16(data[13:15])) {
	case game.LegacyUDPPresenceType, game.LegacyUDPMulticastType, game.LegacyUDPRoomPeerType:
		return true
	default:
		return false
	}
}

func (server *Server) handleLegacyUDPPresence(connection *net.UDPConn, listenerName, connectionID, local string, remote *net.UDPAddr, packet game.LegacyUDPControlPacket, data []byte) {
	server.touchAuthenticatedSession(remote.String(), packet.Header.UIN)
	sender, err := server.validateLegacyUDPSender(packet.Header, remote)
	if err != nil {
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedPresence, logEvent{
			Level: "info", Event: "legacy_udp_presence", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), MessageLength: len(data), Result: "lease_touched_unregistered",
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	// Reject unknown accounts before allocating a sender mutex, then resolve
	// again after waiting: authenticated TCP ownership may have changed.
	senderMutex := server.roomPeerUDPSenderMutex(packet.Header.UIN)
	senderMutex.Lock()
	defer senderMutex.Unlock()
	sender, err = server.validateLegacyUDPSender(packet.Header, remote)
	if err != nil {
		return
	}

	now := time.Now()
	if sender.liveUIN.Load() != packet.Header.UIN || sender.routingPlayerID() != packet.Header.PlayerID {
		return // The validated TCP owner left while this packet waited.
	}
	server.roomPeerUDPMu.Lock()
	if server.roomPeerUDPPresence == nil {
		server.roomPeerUDPPresence = make(map[uint32]roomPeerUDPEndpoint)
	}
	server.pruneRoomPeerUDPEndpointsLocked(now)
	previous, found := server.roomPeerUDPPresence[packet.Header.UIN]
	// Legacy Type-1 has no proof of socket ownership. It may refresh the same
	// binding, but a different binding requires the authenticated return path.
	if found && (previous.Session != sender || previous.PlayerID != packet.Header.PlayerID || previous.Connection != connection || previous.Address == nil || !previous.Address.IP.Equal(remote.IP) || previous.Address.Port != remote.Port) {
		server.roomPeerUDPMu.Unlock()
		return
	}
	if !found {
		server.beginRoomPeerUDPSequenceGenerationLocked(packet.Header.UIN, packet.Header.PacketNumber)
	}
	server.roomPeerUDPPresence[packet.Header.UIN] = roomPeerUDPEndpoint{
		PlayerID: packet.Header.PlayerID, PacketNumber: packet.Header.PacketNumber,
		Address: cloneUDPAddr(remote), Connection: connection, Session: sender,
		Local: local, Listener: listenerName, LastUpdated: now, RecoverySecurity: previous.RecoverySecurity,
	}
	server.roomPeerUDPMu.Unlock()
	// A repeated native registration can mean a new socket reusing the same
	// address. Raw relay resumes until that socket negotiates its own decoder.
	server.revokeRoomPeerCompression(packet.Header.UIN)
	server.log(logEvent{
		Level: "info", Event: "legacy_udp_presence", ConnectionID: connectionID,
		AccountID: fmt.Sprint(packet.Header.UIN), MessageLength: len(data), Result: "presence_registered",
		Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
	})
	server.replyLegacyUDPObservedEndpoint(connection, connectionID, local, remote, packet)
}

// replyLegacyUDPObservedEndpoint completes QQTPPP Type-1 rendezvous. The
// client advertises its local endpoint in the request; the server returns the
// source endpoint observed by this listener. QQTPPP accepts the response only
// from its configured server IPv4 and stores the returned IPv4 in the main
// interface field previously misidentified as a ready/result flag.
func (server *Server) replyLegacyUDPObservedEndpoint(connection *net.UDPConn, connectionID, local string, remote *net.UDPAddr, request game.LegacyUDPControlPacket) {
	observed, err := observedLegacyUDPEndpoint(remote)
	if err != nil {
		server.log(logEvent{
			Level: "warn", Event: "legacy_udp_presence_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.Header.UIN), Result: "invalid_observed_endpoint", ErrorContext: err.Error(),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	responsePacket := request
	responsePacket.Presence = &observed
	response, err := responsePacket.Encode()
	if err != nil {
		server.log(logEvent{
			Level: "error", Event: "legacy_udp_presence_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.Header.UIN), Result: "encode_failed", ErrorContext: err.Error(),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	if _, err = connection.WriteToUDP(response, remote); err != nil {
		server.log(logEvent{
			Level: "error", Event: "legacy_udp_presence_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.Header.UIN), MessageLength: len(response), Result: "write_failed", ErrorContext: err.Error(),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	server.captureRecord(capture.NewRecord(time.Now(), connectionID, "server_to_client", "udp", local, remote.String(), response))
	server.log(logEvent{
		Level: "info", Event: "legacy_udp_presence_observed", ConnectionID: connectionID,
		AccountID: fmt.Sprint(request.Header.UIN), MessageLength: len(response),
		Result:  fmt.Sprintf("observed_%v:%d", observed.IPv4, observed.Port),
		Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
	})
}

func (server *Server) beginRoomPeerUDPSequenceGenerationLocked(senderUIN, presencePacketNumber uint32) {
	if server.roomPeerUDPSequences == nil {
		server.roomPeerUDPSequences = make(map[uint32]*roomPeerUDPSequence)
	}
	state := server.roomPeerUDPSequences[senderUIN]
	if state == nil {
		state = &roomPeerUDPSequence{}
		server.roomPeerUDPSequences[senderUIN] = state
	}
	state.Generation++
	state.GameID = 0
	state.Active = true
	state.NativeInitialized = false
	state.Recent = nil
	state.RecentOrder = nil
	if !state.HasOutput {
		state.OutputHighWater = presencePacketNumber
		state.HasOutput = true
	}
}

// reserveRoomFastUDPPacketNumbersLocked allocates from the same outgoing
// sequence used by native Type-2 relays. The caller holds the sender mutex, so
// allocation and socket writes cannot be reordered by another producer.
func (server *Server) reserveRoomFastUDPPacketNumbersLocked(senderUIN uint32, count int) (uint32, error) {
	if count <= 0 {
		return 0, nil
	}
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	presence, found := server.roomPeerUDPPresence[senderUIN]
	if !found || presence.Address == nil || presence.Connection == nil {
		return 0, fmt.Errorf("sender UIN %d has no current mode-1 presence", senderUIN)
	}
	state := server.roomPeerUDPSequences[senderUIN]
	if state == nil || !state.Active || !state.HasOutput {
		return 0, fmt.Errorf("sender UIN %d has no active mode-1 sequence", senderUIN)
	}
	first := state.OutputHighWater + 1
	state.OutputHighWater += uint32(count)
	return first, nil
}

func (server *Server) reserveVirtualRoomPeerPacketNumbers(senderUIN uint32, count int) uint32 {
	if senderUIN == 0 || count <= 0 {
		return 0
	}
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	if server.virtualRoomPeerSeq == nil {
		server.virtualRoomPeerSeq = make(map[uint32]uint32)
	}
	first := uint32(0)
	for range count {
		server.virtualRoomPeerSeq[senderUIN]++
		if server.virtualRoomPeerSeq[senderUIN] == 0 {
			server.virtualRoomPeerSeq[senderUIN] = 1
		}
		if first == 0 {
			first = server.virtualRoomPeerSeq[senderUIN]
		}
	}
	return first
}

// roomPeerUDPSenderMutex serializes sequence allocation, normalization and
// writes for every real or virtual sender.
func (server *Server) roomPeerUDPSenderMutex(senderUIN uint32) *sync.Mutex {
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	if server.roomPeerUDPSendMu == nil {
		server.roomPeerUDPSendMu = make(map[uint32]*sync.Mutex)
	}
	mutex := server.roomPeerUDPSendMu[senderUIN]
	if mutex == nil {
		mutex = &sync.Mutex{}
		server.roomPeerUDPSendMu[senderUIN] = mutex
	}
	return mutex
}

func (server *Server) roomPeerUDPSequenceGameBoundary(senderUIN, gameID uint32) (previousGameID uint32, inspect bool) {
	if gameID == 0 {
		return 0, false
	}
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	state := server.roomPeerUDPSequences[senderUIN]
	if state == nil || !state.Active || state.GameID == gameID {
		return 0, false
	}
	return state.GameID, true
}

// inspectRoomPeerUDPSequenceAnchor runs before normalization. It never changes
// the ciphertext or sequence state, and established-round traffic stays opaque.
// The caller holds the sender mutex through inspection and sequence allocation.
func (server *Server) inspectRoomPeerUDPSequenceAnchor(senderUIN, gameID uint32, ciphertext []byte) (game.GameplayBatch, bool, error) {
	previousGameID, inspect := server.roomPeerUDPSequenceGameBoundary(senderUIN, gameID)
	if !inspect {
		return game.GameplayBatch{}, false, nil
	}
	batch, err := game.DecodeQQTPPPGameplayBatch(ciphertext)
	if err != nil && game.IsQQTPPPExactAck(ciphertext) {
		// ACK metadata has no full GameID. Relay it without claiming that
		// the new match has supplied its first identifiable data packet.
		return game.GameplayBatch{}, false, nil
	}
	if previousGameID == 0 && err != nil {
		// Presence registration clears GameID. Inspect a fully identifiable
		// initial batch too, but an ACK-only or otherwise opaque native packet
		// has no proven full GameID and must keep its existing relay behavior.
		return game.GameplayBatch{}, false, nil
	}
	if err != nil || batch.GameID != gameID {
		return batch, false, fmt.Errorf("decoded_game_%d_decode_error_%v", batch.GameID, err)
	}
	return batch, true, nil
}

func (server *Server) normalizeRoomPeerUDPPacketNumber(senderUIN, packetNumber uint32) (roomPeerUDPSequenceRewrite, error) {
	return server.normalizeRoomPeerUDPPacketNumberForGame(senderUIN, packetNumber, 0)
}

func (server *Server) normalizeRoomPeerUDPPacketNumberForGame(senderUIN, packetNumber, gameID uint32) (roomPeerUDPSequenceRewrite, error) {
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	state := server.roomPeerUDPSequences[senderUIN]
	if state == nil || !state.Active || !state.HasOutput {
		return roomPeerUDPSequenceRewrite{}, fmt.Errorf("sender UIN %d has no active mode-1 sequence", senderUIN)
	}
	if gameID != 0 && state.GameID != gameID {
		// QQTPPP can restart its native packet counter for a new match while
		// keeping the same Type-1 presence and TCP login. Preserve the outgoing
		// high-water mark, but give this match a fresh native-to-relay anchor.
		if state.GameID != 0 {
			state.Generation++
		}
		state.GameID = gameID
		state.NativeInitialized = false
		state.Recent = nil
		state.RecentOrder = nil
	}
	result := roomPeerUDPSequenceRewrite{
		Original: packetNumber, Previous: state.OutputHighWater, Generation: state.Generation,
	}
	if normalized, found := state.Recent[packetNumber]; found {
		result.PreviouslySeen = true
		result.Normalized = normalized
		result.Rebased = normalized != packetNumber
		return result, nil
	}

	var normalized uint32
	if !state.NativeInitialized {
		normalized = packetNumber
		if !legacyUDPSequenceAfter(packetNumber, state.OutputHighWater) {
			normalized = state.OutputHighWater + 1
			result.Detected = true
		}
		state.NativeInitialized = true
		state.NativePacket = packetNumber
		state.OutputPacket = normalized
	} else if legacyUDPSequenceAfter(packetNumber, state.NativePacket) {
		delta := packetNumber - state.NativePacket
		normalized = state.OutputPacket + delta
		if !legacyUDPSequenceAfter(normalized, state.OutputHighWater) {
			normalized = state.OutputHighWater + delta
		}
		state.NativePacket = packetNumber
		state.OutputPacket = normalized
	} else {
		normalized = state.OutputPacket - (state.NativePacket - packetNumber)
	}
	if legacyUDPSequenceAfter(normalized, state.OutputHighWater) {
		state.OutputHighWater = normalized
	}
	if state.Recent == nil {
		state.Recent = make(map[uint32]uint32)
	}
	state.Recent[packetNumber] = normalized
	state.RecentOrder = append(state.RecentOrder, packetNumber)
	if len(state.RecentOrder) > roomPeerUDPRecentSequenceLimit {
		oldest := state.RecentOrder[0]
		state.RecentOrder = state.RecentOrder[1:]
		delete(state.Recent, oldest)
	}
	result.Normalized = normalized
	result.Rebased = normalized != packetNumber
	return result, nil
}

// normalizeRoomPeerUDPPacketNumberForPayload keeps an exact ACK at an
// unestablished match boundary separate from the native data anchor. The caller
// holds the sender mutex through inspection, allocation and relay. Each such
// ACK uses an outgoing transport number, but neither its small token nor its
// native number can initialize GameID, NativePacket or the recent data mapping.
// Established-round ACK/opaque traffic retains the original normalizer.
func (server *Server) normalizeRoomPeerUDPPacketNumberForPayload(senderUIN, packetNumber, gameID uint32, ciphertext []byte) (roomPeerUDPSequenceRewrite, error) {
	_, boundary := server.roomPeerUDPSequenceGameBoundary(senderUIN, gameID)
	if !boundary || !game.IsQQTPPPExactAck(ciphertext) {
		return server.normalizeRoomPeerUDPPacketNumberForGame(senderUIN, packetNumber, gameID)
	}
	server.roomPeerUDPMu.Lock()
	state := server.roomPeerUDPSequences[senderUIN]
	if state == nil || !state.Active || !state.HasOutput {
		server.roomPeerUDPMu.Unlock()
		return roomPeerUDPSequenceRewrite{}, fmt.Errorf("sender UIN %d has no active mode-1 sequence", senderUIN)
	}
	if state.GameID == gameID {
		server.roomPeerUDPMu.Unlock()
		return server.normalizeRoomPeerUDPPacketNumberForGame(senderUIN, packetNumber, gameID)
	}
	normalized := packetNumber
	if !legacyUDPSequenceAfter(normalized, state.OutputHighWater) {
		normalized = state.OutputHighWater + 1
	}
	result := roomPeerUDPSequenceRewrite{
		Original: packetNumber, Previous: state.OutputHighWater,
		Normalized: normalized, Generation: state.Generation,
		Rebased: normalized != packetNumber,
	}
	state.OutputHighWater = normalized
	server.roomPeerUDPMu.Unlock()
	return result, nil
}

func legacyUDPSequenceAfter(candidate, reference uint32) bool {
	return int32(candidate-reference) > 0
}

func (server *Server) handleLegacyUDPMulticast(connection *net.UDPConn, connectionID, local string, remote *net.UDPAddr, packet game.LegacyUDPControlPacket, data []byte) {
	// UDP_RELAY_WATCH_BEGIN
	relayWatch := server.udpRelayWatch.Load()
	sourceWatchIndex := -1
	if relayWatch != nil {
		if index, ok := server.privateTestActorIndex(packet.Header.UIN); ok {
			sourceWatchIndex = index
		}
		relayWatch.senderAdd(sourceWatchIndex, udpRelayMulticastEntered, 1)
	}
	// UDP_RELAY_WATCH_END
	if _, err := server.validateLegacyUDPSender(packet.Header, remote); err != nil {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelaySenderRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedMulticast, logEvent{Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), MessageLength: len(data), Result: "unauthorized",
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
		return
	}
	senderMutex := server.roomPeerUDPSenderMutex(packet.Header.UIN)
	senderMutex.Lock()
	roomID, sender, targets, virtualTargets, err := server.resolveLegacyUDPMulticastTargets(packet, remote)
	if err != nil {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelayTargetsResolveRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		senderMutex.Unlock()
		if errors.Is(err, errRoomPeerNoCurrentTarget) {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayNoCurrentTarget, 1)
			}
			// UDP_RELAY_WATCH_END
			// At scene entry several clients may still be registering Type-1.
			// Do not turn every 30/60-FPS movement frame into a synchronous
			// disk log write while the receive loop is catching up.
			server.roomPeerPartialTargets.Add(uint64(len(packet.Multicast.Targets)))
			return
		}
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedMulticast, logEvent{
			Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), MessageLength: len(data), Result: "unauthorized",
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	// A partial multicast is particularly harmful in multiplayer adventure:
	// one peer sees the arbitrator's NPC movement while another stays static.
	// Count it without synchronously logging every high-FPS movement packet.
	if missing := len(packet.Multicast.Targets) - len(targets) - virtualTargets; missing > 0 {
		server.roomPeerPartialTargets.Add(uint64(missing))
	}
	if sender.liveUIN.Load() != packet.Header.UIN || sender.routingPlayerID() != packet.Header.PlayerID ||
		sender.liveRoomID.Load() != uint32(roomID) {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelaySenderChanged, 1)
		}
		// UDP_RELAY_WATCH_END
		senderMutex.Unlock()
		return // Do not relay a packet resolved before district/room departure.
	}
	observeInput := server.config.EnableRoomPeerInputObservation
	inputSample := roomPeerInputSample{uin: packet.Header.UIN, size: len(data), class: roomPeerInputUninspected}
	if observeInput {
		defer func() { server.roomPeerInputObservation.record(inputSample, time.Now()) }()
	}
	if !server.allowRoomPeerInputPacket(packet.Header.UIN, roomID, len(data), time.Now()) {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelayInputBudgetRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		inputSample.budgetRejected = true
		senderMutex.Unlock()
		return // No sequence allocation, gameplay accounting or recipient fanout.
	}
	gameID := server.currentNativeRelayGameID(roomID, sender)
	decodedBatch, decodedBatchReady, anchorErr := server.inspectRoomPeerUDPSequenceAnchor(packet.Header.UIN, gameID, packet.Multicast.Data)
	if anchorErr != nil {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelaySequenceAnchorRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		if observeInput && decodedBatchReady {
			inputSample.decoded(decodedBatch, true)
		}
		senderMutex.Unlock()
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectStaleMatch, logEvent{
			Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
			GameID: gameID, OuterSequence: packet.Header.PacketNumber,
			ErrorContext: anchorErr.Error(), Result: "stale_match_sequence",
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	// Inspect covered native producers before any forwarding or accounting.
	// A recognizable encrypted gameplay envelope must not fall back to opaque
	// relay after a length/tail error. Genuine ACK/opaque controls stay exact.
	if !decodedBatchReady {
		var decodeErr error
		decodedBatch, decodedBatchReady, decodeErr = game.InspectQQTPPPGameplayEnvelope(packet.Multicast.Data)
		if decodeErr != nil {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayEnvelopeRejected, 1)
			}
			// UDP_RELAY_WATCH_END
			senderMutex.Unlock()
			server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedMulticast, logEvent{
				Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID,
				AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), GameID: gameID,
				MessageLength: len(data), OuterSequence: packet.Header.PacketNumber, Result: "invalid_gameplay_envelope",
				ErrorContext: decodeErr.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
			})
			return
		}
	}
	if observeInput {
		inputSample.decoded(decodedBatch, decodedBatchReady)
	}
	// UDP_RELAY_WATCH_BEGIN
	var relaySchema udpRelaySchemaPresence
	// UDP_RELAY_WATCH_END
	if decodedBatchReady {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relaySchema = udpRelayDecodedSchemaPresence(decodedBatch)
			relayWatch.senderNative(sourceWatchIndex, udpRelayNativeSeen, relaySchema)
		}
		// UDP_RELAY_WATCH_END
		if err := server.validateNativeActorRelayBatch(decodedBatch, packet.Header.PlayerID, roomID, gameID); err != nil {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayNativeActorRejected, 1)
				relayWatch.senderNative(sourceWatchIndex, udpRelayNativeRejected, relaySchema)
			}
			// UDP_RELAY_WATCH_END
			senderMutex.Unlock()
			server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedMulticast, logEvent{
				Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID,
				AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), GameID: gameID,
				MessageLength: len(data), OuterSequence: packet.Header.PacketNumber, Result: "native_actor_unauthorized",
				ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
			})
			return
		}
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderNative(sourceWatchIndex, udpRelayNativePassed, relaySchema)
		}
		// UDP_RELAY_WATCH_END
	} else if err := server.validateWaitingRoomPeerPayload(packet.Multicast.Data, packet.Header.PlayerID, roomID); err != nil {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelayWaitingRoomRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		senderMutex.Unlock()
		server.logQQT4MatchInputRejection(&server.matchInputRejections,
			&qqt4MatchInputRejection{kind: qqt4WaitingRoomInput, cause: err}, logEvent{
				Level: "warn", ConnectionID: connectionID, AccountID: fmt.Sprint(packet.Header.UIN),
				RoomID: fmt.Sprint(roomID), GameID: gameID, MessageLength: len(data),
				OuterSequence: packet.Header.PacketNumber, ErrorContext: err.Error(), Network: "udp",
				LocalAddress: local, RemoteAddress: remote.String(),
			})
		return
	}
	nativeOriginalDatagram, nativeInputOuter := data, packet.Header.PacketNumber
	rewrite, rewriteErr := server.normalizeRoomPeerUDPPacketNumberForPayload(packet.Header.UIN, packet.Header.PacketNumber, gameID, packet.Multicast.Data)
	if rewriteErr != nil {
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelayRewriteRejected, 1)
		}
		// UDP_RELAY_WATCH_END
		senderMutex.Unlock()
		server.log(logEvent{Level: "warn", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID, AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), Result: "sequence_unavailable", ErrorContext: rewriteErr.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
		return
	}
	if rewrite.Rebased {
		packet.Header.PacketNumber = rewrite.Normalized
		var encodeErr error
		data, encodeErr = packet.Encode()
		if encodeErr != nil {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayEncodeRejected, 1)
			}
			// UDP_RELAY_WATCH_END
			senderMutex.Unlock()
			server.log(logEvent{Level: "error", Event: "room_peer_udp_multicast_rejected", ConnectionID: connectionID, AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), Result: "sequence_reencode_failed", ErrorContext: encodeErr.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String()})
			return
		}
	}
	if rewrite.PreviouslySeen {
		// Repeated outer sequence is observable; it is not proof that every
		// native retransmission uses the same outer sequence. Never suppress it.
		server.transportTraffic.record(time.Now(), server.roomTrafficLane(roomID), transportLaneReport{OuterRepeats: 1})
	}
	inputSample.outerRepeated, inputSample.relayAttempted = rewrite.PreviouslySeen, true
	if decodedBatchReady && server.securityObserver != nil {
		packages := make([]game.GameplayDataPackage, 0, len(decodedBatch.Entries))
		for _, entry := range decodedBatch.Entries {
			packages = append(packages, entry.Package)
		}
		server.observeSecurityPackages(sender, roomID, gameID, packages)
	}
	if decodedBatchReady {
		server.recordNativeAcceptedWire(roomID, gameID, contests.NativeDataAcceptedWire{UIN: packet.Header.UIN, PlayerID: packet.Header.PlayerID, Transport: "udp", WireBoundary: "full_original_udp_datagram", Wire: nativeOriginalDatagram, HasInputOuterSequence: true, InputOuterSequence: nativeInputOuter, HasForwardedOuterSequence: true, ForwardedOuterSequence: packet.Header.PacketNumber})
	}
	// UDP_RELAY_WATCH_BEGIN
	if relayWatch != nil {
		relayWatch.senderAdd(sourceWatchIndex, udpRelayBeforeCall, 1)
	}
	// UDP_RELAY_WATCH_END
	server.relayLegacyUDPMulticastPayload(connection, connectionID, local, packet.Header.UIN, roomID, data, targets, "current", relaySchema)
	if virtualTargets == 0 {
		// The AI ingestion below already accounts pickups. Leave its shared
		// deduplication keys untouched until it consumes the native batch.
		server.observeBossCoinUDPPickups(sender, roomID, packet.Multicast.Data)
	}
	var petrificationAfter func()
	if decodedBatchReady {
		for _, entry := range decodedBatch.Entries {
			petrificationAfter = appendPostResponse(petrificationAfter, server.preparePetrificationPackage(roomID, gameID, packet.Header.PlayerID, entry.Package, "native_udp"))
		}
	}
	senderMutex.Unlock()
	if petrificationAfter != nil {
		petrificationAfter()
	}
	if rewrite.Detected {
		server.log(logEvent{
			Level: "info", Event: "room_peer_udp_sequence_rebased", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), OuterSequence: rewrite.Normalized,
			Result:  fmt.Sprintf("original_%d_previous_%d_normalized_%d_generation_%d", rewrite.Original, rewrite.Previous, rewrite.Normalized, rewrite.Generation),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
	}
	if virtualTargets == 0 {
		return
	}
	// A real-client room keeps the original relay bytes. Boss coin receipts are
	// inspected separately above; only virtual AI targets feed the battle engine.
	var decodeErr error
	if !decodedBatchReady {
		decodedBatch, decodeErr = game.DecodeQQTPPPGameplayBatch(packet.Multicast.Data)
	}
	if decodeErr != nil {
		server.log(logEvent{
			Level: "warn", Event: "competitive_ai_room_peer_batch_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), Result: "decode_failed",
			ErrorContext: decodeErr.Error(),
			Network:      "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	if sender == nil || decodedBatch.GameID != gameID {
		server.log(logEvent{
			Level: "warn", Event: "competitive_ai_room_peer_batch_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), Result: "game_mismatch",
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	aiPackages, aiBatchErr := competitiveAIHumanPackagesFromBatch(decodedBatch, packet.Header.PlayerID)
	if aiBatchErr != nil {
		server.log(logEvent{
			Level: "warn", Event: "competitive_ai_room_peer_batch_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID), Result: "identity_mismatch",
			ErrorContext: aiBatchErr.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	server.recordCompetitiveAIHumanPackages(decodedBatch.GameID, aiPackages)
}

func competitiveAIHumanPackagesFromBatch(batch game.GameplayBatch, senderPlayerID uint16) ([]game.GameplayDataPackage, error) {
	if batch.GameID == 0 || len(batch.Entries) == 0 {
		return nil, fmt.Errorf("gameplay batch identity is incomplete")
	}
	packages := make([]game.GameplayDataPackage, 0, len(batch.Entries))
	for index, entry := range batch.Entries {
		if entry.Package.GameID != batch.GameID {
			return nil, fmt.Errorf("gameplay batch entry %d game %d does not match %d", index, entry.Package.GameID, batch.GameID)
		}
		if entry.Package.PlayerID != senderPlayerID {
			return nil, fmt.Errorf("gameplay batch entry %d player %d does not match sender %d", index, entry.Package.PlayerID, senderPlayerID)
		}
		packages = append(packages, entry.Package)
	}
	return packages, nil
}

func (server *Server) relayLegacyUDPMulticastPayload(connection *net.UDPConn, connectionID, local string, senderUIN uint32, roomID uint16, data []byte, targets []roomPeerUDPEndpoint, relayKind string, schemas ...udpRelaySchemaPresence) map[uint16]struct{} {
	// UDP_RELAY_WATCH_BEGIN
	relayWatch := server.udpRelayWatch.Load()
	sourceWatchIndex := -1
	var relaySchema udpRelaySchemaPresence
	if len(schemas) != 0 {
		relaySchema = schemas[0]
	}
	if relayWatch != nil {
		if index, ok := server.privateTestActorIndex(senderUIN); ok {
			sourceWatchIndex = index
		}
		relayWatch.senderAdd(sourceWatchIndex, udpRelayFunctionEntered, 1)
		relayWatch.senderAdd(sourceWatchIndex, udpRelayTargetCandidates, uint64(len(targets)))
	}
	// UDP_RELAY_WATCH_END
	delivered := make(map[uint16]struct{}, len(targets))
	var scratch []byte
	if !server.config.DisableRoomPeerRouteCompaction && len(targets) > 0 && len(data) > game.LegacyUDPControlHeaderSize && len(data) <= game.LegacyUDPMaxDatagramSize {
		routes := int(data[17])
		if routes > 6 && routes <= game.LegacyUDPMaxTargets*6 && game.LegacyUDPControlHeaderSize+routes < len(data) {
			scratch = make([]byte, len(data)-routes+6)
		}
	}
	now := time.Now()
	lane := server.roomTrafficLane(roomID)
	server.transportTraffic.record(now, lane, transportLaneReport{InputPackets: 1, InputBytes: uint64(len(data))})
	var traffic roomPeerBandwidthReport
	var encodeBatch qqt1RelayEncodeBatch
	if len(targets) > 0 {
		traffic.SourceDatagrams, traffic.InputBytes = 1, uint64(len(data))
	}
	for _, target := range targets {
		// UDP_RELAY_WATCH_BEGIN
		targetWatchIndex := int(target.relayWatchActor) - 1
		if relayWatch != nil {
			relayWatch.senderAdd(sourceWatchIndex, udpRelayTargetAttempts, 1)
			relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerAttempted, relaySchema)
		}
		// UDP_RELAY_WATCH_END
		// Only the cleartext recipient table can shrink. Keep every encrypted
		// event/ACK and every retransmission, including out-of-order datagrams.
		outgoing := data
		if scratch != nil {
			outgoing = game.CompactLegacyUDPMulticastForTarget(scratch, data, target.PlayerID)
		}
		routedLength := len(outgoing)
		outgoing, compressed := server.compressRoomPeerPayloadPrepared(target, roomID, outgoing, now, &encodeBatch)
		// The receiver authenticated its NAT mapping and compression lease on
		// this listener. The sender may use a different server port; writing
		// from that port breaks endpoint-dependent filtering on just this peer.
		outboundLocal := target.Local
		var writeErr error
		if target.Connection == nil {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayTargetConnectionAbsent, 1)
				relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerConnectionAbsent, relaySchema)
			}
			// UDP_RELAY_WATCH_END
			writeErr = errors.New("recipient UDP listener is unavailable")
		} else {
			if outboundLocal == "" {
				outboundLocal = target.Connection.LocalAddr().String()
			}
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.senderAdd(sourceWatchIndex, udpRelayWriteCalls, 1)
				relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerWriteCalled, relaySchema)
			}
			// UDP_RELAY_WATCH_END
			_, writeErr = target.Connection.WriteToUDP(outgoing, target.Address)
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				if writeErr != nil {
					relayWatch.senderAdd(sourceWatchIndex, udpRelayWriteFailed, 1)
					relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerWriteFailed, relaySchema)
				} else {
					relayWatch.senderAdd(sourceWatchIndex, udpRelayWriteSucceeded, 1)
					relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerWriteSucceeded, relaySchema)
				}
			}
			// UDP_RELAY_WATCH_END
		}
		if writeErr != nil {
			server.transportTraffic.record(time.Now(), lane, transportLaneReport{WriteErrors: 1})
			traffic.WriteErrors++
			server.log(logEvent{
				Level: "error", Event: "room_peer_udp_multicast_write_failed", ConnectionID: connectionID,
				AccountID: fmt.Sprint(senderUIN), RoomID: fmt.Sprint(roomID), MessageLength: len(outgoing),
				Result: fmt.Sprintf("%s_target_player_%d", relayKind, target.PlayerID), ErrorContext: writeErr.Error(), Network: "udp",
				LocalAddress: outboundLocal, RemoteAddress: target.Address.String(),
			})
			continue
		}
		traffic.Datagrams++
		server.transportTraffic.record(time.Now(), lane, transportLaneReport{OutputWrites: 1, OutputBytes: uint64(len(outgoing))})
		traffic.PayloadBytes += uint64(len(outgoing))
		traffic.RouteBytesSaved += uint64(len(data) - routedLength)
		if routedLength < len(data) {
			traffic.CompactedDatagrams++
		}
		if compressed {
			traffic.CompressedDatagrams++
			traffic.CompressionBytesSaved += uint64(routedLength - len(outgoing))
		}
		delivered[target.PlayerID] = struct{}{}
		packets, bytes, report := server.recordRoomPeerRelayDiagnostic(roomID, senderUIN, target.PlayerID, len(outgoing), now)
		if report {
			// Preserve the first success and periodic route counts. Sampling
			// affects diagnostics only; all authenticated packets are forwarded.
			if server.capture != nil && !server.captureStopped.Load() {
				server.captureRecord(capture.NewRecord(now, connectionID, "server_to_client", "udp", outboundLocal, target.Address.String(), outgoing))
			}
			server.log(logEvent{
				Level: "info", Event: "room_peer_udp_multicast_routed_summary", ConnectionID: connectionID,
				AccountID: fmt.Sprint(senderUIN), RoomID: fmt.Sprint(roomID), MessageLength: len(outgoing),
				Result: fmt.Sprintf("target_player_%d_packets_%d_bytes_%d", target.PlayerID, packets, bytes), Network: "udp",
				LocalAddress: outboundLocal, RemoteAddress: target.Address.String(),
			})
		}
	}
	server.roomPeerBandwidth.record(now, traffic)
	return delivered
}

func (server *Server) recordRoomPeerRelayDiagnostic(roomID uint16, senderUIN uint32, targetPlayerID uint16, packetBytes int, now time.Time) (packets, bytes uint64, report bool) {
	key := roomPeerRelayDiagnosticKey{RoomID: roomID, SenderUIN: senderUIN, TargetPlayerID: targetPlayerID}
	server.roomPeerUDPMu.Lock()
	if server.roomPeerRelayStats == nil {
		server.roomPeerRelayStats = make(map[roomPeerRelayDiagnosticKey]roomPeerRelayDiagnostic)
	}
	stat := server.roomPeerRelayStats[key]
	interval := roomPeerRelayDiagnosticInterval
	if server.config.LogLevel == "debug" {
		interval = time.Second
	}
	stat.Packets++
	stat.Bytes += uint64(packetBytes)
	if stat.WindowStart.IsZero() || now.Sub(stat.WindowStart) >= interval {
		packets, bytes, report = stat.Packets, stat.Bytes, true
		stat.WindowStart, stat.Packets, stat.Bytes = now, 0, 0
	}
	server.roomPeerRelayStats[key] = stat
	server.roomPeerUDPMu.Unlock()
	return packets, bytes, report
}

func (server *Server) handleLegacyUDPRoomPeer(connection *net.UDPConn, listenerName, connectionID, local string, remote *net.UDPAddr, packet game.LegacyUDPControlPacket, data []byte) {
	if server.handleCompetitiveAIVirtualRoomPeer(connection, listenerName, connectionID, local, remote, packet, data) {
		return
	}

	validation, err := server.validateRoomPeerUDPSenderOnConnection(packet, remote, connection)
	if err == nil {
		// A signed migration or identity cleanup may commit while this request
		// waits. Re-resolve its exact proof under the same sender lock so an old
		// Type-3 cannot restore the endpoint that the migration just replaced.
		senderMutex := server.roomPeerUDPSenderMutex(packet.Header.UIN)
		senderMutex.Lock()
		defer senderMutex.Unlock()
		validation, err = server.validateRoomPeerUDPSenderOnConnection(packet, remote, connection)
	}
	if err != nil {
		var targetAccountID string
		if packet.RoomPeer != nil {
			targetAccountID = fmt.Sprint(packet.RoomPeer.TargetUIN)
		}
		server.recordRoomPeerUDPRejection(roomPeerUDPRejectUnauthorizedHandshake, logEvent{
			Level: "warn", Event: "room_peer_udp_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), MessageLength: len(data),
			TargetAccountID: targetAccountID,
			SessionRoomID:   validation.SenderRoomID, TargetRoomID: validation.TargetRoomID, RejectReason: validation.Reason,
			Result: "unauthorized", ErrorContext: err.Error(), Network: "udp",
			LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	roomID := validation.RoomID

	now := time.Now()
	key := roomPeerUDPKey{RoomID: roomID, UIN: packet.Header.UIN, TargetUIN: packet.RoomPeer.TargetUIN}
	targetKey := roomPeerUDPKey{RoomID: roomID, UIN: packet.RoomPeer.TargetUIN, TargetUIN: packet.Header.UIN}
	server.roomPeerUDPMu.Lock()
	if server.roomPeerUDPEndpoints == nil {
		server.roomPeerUDPEndpoints = make(map[roomPeerUDPKey]roomPeerUDPEndpoint)
	}
	server.pruneRoomPeerUDPEndpointsLocked(now)
	registered := roomPeerUDPEndpoint{
		PlayerID: packet.Header.PlayerID, Address: cloneUDPAddr(remote), Connection: connection,
		Session: validation.Sender, TargetSession: validation.Target, TargetPlayerID: packet.RoomPeer.TargetPlayerID,
		SenderRoomEpoch: validation.Sender.udpRendezvousRoomEpoch.Load(), TargetRoomEpoch: validation.Target.udpRendezvousRoomEpoch.Load(),
		Local: local, Listener: listenerName, LastUpdated: now,
	}
	if proof := validation.RecoveryProof; proof != nil {
		registered.RecoverySecurity, registered.TargetSecurity = proof.RecoverySecurity, proof.TargetSecurity
		registered.SenderRoomEpoch, registered.TargetRoomEpoch = proof.SenderRoomEpoch, proof.TargetRoomEpoch
	}
	server.roomPeerUDPEndpoints[key] = registered
	target, found := server.roomPeerUDPEndpoints[targetKey]
	server.roomPeerUDPMu.Unlock()

	reverseValidation := roomPeerUDPValidation{RoomID: roomID, Sender: validation.Target, Target: validation.Sender}
	if !found || !roomPeerUDPPairMatchesParticipants(targetKey, target, reverseValidation, now) {
		server.log(logEvent{
			Level: "info", Event: "room_peer_udp_registered", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
			MessageLength: len(data), Result: fmt.Sprintf("target_%d_pending", packet.RoomPeer.TargetUIN),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}

	observed, err := observedLegacyUDPEndpoint(remote)
	if err != nil {
		server.log(logEvent{
			Level: "warn", Event: "room_peer_udp_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
			MessageLength: len(data), Result: "invalid_observed_endpoint", ErrorContext: err.Error(),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	// The payload advertises a candidate for the outer-header sender. Replace
	// that untrusted value with the authenticated source observed by this UDP
	// listener before the target installs it as a remote-peer candidate.
	routedPacket := packet
	routedRoomPeer := *packet.RoomPeer
	routedRoomPeer.Endpoint = observed
	routedPacket.RoomPeer = &routedRoomPeer
	routedData, err := routedPacket.Encode()
	if err != nil {
		server.log(logEvent{
			Level: "error", Event: "room_peer_udp_encode_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
			MessageLength: len(data), Result: fmt.Sprintf("target_%d", packet.RoomPeer.TargetUIN),
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return
	}
	if _, err = target.Connection.WriteToUDP(routedData, target.Address); err != nil {
		server.log(logEvent{
			Level: "error", Event: "room_peer_udp_write_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
			MessageLength: len(routedData), Result: fmt.Sprintf("target_%d", packet.RoomPeer.TargetUIN),
			ErrorContext: err.Error(), Network: "udp", LocalAddress: target.Local, RemoteAddress: target.Address.String(),
		})
		return
	}
	if server.capture != nil && !server.captureStopped.Load() {
		server.captureRecord(capture.NewRecord(time.Now(), connectionID, "server_to_client", "udp", target.Local, target.Address.String(), routedData))
	}
	server.log(logEvent{
		Level: "info", Event: "room_peer_udp_routed", ConnectionID: connectionID,
		AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(roomID),
		MessageLength: len(routedData), Result: fmt.Sprintf(
			"target_%d_player_%d_candidate_%v:%d_observed_%s",
			packet.RoomPeer.TargetUIN, target.PlayerID, observed.IPv4, observed.Port, remote.String(),
		),
		Network: "udp", LocalAddress: target.Local, RemoteAddress: target.Address.String(),
	})
}

// handleCompetitiveAIVirtualRoomPeer completes the native Type-3 rendezvous
// for a server-owned actor. Without this response QQTPPP knows the AI's room
// identity but never installs a UDP route for it, so correctly encoded Type-2
// movement is ignored. The advertised endpoint is the same authoritative UDP
// listener that already relays every room packet; no peer process is created.
func (server *Server) handleCompetitiveAIVirtualRoomPeer(connection *net.UDPConn, listenerName, connectionID, local string, remote *net.UDPAddr, packet game.LegacyUDPControlPacket, data []byte) bool {
	if packet.RoomPeer == nil || connection == nil || remote == nil {
		return false
	}
	sender, err := server.validateLegacyUDPSender(packet.Header, remote)
	if err != nil || sender.CurrentGameID == 0 {
		return false
	}
	runtime := server.competitiveAIRuntimeForGame(sender.CurrentGameID)
	if runtime == nil {
		return false
	}
	projection, virtual := runtime.virtualProjection(packet.RoomPeer.TargetPlayerID, packet.RoomPeer.TargetUIN)
	if !virtual {
		return false
	}
	runtime.mu.Lock()
	_, human := runtime.humanIDs[packet.Header.PlayerID]
	runtime.mu.Unlock()
	if !human || sender.liveRoomID.Load() != uint32(runtime.roomID) || sender.gameplayGameID() != runtime.gameID {
		server.log(logEvent{
			Level: "warn", Event: "competitive_ai_room_peer_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(runtime.roomID),
			MessageLength: len(data), Result: fmt.Sprintf("target_player_%d", projection.PlayerID),
			ErrorContext: "sender is not an active human participant", Network: "udp",
			LocalAddress: local, RemoteAddress: remote.String(),
		})
		return true
	}
	// A real peer's Type-3 request is registered before it is forwarded.  The
	// virtual path must preserve that ordering too: the following native 0x20
	// handshake carries no target identity and authenticates its source against
	// this mode-0 endpoint table.
	now := time.Now()
	key := roomPeerUDPKey{RoomID: runtime.roomID, UIN: packet.Header.UIN}
	server.roomPeerUDPMu.Lock()
	if server.roomPeerUDPEndpoints == nil {
		server.roomPeerUDPEndpoints = make(map[roomPeerUDPKey]roomPeerUDPEndpoint)
	}
	server.pruneRoomPeerUDPEndpointsLocked(now)
	server.roomPeerUDPEndpoints[key] = roomPeerUDPEndpoint{
		PlayerID: packet.Header.PlayerID, PacketNumber: packet.Header.PacketNumber,
		Address: cloneUDPAddr(remote), Connection: connection, Local: local,
		Listener: listenerName, LastUpdated: now,
	}
	server.roomPeerUDPMu.Unlock()
	serverIP := net.ParseIP(server.config.NetworkSettings.ServerIP).To4()
	localAddress, ok := connection.LocalAddr().(*net.UDPAddr)
	if serverIP == nil || !ok || localAddress.Port <= 0 || localAddress.Port > 65535 {
		server.log(logEvent{
			Level: "error", Event: "competitive_ai_room_peer_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(runtime.roomID),
			MessageLength: len(data), Result: fmt.Sprintf("target_player_%d", projection.PlayerID),
			ErrorContext: "authoritative UDP endpoint is unavailable", Network: "udp",
			LocalAddress: local, RemoteAddress: remote.String(),
		})
		return true
	}
	var endpoint game.LegacyUDPEndpoint
	copy(endpoint.IPv4[:], serverIP)
	endpoint.Port = uint16(localAddress.Port)
	response := game.LegacyUDPControlPacket{
		Header: game.LegacyUDPControlHeader{
			// QQTPPP maintains an independent sequence for Type-3
			// rendezvous. It must not share the high-frequency Type-2
			// gameplay counter. A virtual peer has no independent probe
			// timer, so mirror this human/AI pair's request sequence.
			Flags: packet.Header.Flags, PacketNumber: packet.Header.PacketNumber,
			PlayerID: projection.PlayerID, UIN: projection.UIN, Type: game.LegacyUDPRoomPeerType,
		},
		RoomPeer: &game.LegacyUDPRoomPeerPayload{
			TargetPlayerID: packet.Header.PlayerID, TargetUIN: packet.Header.UIN, Endpoint: endpoint,
		},
	}
	encoded, err := response.Encode()
	if err == nil {
		_, err = connection.WriteToUDP(encoded, remote)
	}
	if err != nil {
		server.log(logEvent{
			Level: "error", Event: "competitive_ai_room_peer_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(runtime.roomID),
			MessageLength: len(data), Result: fmt.Sprintf("target_player_%d", projection.PlayerID),
			ErrorContext: err.Error(), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
		})
		return true
	}
	server.captureRecord(capture.NewRecord(time.Now(), connectionID, "server_to_client", "udp", local, remote.String(), encoded))
	// The authenticated Type-3 request plus a successful same-socket response is
	// the native proof that this human/virtual pair has an installed UDP route.
	// The client does not necessarily emit a later non-zero reliable 0x0086 for
	// a server-owned peer; waiting exclusively for that optional mirror leaves
	// the AI runtime at ready_0_of_N forever even though QQTPPP is already
	// refreshing this route. The remaining native scene countdown still keeps
	// gameplay projection from racing ahead of GAME_BEGIN.
	server.markCompetitiveAINativePeerReady(runtime, packet.Header.PlayerID, projection.PlayerID)
	server.log(logEvent{
		Level: "info", Event: "competitive_ai_room_peer_ready", ConnectionID: connectionID,
		AccountID: fmt.Sprint(packet.Header.UIN), RoomID: fmt.Sprint(runtime.roomID),
		MessageLength: len(encoded), Result: fmt.Sprintf("virtual_player_%d_uin_%d", projection.PlayerID, projection.UIN),
		Network: "udp", LocalAddress: local, RemoteAddress: remote.String(),
	})
	return true
}

func (server *Server) resolveLegacyUDPMulticastTargets(packet game.LegacyUDPControlPacket, remote *net.UDPAddr) (uint16, *connectionSession, []roomPeerUDPEndpoint, int, error) {
	if packet.Multicast == nil || remote == nil {
		return 0, nil, nil, 0, fmt.Errorf("multicast packet or observed endpoint is absent")
	}
	sender, err := server.validateLegacyUDPSender(packet.Header, remote)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	roomID := uint16(sender.liveRoomID.Load())
	if roomID == 0 {
		return 0, nil, nil, 0, fmt.Errorf("sender is not in an active room")
	}
	state, active := server.worldState().Room(roomID)
	if !active {
		return 0, nil, nil, 0, fmt.Errorf("room %d is not active", roomID)
	}
	snapshot := state.Snapshot()
	if _, pending := server.matchStarts.Load(snapshot.ActiveGameID); pending {
		return 0, nil, nil, 0, fmt.Errorf("match is waiting for scene confirmations")
	}
	if !snapshotHasRoomPeer(snapshot, packet.Header.PlayerID) {
		return 0, nil, nil, 0, fmt.Errorf("sender is absent from room %d membership", roomID)
	}

	observedSource, err := observedLegacyUDPEndpoint(remote)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	var aiRuntime *liveCompetitiveAIRuntime
	aiSenderHuman := false
	if gameID := sender.gameplayGameID(); gameID != 0 {
		aiRuntime = server.competitiveAIRuntimeForGame(gameID)
		if aiRuntime != nil && aiRuntime.roomID == roomID {
			// Snapshot runtime membership before entering roomPeerUDPMu below.
			// The AI world tick holds runtime.mu while resolving native UDP
			// recipients, which takes roomPeerUDPMu. Taking the same locks in
			// reverse order here deadlocks on the first client multicast after
			// virtual movement/bomb projection.
			aiRuntime.mu.Lock()
			_, aiSenderHuman = aiRuntime.humanIDs[packet.Header.PlayerID]
			aiRuntime.mu.Unlock()
		}
	}
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	// Type-2 reads the long-lived Type-1 presence table only. Expiring the
	// separate, short-lived Type-0 rendezvous table here scans all endpoints
	// for every movement/bubble datagram and stalls the single UDP reader at
	// high player counts. Type-0 registration and handshake paths still prune.
	presence, found := server.roomPeerUDPPresence[packet.Header.UIN]
	if !found || presence.PlayerID != packet.Header.PlayerID || !sameLegacyUDPEndpoint(presence.Address, observedSource) {
		return 0, nil, nil, 0, fmt.Errorf("sender mode-1 endpoint %s has no current Type-1 presence", remote)
	}

	// UDP_RELAY_WATCH_BEGIN
	relayWatch := server.udpRelayWatch.Load()
	sourceWatchIndex := -1
	if relayWatch != nil {
		if index, ok := server.privateTestActorIndex(packet.Header.UIN); ok {
			sourceWatchIndex = index
		}
	}
	// UDP_RELAY_WATCH_END
	resolved := make([]roomPeerUDPEndpoint, 0, len(packet.Multicast.Targets))
	seen := make(map[roomPeerUDPKey]struct{}, len(packet.Multicast.Targets))
	virtualTargets := 0
	for index, requested := range packet.Multicast.Targets {
		// UDP_RELAY_WATCH_BEGIN
		targetWatchIndex := -1
		if relayWatch != nil {
			if index, ok := server.privateTestActorIndex(requested.UIN); ok {
				targetWatchIndex = index
			}
			relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerRequested, udpRelaySchemaPresence{})
		}
		// UDP_RELAY_WATCH_END
		if aiRuntime != nil && aiRuntime.roomID == roomID && aiSenderHuman {
			if _, virtual := aiRuntime.virtualProjection(requested.PlayerID, requested.UIN); virtual {
				matchedKey := roomPeerUDPKey{RoomID: roomID, UIN: requested.UIN}
				if _, duplicate := seen[matchedKey]; duplicate {
					return 0, nil, nil, 0, fmt.Errorf("multicast target %d duplicates UIN %d", index, matchedKey.UIN)
				}
				seen[matchedKey] = struct{}{}
				virtualTargets++
				continue
			}
		}
		matched, found := server.roomPeerUDPPresence[requested.UIN]
		owner := matched.Session
		if !found || owner == nil || owner.liveUIN.Load() != requested.UIN ||
			owner.liveRoomID.Load() != uint32(roomID) || owner.routingPlayerID() != requested.PlayerID ||
			!snapshotHasRoomPeer(snapshot, requested.PlayerID) {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerSkipOwnerMembership, udpRelaySchemaPresence{})
			}
			// UDP_RELAY_WATCH_END
			// A stage transition removes dead participants before the surviving
			// clients have consumed NOTIFY_PLAYER_LEAVE. Packets already queued by
			// the original client can therefore still contain the departed target.
			// Ignore that target, but never route to it. Other authenticated current
			// room members in the same datagram remain valid recipients.
			continue
		}
		matchedKey := roomPeerUDPKey{RoomID: roomID, UIN: requested.UIN}
		if _, duplicate := seen[matchedKey]; duplicate {
			return 0, nil, nil, 0, fmt.Errorf("multicast target %d duplicates UIN %d", index, matchedKey.UIN)
		}
		if matched.PlayerID != requested.PlayerID || matched.Address == nil || matched.Connection == nil {
			// UDP_RELAY_WATCH_BEGIN
			if relayWatch != nil {
				relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerSkipEndpoint, udpRelaySchemaPresence{})
			}
			// UDP_RELAY_WATCH_END
			continue
		}
		seen[matchedKey] = struct{}{}
		// UDP_RELAY_WATCH_BEGIN
		matched.relayWatchActor = uint8(targetWatchIndex + 1)
		// UDP_RELAY_WATCH_END
		resolved = append(resolved, matched)
		// UDP_RELAY_WATCH_BEGIN
		if relayWatch != nil {
			relayWatch.peer(sourceWatchIndex, targetWatchIndex, udpPrivatePeerResolved, udpRelaySchemaPresence{})
		}
		// UDP_RELAY_WATCH_END
	}
	if len(resolved) == 0 && virtualTargets == 0 {
		return 0, nil, nil, 0, errRoomPeerNoCurrentTarget
	}
	return roomID, sender, resolved, virtualTargets, nil
}

func (server *Server) validateLegacyUDPSender(header game.LegacyUDPControlHeader, remote *net.UDPAddr) (*connectionSession, error) {
	if remote == nil {
		return nil, fmt.Errorf("observed endpoint is absent")
	}
	remoteIP := remote.IP.String()
	server.roomPeerUDPMu.Lock()
	presence := server.roomPeerUDPPresence[header.UIN]
	server.roomPeerUDPMu.Unlock()
	if owner := presence.Session; owner != nil && !owner.moderationKicked.Load() && !owner.transportClosed.Load() && owner.liveUIN.Load() == header.UIN &&
		owner.routingPlayerID() == header.PlayerID && qqt1UDPSourceMatches(owner, presence, header.UIN, remote.IP) {
		if remoteHost(owner.remoteAddress) != remoteIP {
			server.liveMu.RLock()
			current := server.liveSessions[owner.connection] == owner
			server.liveMu.RUnlock()
			if !current {
				return nil, fmt.Errorf("proved UDP owner is no longer registered")
			}
		}
		return owner, nil
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, 1)
	for _, live := range server.liveSessions {
		if live == nil || live.moderationKicked.Load() || live.transportClosed.Load() {
			continue
		}
		if live.liveUIN.Load() == header.UIN && remoteHost(live.remoteAddress) == remoteIP {
			candidates = append(candidates, live)
		}
	}
	server.liveMu.RUnlock()
	for _, live := range candidates {
		if live == nil || live.moderationKicked.Load() || live.transportClosed.Load() {
			continue
		}
		matches := live.liveUIN.Load() == header.UIN && live.routingPlayerID() == header.PlayerID
		if matches {
			return live, nil
		}
	}
	return nil, fmt.Errorf("sender player %d UIN %d has no live session on host %s", header.PlayerID, header.UIN, remoteIP)
}

type roomPeerUDPValidation struct {
	RoomID                     uint16
	SenderRoomID, TargetRoomID *uint16
	Reason                     string
	Sender, Target             *connectionSession
	RecoveryProof              *roomPeerUDPEndpoint
}

func (server *Server) validateRoomPeerUDPSender(packet game.LegacyUDPControlPacket, remote *net.UDPAddr) (roomPeerUDPValidation, error) {
	return server.validateRoomPeerUDPSenderOnConnection(packet, remote, nil)
}

func (server *Server) validateRoomPeerUDPSenderOnConnection(packet game.LegacyUDPControlPacket, remote *net.UDPAddr, connection *net.UDPConn) (roomPeerUDPValidation, error) {
	if packet.RoomPeer == nil || remote == nil {
		return roomPeerUDPValidation{Reason: "invalid_packet"}, fmt.Errorf("room-peer packet or observed endpoint is absent")
	}
	validation, err := server.resolveRoomPeerUDPParticipants(packet)
	if err != nil {
		return validation, err
	}
	key := roomPeerUDPKey{RoomID: validation.RoomID, UIN: packet.Header.UIN, TargetUIN: packet.RoomPeer.TargetUIN}
	server.roomPeerUDPMu.Lock()
	presence := server.roomPeerUDPPresence[packet.Header.UIN]
	registered := server.roomPeerUDPEndpoints[key]
	server.roomPeerUDPMu.Unlock()
	proved := roomPeerUDPPairProofMatches(key, registered, validation, connection, remote, time.Now())
	if proved {
		validation.RecoveryProof = &registered
	}
	if !proved && roomPeerUDPPairSignedBindingCurrent(key, registered) {
		validation.Reason = "sender_unavailable"
		return validation, fmt.Errorf("sender UIN %d mode-0 pair requires its current signed return path", packet.Header.UIN)
	}
	if !qqt1UDPSourceMatches(validation.Sender, presence, packet.Header.UIN, remote.IP) && !proved {
		validation.Reason = "sender_unavailable"
		return validation, fmt.Errorf("sender player %d UIN %d has no live session or proved mode-0 pair on host %s", packet.Header.PlayerID, packet.Header.UIN, remote.IP)
	}
	return validation, nil
}

// resolveRoomPeerUDPParticipants resolves current ownership and membership,
// without treating knowledge of an identity as proof of a UDP source address.
func (server *Server) resolveRoomPeerUDPParticipants(packet game.LegacyUDPControlPacket) (roomPeerUDPValidation, error) {
	if packet.RoomPeer == nil {
		return roomPeerUDPValidation{Reason: "invalid_packet"}, fmt.Errorf("room-peer packet is absent")
	}
	server.liveMu.RLock()
	candidates := make([]*connectionSession, 0, 2)
	for _, live := range server.liveSessions {
		if live == nil || live.moderationKicked.Load() || live.transportClosed.Load() {
			continue
		}
		uin := live.liveUIN.Load()
		if uin == packet.Header.UIN || uin == packet.RoomPeer.TargetUIN {
			candidates = append(candidates, live)
		}
	}
	server.liveMu.RUnlock()
	var sender, target *connectionSession
	validation := roomPeerUDPValidation{}
	for _, live := range candidates {
		if live == nil || live.moderationKicked.Load() || live.transportClosed.Load() {
			continue
		}
		uin, playerID := live.liveUIN.Load(), live.routingPlayerID()
		if uin == packet.Header.UIN {
			validation.SenderRoomID = roomIDPointer(uint16(live.liveRoomID.Load()))
		}
		if uin == packet.RoomPeer.TargetUIN {
			validation.TargetRoomID = roomIDPointer(uint16(live.liveRoomID.Load()))
		}
		if uin == packet.Header.UIN && playerID == packet.Header.PlayerID {
			if sender != nil && sender != live {
				validation.Reason = "sender_unavailable"
				return validation, fmt.Errorf("sender UIN %d has ambiguous live ownership", packet.Header.UIN)
			}
			sender = live
		}
		if uin == packet.RoomPeer.TargetUIN && playerID == packet.RoomPeer.TargetPlayerID {
			if target != nil && target != live {
				validation.Reason = "target_unavailable"
				return validation, fmt.Errorf("target UIN %d has ambiguous live ownership", packet.RoomPeer.TargetUIN)
			}
			target = live
		}
	}
	if sender == nil {
		validation.Reason = "sender_unavailable"
		if validation.SenderRoomID != nil {
			validation.Reason = "sender_player_mismatch"
		}
		return validation, fmt.Errorf("sender player %d UIN %d has no live session", packet.Header.PlayerID, packet.Header.UIN)
	}
	validation.RoomID = uint16(sender.liveRoomID.Load())
	if target == nil {
		validation.Reason = "target_unavailable"
		if validation.TargetRoomID != nil {
			validation.Reason = "target_player_mismatch"
		}
		return validation, fmt.Errorf("target player %d UIN %d has no live session", packet.RoomPeer.TargetPlayerID, packet.RoomPeer.TargetUIN)
	}
	roomID := uint16(sender.liveRoomID.Load())
	if roomID == 0 || target.liveRoomID.Load() != uint32(roomID) {
		validation.Reason = "room_mismatch"
		return validation, fmt.Errorf("sender and target are not in the same active room")
	}
	state, active := server.worldState().Room(roomID)
	if !active {
		validation.Reason = "room_missing"
		return validation, fmt.Errorf("room %d is not active", roomID)
	}
	snapshot := state.Snapshot()
	if !snapshotHasRoomPeer(snapshot, packet.Header.PlayerID) || !snapshotHasRoomPeer(snapshot, packet.RoomPeer.TargetPlayerID) {
		validation.Reason = "membership_missing"
		return validation, fmt.Errorf("sender or target is absent from room %d membership", roomID)
	}
	if _, pending := server.matchStarts.Load(snapshot.ActiveGameID); pending {
		validation.Reason = "match_loading"
		return validation, fmt.Errorf("match is waiting for scene confirmations")
	}
	validation.Sender, validation.Target = sender, target
	return validation, nil
}

func snapshotHasRoomPeer(snapshot roomstate.Snapshot, playerID uint16) bool {
	for _, member := range snapshot.Members {
		if member.PlayerID == playerID {
			return true
		}
	}
	return false
}

func (server *Server) pruneRoomPeerUDPEndpointsLocked(now time.Time) {
	for key, endpoint := range server.roomPeerUDPEndpoints {
		if now.Sub(endpoint.LastUpdated) > roomPeerUDPMode0EndpointLifetime {
			if roomPeerUDPPairSignedBindingCurrent(key, endpoint) {
				continue // Expired proof cannot route, but must not downgrade to legacy.
			}
			delete(server.roomPeerUDPEndpoints, key)
		}
	}
	// roomPeerUDPPresence is deliberately not time-pruned. Every consumer also
	// validates the UIN, PlayerID, room membership and current live TCP session;
	// unregisterLiveSession removes it when the account really disconnects.
	// Authenticated recovery atomically replaces a changed endpoint; repeated
	// legacy Type-1 can only refresh the already registered source.
}

// transferRoomPeerUDPPresence preserves the native mode-1 socket and packet
// sequence through an authenticated hall connection continuation. A stale owner
// would otherwise make every packet targeting this player disappear forever.
// This is not a new login or NAT binding: unrelated registrations stay intact.
func (server *Server) transferRoomPeerUDPPresence(previous, current *connectionSession) {
	if previous == nil || current == nil || previous == current {
		return
	}
	uin := previous.liveUIN.Load()
	playerID := previous.routingPlayerID()
	if uin == 0 || current.liveUIN.Load() != uin || playerID == 0 ||
		current.routingPlayerID() != playerID ||
		remoteHost(previous.remoteAddress) != remoteHost(current.remoteAddress) {
		return
	}
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	presence, found := server.roomPeerUDPPresence[uin]
	if !found || presence.Session != previous || presence.PlayerID != playerID {
		return
	}
	presence.Session = current
	server.roomPeerUDPPresence[uin] = presence
}

func (server *Server) clearRoomPeerUDPIdentity(uin uint32) {
	if uin == 0 {
		return
	}
	senderMutex := server.roomPeerUDPSenderMutex(uin)
	senderMutex.Lock()
	defer senderMutex.Unlock()
	server.clearUDPRendezvousIdentity(uin)
	server.roomPeerUDPMu.Lock()
	delete(server.roomPeerUDPPresence, uin)
	if sequence := server.roomPeerUDPSequences[uin]; sequence != nil {
		sequence.Active = false
		sequence.NativeInitialized = false
		sequence.Recent = nil
		sequence.RecentOrder = nil
	}
	for key := range server.roomPeerUDPEndpoints {
		if key.UIN == uin || key.TargetUIN == uin {
			delete(server.roomPeerUDPEndpoints, key)
		}
	}
	for key := range server.roomPeerRelayStats {
		if key.SenderUIN == uin {
			delete(server.roomPeerRelayStats, key)
		}
	}
	server.roomPeerUDPMu.Unlock()
}

func cloneUDPAddr(address *net.UDPAddr) *net.UDPAddr {
	if address == nil {
		return nil
	}
	clone := *address
	clone.IP = append(net.IP(nil), address.IP...)
	return &clone
}

func observedLegacyUDPEndpoint(address *net.UDPAddr) (game.LegacyUDPEndpoint, error) {
	var endpoint game.LegacyUDPEndpoint
	if address == nil || address.Port <= 0 || address.Port > 65535 {
		return endpoint, fmt.Errorf("observed UDP endpoint is absent or has invalid port")
	}
	ipv4 := address.IP.To4()
	if ipv4 == nil {
		return endpoint, fmt.Errorf("observed UDP endpoint %s is not IPv4", address)
	}
	copy(endpoint.IPv4[:], ipv4)
	endpoint.Port = uint16(address.Port)
	return endpoint, nil
}

func sameLegacyUDPEndpoint(address *net.UDPAddr, endpoint game.LegacyUDPEndpoint) bool {
	if address == nil || address.Port != int(endpoint.Port) {
		return false
	}
	ipv4 := address.IP.To4()
	return ipv4 != nil && [4]byte(ipv4) == endpoint.IPv4
}
