package probe

import (
	"net"
	"time"
)

func roomPeerUDPEndpointAddressMatches(endpoint roomPeerUDPEndpoint, remote *net.UDPAddr) bool {
	return remote != nil && endpoint.Address != nil && endpoint.Address.IP.Equal(remote.IP) &&
		endpoint.Address.Port == remote.Port && endpoint.Address.Zone == remote.Zone
}

// Both ends of a directed mode-0 registration belong to the live sessions
// which validated it. Reusing a UIN, player number or room number is not enough
// to inherit a predecessor's socket. The virtual AI path keeps its separate
// legacy key (TargetUIN == 0) and does not enter this human-pair resolver.
func roomPeerUDPPairMatchesParticipants(key roomPeerUDPKey, endpoint roomPeerUDPEndpoint, validation roomPeerUDPValidation, now time.Time) bool {
	if key.RoomID == 0 || key.UIN == 0 || key.TargetUIN == 0 || validation.RoomID != key.RoomID ||
		validation.Sender == nil || validation.Target == nil ||
		endpoint.Session != validation.Sender || endpoint.TargetSession != validation.Target ||
		endpoint.Address == nil || endpoint.Connection == nil ||
		now.Sub(endpoint.LastUpdated) > roomPeerUDPMode0EndpointLifetime {
		return false
	}
	if !roomPeerUDPPairOwnersCurrent(key, endpoint) {
		return false
	}
	// A signed route must be re-proved after either password identity changes,
	// even if the TCP owner and temporary player numbers happen to be reused.
	if endpoint.RecoverySecurity != nil || endpoint.TargetSecurity != nil {
		return roomPeerUDPPairSecurityCurrent(endpoint)
	}
	return true
}

func roomPeerUDPPairOwnersCurrent(key roomPeerUDPKey, endpoint roomPeerUDPEndpoint) bool {
	if key.RoomID == 0 || key.UIN == 0 || key.TargetUIN == 0 || endpoint.Session == nil || endpoint.TargetSession == nil {
		return false
	}
	sender, target := endpoint.Session, endpoint.TargetSession
	if sender.moderationKicked.Load() || sender.transportClosed.Load() ||
		target.moderationKicked.Load() || target.transportClosed.Load() ||
		sender.liveUIN.Load() != key.UIN || target.liveUIN.Load() != key.TargetUIN ||
		sender.liveRoomID.Load() != uint32(key.RoomID) || target.liveRoomID.Load() != uint32(key.RoomID) ||
		sender.udpRendezvousRoomEpoch.Load() != endpoint.SenderRoomEpoch || target.udpRendezvousRoomEpoch.Load() != endpoint.TargetRoomEpoch ||
		sender.routingPlayerID() != endpoint.PlayerID || target.routingPlayerID() != endpoint.TargetPlayerID {
		return false
	}
	return true
}

// Keep the fact that this live pair negotiated signed recovery even after its
// forwarding lease expires. Otherwise expiry/pruning would let an old native
// packet on the TCP or mode-1 IP silently downgrade the pair and move it back.
// Only atomics/pointers are inspected here, so pruning can call this while
// holding roomPeerUDPMu without taking either login's replay mutex.
func roomPeerUDPPairSignedBindingCurrent(key roomPeerUDPKey, endpoint roomPeerUDPEndpoint) bool {
	return roomPeerUDPPairOwnersCurrent(key, endpoint) &&
		endpoint.RecoverySecurity != nil && endpoint.TargetSecurity != nil &&
		endpoint.Session.adventureSecurity.Load() == endpoint.RecoverySecurity &&
		endpoint.TargetSession.adventureSecurity.Load() == endpoint.TargetSecurity
}

func roomPeerUDPPairSecurityCurrent(endpoint roomPeerUDPEndpoint) bool {
	return endpoint.Session != nil && endpoint.TargetSession != nil &&
		endpoint.RecoverySecurity != nil && endpoint.TargetSecurity != nil &&
		endpoint.Session.adventureSecurity.Load() == endpoint.RecoverySecurity &&
		endpoint.TargetSession.adventureSecurity.Load() == endpoint.TargetSecurity &&
		endpoint.RecoverySecurity.replay.UDPRecoveryIdentityActive(endpoint.RecoverySecurity.identity) &&
		endpoint.TargetSecurity.replay.UDPRecoveryIdentityActive(endpoint.TargetSecurity.identity)
}

// QRV1 authorizes exactly the challenged socket and listener for one pair.
// In particular, neither a proved IP nor another pair's proof is a wildcard
// for a third egress or for an otherwise unregistered source port.
func roomPeerUDPPairProofMatches(key roomPeerUDPKey, endpoint roomPeerUDPEndpoint, validation roomPeerUDPValidation, connection *net.UDPConn, remote *net.UDPAddr, now time.Time) bool {
	return connection != nil && endpoint.Connection == connection &&
		roomPeerUDPEndpointAddressMatches(endpoint, remote) &&
		roomPeerUDPPairMatchesParticipants(key, endpoint, validation, now) &&
		roomPeerUDPPairSecurityCurrent(endpoint)
}
