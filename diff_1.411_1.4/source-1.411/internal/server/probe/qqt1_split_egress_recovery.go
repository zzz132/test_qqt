package probe

import (
	"fmt"
	"net"
	"qqtang/internal/protocol/game"
)

// qqt1AuthenticatedUDPRecoverySender locates the current password identity,
// without using the TCP egress IP as a precondition for a signed UDP challenge.
// This returns no legacy transport permission: RecoverUDPEndpoint still checks
// the MAC, counter, unpredictable challenge, listener and exact return address.
func (server *Server) qqt1AuthenticatedUDPRecoverySender(packet game.UDPRecoveryPacket) (*connectionSession, error) {
	if packet.UIN == 0 || packet.PlayerID == 0 {
		return nil, fmt.Errorf("UDP recovery identity is absent")
	}
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	var owner *connectionSession
	for _, live := range server.liveSessions {
		if live == nil || live.moderationKicked.Load() || live.transportClosed.Load() ||
			live.liveUIN.Load() != packet.UIN || live.routingPlayerID() != packet.PlayerID {
			continue
		}
		security := live.adventureSecurity.Load()
		if security == nil || security.identity != packet.Identity || !security.replay.UDPRecoveryIdentityActive(packet.Identity) {
			continue
		}
		if owner != nil && owner != live {
			return nil, fmt.Errorf("UDP recovery has ambiguous live ownership")
		}
		owner = live
	}
	if owner == nil {
		return nil, fmt.Errorf("UDP recovery has no matching live password identity")
	}
	return owner, nil
}

// qqt1UDPSourceMatches retains the original TCP-host compatibility rule. A
// second egress is usable only after its signed return-path exchange committed
// a mode-1 endpoint for this exact live owner and current login security object.
// Native mode-0 uses a separate port on that proved IP; mode-1 still checks its
// exact source port in resolveLegacyUDPMulticastTargets before forwarding.
func qqt1UDPSourceMatches(owner *connectionSession, presence roomPeerUDPEndpoint, uin uint32, source net.IP) bool {
	if owner == nil || source == nil || owner.moderationKicked.Load() || owner.transportClosed.Load() || owner.liveUIN.Load() != uin {
		return false
	}
	if remoteHost(owner.remoteAddress) == source.String() {
		return true
	}
	return presence.Session == owner && presence.PlayerID == owner.routingPlayerID() &&
		presence.RecoverySecurity != nil && owner.adventureSecurity.Load() == presence.RecoverySecurity &&
		presence.RecoverySecurity.replay.UDPRecoveryIdentityActive(presence.RecoverySecurity.identity) &&
		presence.Address != nil && presence.Address.IP.Equal(source)
}
