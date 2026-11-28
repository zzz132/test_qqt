package probe

import (
	"fmt"
	"net"
	"time"

	"qqtang/internal/protocol/game"
)

// handleUDPRendezvousRecovery proves one mode-0 socket against its current
// password identity. It does not register presence, reset gameplay sequences,
// negotiate compression or enable the separate direct-peer transport.
func (server *Server) handleUDPRendezvousRecovery(connection *net.UDPConn, listener, id, local string, remote *net.UDPAddr, data []byte) {
	if connection == nil || remote == nil {
		return
	}
	p, err := game.DecodeUDPRendezvousRecovery(data)
	if err != nil {
		return
	}
	sender, err := server.qqt1AuthenticatedUDPRecoverySender(p.UDPRecoveryPacket)
	if err != nil {
		return
	}
	mutex := server.roomPeerUDPSenderMutex(p.UIN)
	mutex.Lock()
	defer mutex.Unlock()
	request := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPRoomPeerType, UIN: p.UIN, PlayerID: p.PlayerID},
		RoomPeer: &game.LegacyUDPRoomPeerPayload{TargetUIN: p.TargetUIN, TargetPlayerID: p.TargetPlayerID}}
	validation, err := server.resolveRoomPeerUDPParticipants(request)
	if err != nil || validation.Sender != sender {
		return
	}
	target := validation.Target
	security, targetSecurity := sender.adventureSecurity.Load(), target.adventureSecurity.Load()
	if security == nil || security.identity != p.Identity || targetSecurity == nil ||
		!targetSecurity.replay.UDPRecoveryIdentityActive(targetSecurity.identity) {
		return
	}
	senderEpoch, targetEpoch := sender.udpRendezvousRoomEpoch.Load(), target.udpRendezvousRoomEpoch.Load()
	context := fmt.Sprintf("%d|%p|%p|%p|%p|%d|%d|%q|%q|%x|%x", validation.RoomID, sender, target, security, targetSecurity,
		senderEpoch, targetEpoch, sender.connectionID, target.connectionID, security.identity, targetSecurity.identity)
	endpoint := fmt.Sprintf("%p|%s|%s", connection, local, remote.String())
	now := time.Now()
	changed := false
	response, accepted, err := security.replay.RecoverUDPRendezvous(data, endpoint, context, now, func(proved game.UDPRendezvousRecoveryPacket) bool {
		// Registry/room membership was resolved immediately above. These atomic
		// ownership checks close transitions while the login proof was verified.
		// Never acquire another login replay mutex in this callback: opposite
		// peers can complete their independent flights concurrently.
		if sender.moderationKicked.Load() || sender.transportClosed.Load() || target.moderationKicked.Load() || target.transportClosed.Load() ||
			sender.liveUIN.Load() != proved.UIN || sender.routingPlayerID() != proved.PlayerID ||
			target.liveUIN.Load() != proved.TargetUIN || target.routingPlayerID() != proved.TargetPlayerID ||
			sender.liveRoomID.Load() != uint32(validation.RoomID) || target.liveRoomID.Load() != uint32(validation.RoomID) ||
			sender.adventureSecurity.Load() != security || target.adventureSecurity.Load() != targetSecurity ||
			sender.udpRendezvousRoomEpoch.Load() != senderEpoch || target.udpRendezvousRoomEpoch.Load() != targetEpoch {
			return false
		}
		key := roomPeerUDPKey{RoomID: validation.RoomID, UIN: proved.UIN, TargetUIN: proved.TargetUIN}
		server.roomPeerUDPMu.Lock()
		defer server.roomPeerUDPMu.Unlock()
		if server.roomPeerUDPEndpoints == nil {
			server.roomPeerUDPEndpoints = make(map[roomPeerUDPKey]roomPeerUDPEndpoint)
		}
		previous, found := server.roomPeerUDPEndpoints[key]
		changed = !found || previous.Connection != connection || !roomPeerUDPEndpointAddressMatches(previous, remote) ||
			previous.Session != sender || previous.TargetSession != target || previous.RecoverySecurity != security || previous.TargetSecurity != targetSecurity
		server.roomPeerUDPEndpoints[key] = roomPeerUDPEndpoint{PlayerID: proved.PlayerID, TargetPlayerID: proved.TargetPlayerID,
			Address: cloneUDPAddr(remote), Connection: connection, Session: sender, TargetSession: target,
			RecoverySecurity: security, TargetSecurity: targetSecurity, SenderRoomEpoch: senderEpoch, TargetRoomEpoch: targetEpoch,
			Local: local, Listener: listener, LastUpdated: now}
		return true
	})
	if err != nil {
		return
	} // Unauthenticated traffic cannot create log amplification.
	if len(response) != 0 {
		_, _ = connection.WriteToUDP(response, remote)
	}
	if accepted && changed {
		server.log(logEvent{Level: "info", Event: "room_peer_udp_pair_endpoint_confirmed", ConnectionID: id,
			AccountID: fmt.Sprint(p.UIN), TargetAccountID: fmt.Sprint(p.TargetUIN), RoomID: fmt.Sprint(validation.RoomID),
			Network: "udp", LocalAddress: local, RemoteAddress: remote.String(), Result: "authenticated_mode0_return_path"})
	}
}

// Called by account-state cleanup before taking roomPeerUDPMu. Copy identities
// under the registry lock, then release it before any login replay mutex.
func (server *Server) clearUDPRendezvousIdentity(uin uint32) {
	if uin == 0 {
		return
	}
	type identity struct {
		security *adventureLoginSecurity
		own      bool
	}
	server.liveMu.RLock()
	identities := make([]identity, 0, len(server.liveSessions))
	for _, live := range server.liveSessions {
		if live != nil {
			if security := live.adventureSecurity.Load(); security != nil {
				identities = append(identities, identity{security: security, own: live.liveUIN.Load() == uin})
			}
		}
	}
	server.liveMu.RUnlock()
	for _, id := range identities {
		if id.own {
			id.security.replay.ClearUDPRendezvous(0)
		} else {
			id.security.replay.ClearUDPRendezvous(uin)
		}
	}
}
