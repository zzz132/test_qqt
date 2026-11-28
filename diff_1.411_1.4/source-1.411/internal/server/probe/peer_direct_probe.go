package probe

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const peerDirectCapacity = 4096

type peerDirectCapability struct {
	owner    *connectionSession
	security *adventureLoginSecurity
	endpoint roomPeerUDPEndpoint
	roomID   uint16
	gameID   uint32
	counter  uint64
	touched  time.Time
	lastSent time.Time
}

type peerDirectPairKey struct{ host, peer uint32 }

type peerDirectProbeLink struct {
	sides      [2]*peerDirectCapability
	key        [32]byte
	nonces     [2][16]byte
	generation uint64
	expires    time.Time
	proved     [2]bool
	ready      bool
}

type peerDirectProbeRegistry struct {
	mu     sync.Mutex
	caps   map[uint32]*peerDirectCapability
	links  map[peerDirectPairKey]*peerDirectProbeLink
	pruned time.Time
}

// All production routes remain native relay. This stage proves each candidate
// independently; a ticket or even bilateral READY is not a gameplay bypass.
func (server *Server) handlePeerDirectProbe(connection *net.UDPConn, local string, remote *net.UDPAddr, data []byte) {
	if !server.config.EnableRoomPeerDirectProbe || connection == nil || remote == nil {
		return
	}
	packet, err := game.DecodePeerTransport(data)
	if err != nil || packet.Kind != game.PeerHello && packet.Kind != game.PeerProof {
		return // Reserved gameplay/audit kinds are not enabled by this option.
	}
	if packet.Kind == game.PeerHello && (len(packet.Payload) != 1 || packet.Payload[0] != game.PeerProbeOnly || packet.PeerUIN != 0 || packet.Generation != 0) {
		return
	}
	sender, err := server.validateLegacyUDPSender(game.LegacyUDPControlHeader{UIN: packet.UIN, PlayerID: packet.PlayerID}, remote)
	if err != nil || sender.transportClosed.Load() || sender.moderationKicked.Load() {
		return
	}
	security := sender.adventureSecurity.Load()
	if security == nil || security.identity != packet.Identity || security.replay == nil {
		return
	}
	packet, err = security.replay.OpenPeerTransport(data)
	if err != nil {
		return
	}
	roomID := uint16(sender.liveRoomID.Load())
	state, ok := server.worldState().Room(roomID)
	if !ok {
		return
	}
	snapshot := state.Snapshot()
	stage := peerDirectStage(sender)
	if snapshot.Settings.GameType != roomstate.GameTypeAdventure || snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 || stage == 0 ||
		!snapshotHasRoomPeer(snapshot, packet.PlayerID) || packet.RoomID != 0 && packet.RoomID != roomID || packet.GameID != 0 && packet.GameID != stage {
		return // Competitive/BossCoin/AI paths and non-game rooms stay unchanged.
	}
	server.roomPeerUDPMu.Lock()
	endpoint, found := server.roomPeerUDPPresence[packet.UIN]
	server.roomPeerUDPMu.Unlock()
	if !found || endpoint.Session != sender || endpoint.PlayerID != packet.PlayerID || endpoint.Connection != connection || endpoint.Address == nil || !endpoint.Address.IP.Equal(remote.IP) || endpoint.Address.Port != remote.Port {
		return // Includes same-IP accounts and unconfirmed NAT/socket changes.
	}
	now := time.Now()
	registry := &server.peerDirectProbes
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.pruneLocked(now)
	if sender.liveUIN.Load() != packet.UIN || sender.liveRoomID.Load() != uint32(roomID) || sender.routingPlayerID() != packet.PlayerID || sender.adventureSecurity.Load() != security || sender.transportClosed.Load() || sender.moderationKicked.Load() || peerDirectStage(sender) != stage {
		return
	}
	capability := registry.caps[packet.UIN]
	if packet.Kind == game.PeerHello {
		sameBinding := capability != nil && capability.owner == sender && capability.security == security && capability.roomID == roomID && capability.gameID == stage && samePeerDirectEndpoint(capability.endpoint, endpoint)
		if sameBinding && packet.Counter <= capability.counter {
			return // Old login/room/game/endpoint counters cannot renew a lease.
		}
		if sameBinding && now.Sub(capability.touched) < 500*time.Millisecond {
			return
		}
		if !security.replay.AcceptPeerTransportCounter(packet.Identity, packet.Counter) {
			return
		}
		if !sameBinding {
			if len(registry.caps) >= peerDirectCapacity && capability == nil {
				return
			}
			if registry.caps == nil {
				registry.caps = make(map[uint32]*peerDirectCapability)
			}
			capability = &peerDirectCapability{owner: sender, security: security, endpoint: endpoint, roomID: roomID, gameID: stage}
			registry.caps[packet.UIN] = capability
		}
		capability.counter, capability.touched = packet.Counter, now
		server.transportTraffic.record(now, trafficDirectControlUDP, transportLaneReport{InputPackets: 1, InputBytes: uint64(len(data))})
		server.offerPeerDirectCandidatesLocked(snapshot, capability, now)
		return
	}
	if capability == nil || capability.owner != sender || capability.security != security || capability.roomID != packet.RoomID || capability.gameID != packet.GameID || !samePeerDirectEndpoint(capability.endpoint, endpoint) || !server.peerDirectCapabilityCurrent(capability) || packet.Counter <= capability.counter {
		return
	}
	key := peerDirectPairKey{packet.UIN, packet.PeerUIN}
	link := registry.links[key]
	if link == nil {
		key = peerDirectPairKey{packet.PeerUIN, packet.UIN}
		link = registry.links[key]
	}
	if link == nil || !now.Before(link.expires) || packet.Generation != link.generation {
		return
	}
	side := 0
	if link.sides[1] == capability {
		side = 1
	} else if link.sides[0] != capability {
		return
	}
	other := link.sides[1-side]
	if link.sides[0].endpoint.PlayerID != snapshot.OwnerID || !snapshotHasRoomPeer(snapshot, other.endpoint.PlayerID) ||
		registry.caps[other.owner.liveUIN.Load()] != other || !server.peerDirectCapabilityCurrent(other) {
		clear(link.key[:])
		delete(registry.links, key)
		return
	}
	proof, err := game.OpenPeerTransport(packet.Payload, link.key[:])
	if err != nil || proof.Kind != game.PeerProbeAck || proof.UIN != packet.PeerUIN || proof.PeerUIN != packet.UIN || proof.Identity != other.security.identity || proof.PlayerID != other.endpoint.PlayerID ||
		proof.RoomID != roomID || proof.GameID != stage || proof.Generation != link.generation || len(proof.Payload) != 32 ||
		!hmac.Equal(proof.Payload[:16], link.nonces[side][:]) || !hmac.Equal(proof.Payload[16:], link.nonces[1-side][:]) {
		return
	}
	if !security.replay.AcceptPeerTransportCounter(packet.Identity, packet.Counter) {
		return
	}
	capability.counter, capability.touched = packet.Counter, now
	link.proved[side] = true
	server.transportTraffic.record(now, trafficDirectControlUDP, transportLaneReport{InputPackets: 1, InputBytes: uint64(len(data))})
	if !link.proved[0] || !link.proved[1] {
		return
	}
	for index, recipient := range link.sides {
		response := recipient.responsePacket(game.PeerReady, link.sides[1-index].owner.liveUIN.Load(), link.generation)
		response.Payload = []byte{game.PeerProbeOnly}
		if sealed, sealErr := recipient.security.replay.SealPeerTransport(response); sealErr == nil {
			server.writePeerDirectControl(recipient.endpoint, sealed)
		}
	}
	if !link.ready {
		link.ready = true
		server.log(logEvent{Level: "info", Event: "peer_direct_probe_ready", RoomID: fmt.Sprint(roomID), GameID: stage,
			AccountID: fmt.Sprint(link.sides[0].owner.liveUIN.Load()), TargetAccountID: fmt.Sprint(link.sides[1].owner.liveUIN.Load()), Result: "bilateral_authenticated_probe_only_native_relay_unchanged"})
	}
}

