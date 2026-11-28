package probe

import (
	"fmt"
	"sync"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
)

// A start belongs to one incarnation of a room and one frozen set of live
// connections. A player ID alone is not an identity: seats/IDs can be reused
// before a delayed socket write or post-write callback gets to run.
type matchStartDelivery struct {
	roomID     uint16
	gameID     uint32
	room       *roomstate.State
	adventure  *match.AdventureBattle
	stage      uint64
	recipients map[*connectionSession]matchStartRecipient
	gate       *matchStartGate
}

type matchStartRecipient struct {
	uin       uint32
	playerID  uint32
	roomEpoch uint64
	spectator bool
}

// Called during start preparation on the room actor, with the owner locked.
// Other sessions are identified only through their published routing atomics.
func (server *Server) captureMatchStartDelivery(owner *connectionSession) *matchStartDelivery {
	state, _ := server.worldState().Room(owner.RoomID)
	start := &matchStartDelivery{roomID: owner.RoomID, gameID: owner.CurrentGameID,
		room: state, recipients: make(map[*connectionSession]matchStartRecipient)}
	if state == nil {
		return start
	}
	if battle, err := server.adventureBattle(start.gameID); err == nil {
		start.adventure = battle
		start.stage, _ = battle.StageClock()
	}
	players := make(map[uint16]bool)
	for _, member := range state.Snapshot().Members {
		players[member.PlayerID] = true
	}
	server.liveMu.RLock()
	for _, session := range server.liveSessions {
		watching := session.spectatingRoomID.Load() == uint32(start.roomID)
		inRoom := session.liveRoomID.Load() == uint32(start.roomID) && players[uint16(session.livePlayerID.Load())]
		if session.liveUIN.Load() != 0 && (inRoom || watching) {
			start.recipients[session] = matchStartRecipient{uin: session.liveUIN.Load(),
				playerID: session.livePlayerID.Load(), roomEpoch: session.udpRendezvousRoomEpoch.Load(), spectator: !inRoom}
		}
	}
	server.liveMu.RUnlock()
	return start
}

func (start *matchStartDelivery) current(server *Server) bool {
	if start == nil || start.room == nil || start.gameID == 0 {
		return false
	}
	state, exists := server.worldState().Room(start.roomID)
	if !exists || state != start.room {
		return false
	}
	snapshot := state.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID != start.gameID {
		return false
	}
	if start.adventure != nil {
		battle, err := server.adventureBattle(start.gameID)
		if err != nil || battle != start.adventure {
			return false
		}
		stage, _ := battle.StageClock()
		return stage == start.stage
	}
	return true
}

func (start *matchStartDelivery) recipientCurrent(server *Server, session *connectionSession) bool {
	recipient, captured := start.recipients[session]
	if !captured || session.transportClosed.Load() || session.liveUIN.Load() != recipient.uin ||
		session.livePlayerID.Load() != recipient.playerID || session.udpRendezvousRoomEpoch.Load() != recipient.roomEpoch || !start.current(server) {
		return false
	}
	if recipient.spectator {
		return session.spectatingRoomID.Load() == uint32(start.roomID)
	}
	return session.liveRoomID.Load() == uint32(start.roomID)
}

// Callbacks re-enter the original room executor before checking and enqueuing
// work. No socket write is awaited on that executor or under a session lock.
// work must not recursively submit another command to the room executor.
func (start *matchStartDelivery) callback(server *Server, name string, work func()) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			if err := runRoomActor(server, start.roomID, name, func() error {
				if start.current(server) {
					work()
				}
				return nil
			}); err != nil {
				server.log(logEvent{Level: "warn", Event: "match_start_delivery_failed", RoomID: fmt.Sprint(start.roomID),
					GameID: start.gameID, Result: name, ErrorContext: err.Error()})
			}
		})
	}
}

// The queue checks the binding again immediately before writing, because a
// valid notification can also become obsolete while waiting behind a slow send.
func (start *matchStartDelivery) broadcast(server *Server, actorUIN uint32, result string, build func(*connectionSession, []byte) ([]byte, error)) {
	for recipient, identity := range start.recipients {
		if identity.uin == actorUIN || !start.recipientCurrent(server, recipient) {
			continue
		}
		template := recipient.packetTemplate()
		if len(template) == 0 {
			continue
		}
		packet, err := build(recipient, template)
		if err != nil {
			server.log(logEvent{Level: "error", Event: "match_start_notification_build_failed", RoomID: fmt.Sprint(start.roomID),
				GameID: start.gameID, Result: result, ErrorContext: err.Error()})
			continue
		}
		server.enqueueTCPIfCurrent(recipient.connection, recipient.connectionID, recipient.localAddress, recipient.remoteAddress,
			packet, result, func() bool { return start.recipientCurrent(server, recipient) })
	}
}
