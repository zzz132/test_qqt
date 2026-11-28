package probe

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"qqtang/internal/protocol/game"
)

const matchStartLoadTimeout = 20 * time.Second

// Mutated only by the room actor. An ACK means the native game object and
// local actor exist, not that a TCP write or Python screen switch succeeded.
type matchStartGate struct {
	nonce          string
	owner          *connectionSession
	mapID, wireID  uint32
	deadline       time.Time
	loaded         map[*connectionSession]bool
	lastRetry      map[*connectionSession]time.Time
	begin          func(*connectionSession, []byte) ([]byte, error)
	activate       func()
	commit         func(*connectionSession) ([]inventoryAbsoluteRefresh, error)
	finished       bool
	rosterComplete bool
}

func (s *Server) roomSupportsMatchStart(owner *connectionSession) bool {
	state, err := s.sessionRoom(owner)
	if err != nil {
		return false
	}
	members := state.Snapshot().Members
	found := map[uint16]bool{}
	for _, peer := range s.liveRoomRoutingSessions(owner.RoomID) {
		if peer.auxiliary || peer.transportClosed.Load() || !peer.matchStartReady.Load() {
			return false
		}
		found[uint16(peer.livePlayerID.Load())] = true
	}
	for _, member := range members {
		if !found[member.PlayerID] {
			return false
		}
	}
	return len(members) > 0
}