func (capability *peerDirectCapability) responsePacket(kind byte, peer uint32, generation uint64) game.PeerTransportPacket {
	return game.PeerTransportPacket{Kind: kind, Identity: capability.security.identity, UIN: capability.owner.liveUIN.Load(), PeerUIN: peer,
		PlayerID: capability.endpoint.PlayerID, RoomID: capability.roomID, GameID: capability.gameID, Generation: generation}
}

func (registry *peerDirectProbeRegistry) pruneLocked(now time.Time) {
	if !registry.pruned.IsZero() && now.Sub(registry.pruned) < time.Second {
		return
	}
	registry.pruned = now
	for uin, capability := range registry.caps {
		if now.Sub(capability.touched) >= 30*time.Second || capability.owner.liveUIN.Load() != uin || capability.owner.liveRoomID.Load() != uint32(capability.roomID) || capability.owner.adventureSecurity.Load() != capability.security || capability.owner.transportClosed.Load() || peerDirectStage(capability.owner) != capability.gameID {
			delete(registry.caps, uin)
		}
	}
	for key, link := range registry.links {
		if !now.Before(link.expires) || registry.caps[key.host] != link.sides[0] || registry.caps[key.peer] != link.sides[1] {
			clear(link.key[:])
			delete(registry.links, key)
		}
	}
}

