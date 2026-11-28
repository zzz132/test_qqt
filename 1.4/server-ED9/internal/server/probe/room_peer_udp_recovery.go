package probe

import (
	"fmt"
	"net"
	"time"

	"qqtang/internal/protocol/game"
)

// This separate control exchange never enters QQTPPP's gameplay sequence or
// consumes a receiver ACK slot. The MAC key comes from password authentication.
func (server *Server) handleUDPRecovery(connection *net.UDPConn, listener, id, local string, remote *net.UDPAddr, data []byte) {
	if connection == nil || remote == nil {
		return
	}
	server.qqt1UDPRecovery.counts[qqt1QURReceived].Add(1)
	packet, err := game.DecodeUDPRecovery(data)
	if err != nil {
		server.qqt1UDPRecovery.counts[qqt1QURDecodeReject].Add(1)
		return
	}
	sender, err := server.qqt1AuthenticatedUDPRecoverySender(packet)
	if err != nil {
		server.recordQQT1QUROwnerReject(err)
		return
	}
	mutex := server.roomPeerUDPSenderMutex(packet.UIN)
	mutex.Lock()
	defer mutex.Unlock()
	sender, err = server.qqt1AuthenticatedUDPRecoverySender(packet)
	if err != nil {
		server.recordQQT1QUROwnerReject(err)
		return
	}
	security := sender.adventureSecurity.Load()
	if security == nil || security.identity != packet.Identity {
		server.qqt1UDPRecovery.counts[qqt1QURSecurityChanged].Add(1)
		return
	}
	now := time.Now()
	changed := false
	restarted := false
	response, accepted, err := security.replay.RecoverUDPEndpoint(data, local+"|"+remote.String(), now, func(p game.UDPRecoveryPacket, socketRestarted bool) bool {
		if sender.moderationKicked.Load() || sender.transportClosed.Load() || sender.liveUIN.Load() != p.UIN || sender.routingPlayerID() != p.PlayerID || sender.adventureSecurity.Load() != security {
			return false
		}
		server.roomPeerUDPMu.Lock()
		defer server.roomPeerUDPMu.Unlock()
		if server.roomPeerUDPPresence == nil {
			server.roomPeerUDPPresence = make(map[uint32]roomPeerUDPEndpoint)
		}
		previous, found := server.roomPeerUDPPresence[p.UIN]
		changed = !found || previous.Address == nil || previous.Address.String() != remote.String() || previous.Connection != connection
		restarted = socketRestarted
		// Heartbeats/NAT keep the native namespace. Only the signed client socket
		// epoch may restart its mapping, preserving the receiver high-water mark.
		// A truly new identity (cleared on disconnect) still creates its generation.
		if !found || socketRestarted {
			server.beginRoomPeerUDPSequenceGenerationLocked(p.UIN, 0)
		}
		previous.PlayerID, previous.Address, previous.Connection, previous.Session = p.PlayerID, cloneUDPAddr(remote), connection, sender
		previous.Local, previous.Listener, previous.LastUpdated = local, listener, now
		previous.RecoverySecurity = security
		server.roomPeerUDPPresence[p.UIN] = previous
		return true
	})
	if err != nil {
		server.qqt1UDPRecovery.counts[qqt1QURReplayReject].Add(1)
		return
	} // Untrusted probes do not create unbounded log traffic.
	if accepted {
		server.qqt1UDPRecovery.counts[qqt1QURConfirmCommitted].Add(1)
	}
	// This call is deliberately outside replay's commit callback/lock: codec
	// negotiation takes registry -> replay. A new socket may reuse the same port.
	if accepted && (changed || restarted) {
		server.revokeRoomPeerCompression(packet.UIN)
	}
	if len(response) != 0 {
		n, writeErr := connection.WriteToUDP(response, remote)
		if writeErr != nil || n != len(response) {
			server.qqt1UDPRecovery.counts[qqt1QURSendFailed].Add(1)
		} else if len(response) > 4 && response[4] == game.UDPRecoveryChallenge {
			server.qqt1UDPRecovery.counts[qqt1QURChallengeSent].Add(1)
		} else if len(response) > 4 && response[4] == game.UDPRecoveryAck {
			server.qqt1UDPRecovery.counts[qqt1QURAckSent].Add(1)
		}
	}
	if accepted && changed {
		server.log(logEvent{Level: "info", Event: "room_peer_udp_endpoint_confirmed", ConnectionID: id, AccountID: fmt.Sprint(packet.UIN), Network: "udp", LocalAddress: local, RemoteAddress: remote.String(), Result: "authenticated_return_path"})
	}
}