func (start *matchStartDelivery) armGate(s *Server, owner *connectionSession, prepared preparedRoomMatchStart) ([]byte, error) {
	if prepared.commitEntry == nil {
		return nil, nil
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	begin, err := game.InspectLocalPacket(prepared.followUp)
	if err != nil {
		return nil, err
	}
	data, err := game.ParseLengthPrefixedGameBeginDataNetwork(begin.Payload)
	if err != nil {
		return nil, err
	}
	g := &matchStartGate{nonce: hex.EncodeToString(nonce[:]), owner: owner, mapID: data.MapID, wireID: data.GameID,
		deadline: time.Now().Add(matchStartLoadTimeout), loaded: make(map[*connectionSession]bool), lastRetry: make(map[*connectionSession]time.Time), commit: prepared.commitEntry}
	for peer, identity := range start.recipients {
		if !identity.spectator {
			g.loaded[peer] = false
		}
	}
	g.rosterComplete = start.room != nil && len(g.loaded) == len(start.room.Snapshot().Members)
	start.gate = g
	s.matchStarts.Store(start.gameID, start)
	packet := start.gatePacket(owner.packetTemplate(), "A")
	if len(packet) == 0 {
		return nil, fmt.Errorf("could not build scene confirmation control")
	}
	return packet, nil
}

func (start *matchStartDelivery) gatePacket(template []byte, kind string) []byte {
	g := start.gate
	packet, _ := game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_START1|%s|%s|%d|%d", kind, g.nonce, g.wireID, g.mapID))
	return packet
}

func (start *matchStartDelivery) gateSend(s *Server, peer *connectionSession, kind string) {
	packet := start.gatePacket(peer.packetTemplate(), kind)
	s.enqueueTCPIfCurrent(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, packet, "qqt_match_start_"+kind,
		func() bool { return start.recipientCurrent(s, peer) })
}

func (start *matchStartDelivery) watchGate(s *Server) {
	s.runAfter(time.Second, func() {
		err := runRoomActor(s, start.roomID, "match-start-load-watch", func() error {
			g := start.gate
			if g.finished {
				return nil
			}
			if !start.current(s) {
				s.matchStarts.Delete(start.gameID)
				g.finished = true
				return nil
			}
			if !g.rosterComplete {
				return start.cancelGate(s, nil, "participant_missing")
			}
			for peer := range g.loaded {
				if !start.recipientCurrent(s, peer) {
					return start.cancelGate(s, nil, "participant_left")
				}
			}
			if !time.Now().Before(g.deadline) {
				return start.cancelGate(s, nil, "load_timeout")
			}
			start.watchGate(s)
			return nil
		})
		if err != nil {
			s.log(logEvent{Level: "error", Event: "match_start_watch_failed", RoomID: fmt.Sprint(start.roomID), GameID: start.gameID, ErrorContext: err.Error()})
		}
	})
}

func (s *Server) handleMatchStartCommand(session *connectionSession, response []byte, args []string) protocolMessageResult {
	r := protocolMessageResult{handled: true, response: response, result: "qqt_match_start_rejected"}
	if s.validateMatchInputConnection(session) != nil || session.UIN == 0 {
		return r
	}
	if len(args) == 2 && args[1] == "hello" {
		session.matchStartReady.Store(true)
		r.result = "qqt_match_start_capability"
		return r
	}
	if len(args) != 5 || s.validateMatchInputRoomMembership(session) != nil {
		return r
	}
	wire, e1 := strconv.ParseUint(args[3], 10, 32)
	mapID, e2 := strconv.ParseUint(args[4], 10, 32)
	value, ok := s.matchStarts.Load(session.CurrentGameID)
	if !ok || e1 != nil || e2 != nil {
		return r
	}
	start := value.(*matchStartDelivery)
	g := start.gate
	if g == nil || g.finished || !g.rosterComplete || args[2] != g.nonce || uint32(wire) != g.wireID || uint32(mapID) != g.mapID || !start.recipientCurrent(s, session) {
		return r
	}
	if _, member := g.loaded[session]; !member {
		return r
	}
	if !time.Now().Before(g.deadline) {
		_ = start.cancelGate(s, session, "load_timeout")
		return r
	}
	switch args[1] {
	case "waiting":
		if g.loaded[session] || g.begin == nil || time.Since(g.lastRetry[session]) < time.Second {
			return r
		}
		g.lastRetry[session] = time.Now()
		packet, err := g.begin(session, session.packetTemplate())
		if err != nil {
			return r
		}
		// Retransmit only on an explicit authenticated 'still in room' report.
		// A loaded client keeps retrying its ACK, never GAME_BEGIN.
		s.enqueueTCPIfCurrent(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_match_start_begin_retry", func() bool { return start.recipientCurrent(s, session) })
	case "loaded":
		if !g.loaded[session] {
			s.log(logEvent{Level: "info", Event: "match_start_scene_confirmed", RoomID: fmt.Sprint(start.roomID), GameID: start.gameID, AccountID: fmt.Sprint(session.UIN), Result: fmt.Sprintf("player_%d", session.Profile.PlayerID)})
		}
		g.loaded[session] = true
		all := true
		for peer, loaded := range g.loaded {
			all = all && loaded && start.recipientCurrent(s, peer)
		}
		if all {
			start.gateSend(s, g.owner, "K")
		}
	case "commit":
		if session != g.owner {
			return r
		}
		for peer, loaded := range g.loaded {
			if !loaded || !start.recipientCurrent(s, peer) {
				return r
			}
		}
		// This command owns the actual owner's session lock and room actor.
		// Entry items are charged only after every scene has loaded.
		var refreshes []inventoryAbsoluteRefresh
		var err error
		if g.commit != nil {
			refreshes, err = g.commit(session)
		}
		if err != nil {
			_ = start.cancelGate(s, session, "entry_recheck_failed")
			return r
		}
		g.finished = true
		s.matchStarts.Delete(start.gameID)
		if battle, err := s.competitiveBattle(start.gameID); err == nil {
			battle.ConfirmSceneStart(time.Now())
		}
		if battle, err := s.adventureBattle(start.gameID); err == nil {
			battle.ConfirmSceneStart(time.Now())
		}
		if g.activate != nil {
			g.activate()
		}
		for peer := range start.recipients {
			start.gateSend(s, peer, "R")
		}
		s.sendInventoryAbsoluteRefreshes(refreshes)
		s.log(logEvent{Level: "info", Event: "match_start_released", RoomID: fmt.Sprint(start.roomID), GameID: start.gameID, Result: fmt.Sprintf("confirmed_players_%d", len(g.loaded))})
	default:
		return r
	}
	r.result = "qqt_match_start_" + args[1]
	return r
}

func (start *matchStartDelivery) cancelGate(s *Server, locked *connectionSession, reason string) error {
	g := start.gate
	if g.finished {
		return nil
	}
	// Cancel controls are queued while the old binding is current, then their
	// writer guard uses only the immutable room epoch, not the completed game.
	for peer, identity := range start.recipients {
		if g.nonce == "" {
			continue
		}
		packet := start.gatePacket(peer.packetTemplate(), "C")
		s.enqueueTCPIfCurrent(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, packet, "qqt_match_start_cancel", func() bool {
			inRoom := peer.liveRoomID.Load() == uint32(start.roomID)
			if identity.spectator {
				inRoom = peer.spectatingRoomID.Load() == uint32(start.roomID)
			}
			return !peer.transportClosed.Load() && peer.liveUIN.Load() == identity.uin && inRoom && peer.udpRendezvousRoomEpoch.Load() == identity.roomEpoch
		})
	}
	var account uint32
	for _, identity := range start.recipients {
		binding, snapshot, joined := s.worldState().PlayerRoom(identity.uin)
		// A closed socket can still own the World membership until departure
		// runs. Transport validity must not prevent authoritative cancellation.
		if !identity.spectator && joined && binding.RoomID == start.roomID && snapshot.ActiveGameID == start.gameID {
			account = identity.uin
			break
		}
	}
	if account == 0 && start.current(s) {
		return fmt.Errorf("loading match has no authoritative account for cancellation")
	}
	if account != 0 && start.current(s) {
		if _, err := s.worldState().CompleteMatch(account, start.gameID); err != nil {
			return err
		}
	}
	g.finished = true
	s.matchStarts.Delete(start.gameID)
	for peer, identity := range start.recipients {
		if identity.spectator {
			continue
		}
		projection := sessionProjection{kind: sessionProjectionCancelMatch, roomID: start.roomID, gameID: start.gameID}
		if peer == locked {
			peer.enqueueProjection(projection)
			peer.applyPendingProjections()
		} else {
			peer.applyOrEnqueueProjection(projection)
		}
		for _, member := range start.recipients {
			if member.spectator {
				continue
			}
			packet, _ := game.BuildLocalReadyStateNotification(peer.packetTemplate(), start.roomID, game.ReadyStateNotification{PlayerUIN: member.uin, PlayerID: uint16(member.playerID), Ready: false})
			s.enqueueTCPIfCurrent(peer.connection, peer.connectionID, peer.localAddress, peer.remoteAddress, packet, "qqt_match_start_reset_ready", func() bool {
				return peer.liveUIN.Load() == identity.uin && peer.liveRoomID.Load() == uint32(start.roomID) && peer.udpRendezvousRoomEpoch.Load() == identity.roomEpoch
			})
		}
	}
	s.removeCompetitiveBattle(start.gameID)
	s.removeAdventureBattle(start.gameID)
	s.broadcastRoomLobbyMutation(uint16(g.owner.liveSectionID.Load()), start.roomID, false, "qqt_room_start_cancelled")
	s.log(logEvent{Level: "warn", Event: "match_start_cancelled", RoomID: fmt.Sprint(start.roomID), GameID: start.gameID, Result: reason})
	return nil
}

func isMatchSceneControl(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	if !ok {
		return false
	}
	return len(command) > 12 && command[:12] == "match-start " || len(command) > 8 && command[:8] == "petrify "
}