func (server *Server) offerPeerDirectCandidatesLocked(snapshot roomstate.Snapshot, touched *peerDirectCapability, now time.Time) {
	registry := &server.peerDirectProbes
	var host *peerDirectCapability
	for _, candidate := range registry.caps {
		if candidate.roomID == touched.roomID && candidate.gameID == touched.gameID && candidate.endpoint.PlayerID == snapshot.OwnerID && server.peerDirectCapabilityCurrent(candidate) {
			host = candidate
			break
		}
	}
	if host == nil {
		return
	}
	for _, peer := range registry.caps {
		if peer == host || peer.roomID != host.roomID || peer.gameID != host.gameID || !snapshotHasRoomPeer(snapshot, peer.endpoint.PlayerID) || !server.peerDirectCapabilityCurrent(peer) {
			continue
		}
		key := peerDirectPairKey{host.owner.liveUIN.Load(), peer.owner.liveUIN.Load()}
		link := registry.links[key]
		if link == nil || link.sides[0] != host || link.sides[1] != peer || !now.Before(link.expires) {
			if len(registry.links) >= peerDirectCapacity && link == nil {
				continue
			}
			if registry.links == nil {
				registry.links = make(map[peerDirectPairKey]*peerDirectProbeLink)
			}
			if link != nil {
				clear(link.key[:])
			}
			link = &peerDirectProbeLink{sides: [2]*peerDirectCapability{host, peer}, expires: now.Add(15 * time.Second)}
			var generation [8]byte
			if _, err := rand.Read(generation[:]); err != nil {
				continue
			}
			link.generation = binary.BigEndian.Uint64(generation[:])
			if link.generation == 0 {
				continue
			}
			if _, err := rand.Read(link.key[:]); err != nil {
				continue
			}
			if _, err := rand.Read(link.nonces[0][:]); err != nil {
				continue
			}
			if _, err := rand.Read(link.nonces[1][:]); err != nil {
				continue
			}
			registry.links[key] = link
		}
		for side, recipient := range link.sides {
			if recipient != touched && now.Sub(recipient.lastSent) < time.Second {
				continue
			}
			other := link.sides[1-side]
			endpoint, err := observedLegacyUDPEndpoint(other.endpoint.Address)
			if err != nil {
				continue
			}
			offer := game.DirectPeerOffer{Identity: other.security.identity, PlayerID: other.endpoint.PlayerID, Endpoint: endpoint, ExpiresUnix: uint64(link.expires.Unix()),
				Key: link.key, LocalNonce: link.nonces[side], RemoteNonce: link.nonces[1-side], Mode: game.PeerProbeOnly}
			packet := recipient.responsePacket(game.PeerOffer, other.owner.liveUIN.Load(), link.generation)
			if sealed, sealErr := recipient.security.replay.EncryptDirectPeerOffer(packet, offer); sealErr == nil {
				server.writePeerDirectControl(recipient.endpoint, sealed)
				recipient.lastSent = now
			}
		}
	}
}

// CurrentStageGameID belongs to session.mu, unlike the atomic routing fields.
// Probe callbacks run on the independent UDP reader, not the TCP room actor.
func peerDirectStage(owner *connectionSession) uint32 {
	owner.mu.Lock()
	defer owner.mu.Unlock()
	return owner.gameplayGameID()
}

func (server *Server) peerDirectCapabilityCurrent(capability *peerDirectCapability) bool {
	owner := capability.owner
	if owner.liveRoomID.Load() != uint32(capability.roomID) || owner.routingPlayerID() != capability.endpoint.PlayerID || owner.adventureSecurity.Load() != capability.security ||
		owner.transportClosed.Load() || owner.moderationKicked.Load() || peerDirectStage(owner) != capability.gameID {
		return false
	}
	server.roomPeerUDPMu.Lock()
	current, ok := server.roomPeerUDPPresence[owner.liveUIN.Load()]
	server.roomPeerUDPMu.Unlock()
	return ok && current.Session == owner && samePeerDirectEndpoint(current, capability.endpoint)
}

// The server socket is part of the authenticated route, even when recovery
// leaves the player's address unchanged. Old offers/proofs must not renew it.
func samePeerDirectEndpoint(a, b roomPeerUDPEndpoint) bool {
	return a.Session != nil && a.Session == b.Session && a.PlayerID == b.PlayerID &&
		a.Connection != nil && a.Connection == b.Connection && a.Address != nil && b.Address != nil &&
		a.Address.IP.Equal(b.Address.IP) && a.Address.Port == b.Address.Port && a.Address.Zone == b.Address.Zone
}

func (server *Server) writePeerDirectControl(endpoint roomPeerUDPEndpoint, data []byte) {
	n, err := endpoint.Connection.WriteToUDP(data, endpoint.Address)
	delta := transportLaneReport{}
	if n > 0 && n <= len(data) {
		delta.OutputWrites, delta.OutputBytes = 1, uint64(n)
	}
	if err != nil || n != len(data) {
		delta.WriteErrors = 1
	}
	server.transportTraffic.record(time.Now(), trafficDirectControlUDP, delta)
}
