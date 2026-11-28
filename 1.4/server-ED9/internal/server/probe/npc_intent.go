package probe

import (
	"crypto/rand"
	"encoding/binary"
	"net"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const npcIntentCapacity = 4096
const npcIntentLease = 2 * time.Second

type npcIntentCapability struct {
	owner                  *connectionSession
	security               *adventureLoginSecurity
	endpoint               roomPeerUDPEndpoint
	room                   uint16
	game, active, host     uint32
	nonce, generation      uint64
	touched, hello, window time.Time
	packets, bytes         uint32
}
type npcIntentRegistry struct {
	mu     sync.Mutex
	caps   map[uint32]*npcIntentCapability
	pruned time.Time
}

func (c *npcIntentCapability) current(now time.Time) bool {
	return now.Sub(c.touched) < npcIntentLease && c.owner.liveUIN.Load() != 0 && c.owner.liveRoomID.Load() == uint32(c.room) &&
		c.owner.routingPlayerID() == c.endpoint.PlayerID && !c.owner.transportClosed.Load() && !c.owner.moderationKicked.Load() &&
		c.owner.adventureSecurity.Load() == c.security
}

// Only an already authenticated, confirmed QQTPPP endpoint may opt in. This
// sideband never calls native handlers, mutates a room, or awards anything.
func (s *Server) handleNPCIntent(conn *net.UDPConn, remote *net.UDPAddr, data []byte) {
	if !s.config.EnableNPCIntent || conn == nil || remote == nil {
		return
	}
	p, err := game.DecodeNPCIntent(data)
	if err != nil || p.Kind != game.NPCIntentHello && p.Kind != game.NPCIntentSnapshot {
		return
	}
	s.roomPeerUDPMu.Lock()
	endpoint, found := s.roomPeerUDPPresence[p.UIN]
	s.roomPeerUDPMu.Unlock()
	if !found || endpoint.Session == nil || endpoint.PlayerID != p.PlayerID || endpoint.Connection != conn || endpoint.Address == nil ||
		!endpoint.Address.IP.Equal(remote.IP) || endpoint.Address.Port != remote.Port {
		return
	}
	owner := endpoint.Session
	if owner.liveUIN.Load() != p.UIN || owner.routingPlayerID() != p.PlayerID || owner.transportClosed.Load() || owner.moderationKicked.Load() {
		return
	}
	security := owner.adventureSecurity.Load()
	if security == nil || security.replay == nil || security.identity != p.Identity {
		return
	}
	p, err = security.replay.OpenNPCIntent(data)
	if err != nil {
		return
	}
	// Never invert session.mu against the UDP sender/room actor lock.
	stage := compressionStage(owner)
	roomID := uint16(owner.liveRoomID.Load())
	state, ok := s.worldState().Room(roomID)
	if !ok || stage != p.GameID || stage == 0 {
		return
	}
	snapshot := state.Snapshot()
	if snapshot.Settings.GameType != roomstate.GameTypeAdventure || snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 ||
		!snapshotHasRoomPeer(snapshot, p.PlayerID) {
		return
	}
	// The room owner and the elected in-scene arbitrator are different roles.
	// In particular a departure/next-stage handoff must revoke the old source
	// even when the preparing-room ownership projection has not caught up.
	battle, err := s.adventureBattle(snapshot.ActiveGameID)
	if err != nil {
		return
	}
	authorityStage, hostID, available := battle.TryNativeAuthority()
	if !available || authorityStage != stage || !snapshotHasRoomPeer(snapshot, hostID) {
		return
	}
	now := time.Now()
	registry := &s.npcIntents
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.pruned.IsZero() || now.Sub(registry.pruned) >= time.Second {
		registry.pruned = now
		for uin, c := range registry.caps {
			if !c.current(now) {
				delete(registry.caps, uin)
			}
		}
	}
	if owner.liveUIN.Load() != p.UIN || owner.liveRoomID.Load() != uint32(roomID) || owner.adventureSecurity.Load() != security || compressionStage(owner) != stage {
		return
	}
	c := registry.caps[p.UIN]
	if p.Kind == game.NPCIntentHello {
		nonce := binary.BigEndian.Uint64(p.Payload)
		same := c != nil && c.owner == owner && c.security == security && c.room == roomID && c.game == stage && c.active == snapshot.ActiveGameID &&
			c.host == uint32(hostID) && c.nonce == nonce && sameCompressionEndpoint(c.endpoint, endpoint)
		if same && now.Sub(c.hello) < 200*time.Millisecond {
			return
		}
		if !security.replay.AcceptNPCIntentCounter(p.Identity, p.Counter) {
			return
		}
		if !same {
			if len(registry.caps) >= npcIntentCapacity && c == nil {
				return
			}
			c = &npcIntentCapability{owner: owner, security: security, endpoint: endpoint, room: roomID, game: stage, active: snapshot.ActiveGameID, host: uint32(hostID), nonce: nonce}
			if p.PlayerID == hostID {
				var seed [8]byte
				if _, err := rand.Read(seed[:]); err != nil {
					return
				}
				c.generation = binary.BigEndian.Uint64(seed[:])
				if c.generation == 0 {
					return
				}
			}
			if registry.caps == nil {
				registry.caps = make(map[uint32]*npcIntentCapability)
			}
			registry.caps[p.UIN] = c
		}
		c.touched, c.hello = now, now
		var host *npcIntentCapability
		for _, candidate := range registry.caps {
			if candidate.room == roomID && candidate.game == stage && candidate.active == snapshot.ActiveGameID && candidate.host == uint32(hostID) && candidate.endpoint.PlayerID == hostID && candidate.current(now) && compressionStage(candidate.owner) == stage {
				host = candidate
				break
			}
		}
		if host == nil || host.generation == 0 {
			return
		}
		for _, recipient := range registry.caps {
			if recipient.room != roomID || recipient.game != stage || recipient.active != snapshot.ActiveGameID || recipient.host != uint32(hostID) || !recipient.current(now) ||
				!snapshotHasRoomPeer(snapshot, recipient.endpoint.PlayerID) || compressionStage(recipient.owner) != stage {
				continue
			}
			// Also rebind peers after the host renews its real scene/socket nonce.
			if recipient != c && c != host {
				continue
			}
			recipient.generation = host.generation
			response := game.PeerTransportPacket{Kind: game.NPCIntentBind, Identity: recipient.security.identity, UIN: recipient.owner.liveUIN.Load(), PeerUIN: host.owner.liveUIN.Load(),
				PlayerID: recipient.endpoint.PlayerID, RoomID: roomID, GameID: stage, Generation: host.generation, Payload: make([]byte, 16)}
			binary.BigEndian.PutUint64(response.Payload, recipient.nonce)
			binary.BigEndian.PutUint32(response.Payload[8:], host.owner.liveUIN.Load())
			binary.BigEndian.PutUint16(response.Payload[12:], host.endpoint.PlayerID)
			binary.BigEndian.PutUint16(response.Payload[14:], game.NPCIntentFreshMS)
			if wire, err := recipient.security.replay.SealNPCIntent(response); err == nil {
				s.writePeerDirectControl(recipient.endpoint, wire)
			}
		}
		return
	}
	if c == nil || c.owner != owner || c.security != security || c.endpoint.PlayerID != hostID || c.host != uint32(hostID) || !c.current(now) ||
		c.room != p.RoomID || c.game != p.GameID || c.active != snapshot.ActiveGameID || c.generation != p.Generation || p.PeerUIN != 0 || !sameCompressionEndpoint(c.endpoint, endpoint) {
		return
	}
	if !security.replay.AcceptNPCIntentCounter(p.Identity, p.Counter) {
		return
	}
	if c.window.IsZero() || now.Sub(c.window) >= time.Second {
		c.window = now
		c.packets = 0
		c.bytes = 0
	}
	c.packets++
	c.bytes += uint32(len(data))
	if c.packets > 64 || c.bytes > 64*game.NPCIntentMaxSize {
		return
	}
	for _, recipient := range registry.caps {
		if recipient == c || recipient.room != c.room || recipient.game != c.game || recipient.active != c.active || recipient.generation != c.generation ||
			recipient.host != c.host || !recipient.current(now) || !snapshotHasRoomPeer(snapshot, recipient.endpoint.PlayerID) || compressionStage(recipient.owner) != stage {
			continue
		}
		// A capability cannot move an endpoint, survive a leave or follow a
		// replaced login, even if both players share one public address.
		s.roomPeerUDPMu.Lock()
		actual, exists := s.roomPeerUDPPresence[recipient.owner.liveUIN.Load()]
		s.roomPeerUDPMu.Unlock()
		if !exists || !sameCompressionEndpoint(actual, recipient.endpoint) {
			continue
		}
		response := game.PeerTransportPacket{Kind: game.NPCIntentSnapshot, Identity: recipient.security.identity, UIN: recipient.owner.liveUIN.Load(), PeerUIN: p.UIN,
			PlayerID: recipient.endpoint.PlayerID, RoomID: c.room, GameID: c.game, Generation: c.generation, Payload: p.Payload}
		if wire, err := recipient.security.replay.SealNPCIntent(response); err == nil {
			s.writePeerDirectControl(recipient.endpoint, wire)
		}
	}
}
