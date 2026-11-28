package probe

import (
	"fmt"
	"net"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// A retained ENTER_ROOM response may have been built before another member's
// READY, but written after its notification. Bind a one-time correction to the
// original recipient and room instance; do not retain its old ready values.
type roomReadyReentryProjection struct {
	room       *roomstate.State
	instance   uint64
	roomEpoch  uint64
	roomID     uint16
	sectionID  uint16
	uin        uint32
	worldUIN   uint32
	playerID   uint16
	session    *connectionSession
	connection net.Conn
	id         string
	local      string
	remote     string
	template   []byte
}

// The entry dispatcher owns session.mu and the room actor here.
func (server *Server) captureRoomReadyReentry(session *connectionSession, roomID uint16, template []byte) *roomReadyReentryProjection {
	if session == nil || session.auxiliary || session.connection == nil || roomID == 0 {
		return nil
	}
	state, exists := server.worldState().Room(roomID)
	if !exists {
		return nil
	}
	snapshot := state.Snapshot()
	target := &roomReadyReentryProjection{
		room: state, instance: snapshot.Signup.Instance, roomEpoch: session.udpRendezvousRoomEpoch.Load(), roomID: roomID,
		sectionID: session.Profile.SectionID, uin: session.UIN, worldUIN: sessionWorldUIN(session),
		playerID: session.Profile.PlayerID, session: session, connection: session.connection,
		id: session.connectionID, local: session.localAddress, remote: session.remoteAddress,
		template: append([]byte(nil), template...),
	}
	if _, valid := target.current(server); !valid {
		return nil
	}
	return target
}

// Read only concurrent-safe routing/registry/world state. This is also the
// writer's validity check, so it must never take a session or sender mutex.
func (target *roomReadyReentryProjection) current(server *Server) (roomstate.Snapshot, bool) {
	if target == nil || target.session == nil || target.connection == nil || target.uin == 0 || target.worldUIN == 0 || target.instance == 0 ||
		target.session.transportClosed.Load() || target.session.moderationKicked.Load() ||
		target.session.liveUIN.Load() != target.uin || target.session.liveRoomID.Load() != uint32(target.roomID) ||
		target.session.livePlayerID.Load() != uint32(target.playerID) || target.session.liveSectionID.Load() != uint32(target.sectionID) ||
		// This existing routing epoch changes even when the same connection
		// leaves and later rejoins the same surviving room/seat.
		target.session.udpRendezvousRoomEpoch.Load() != target.roomEpoch {
		return roomstate.Snapshot{}, false
	}
	server.liveMu.RLock()
	registered := server.liveSessions[target.connection] == target.session && target.session.connection == target.connection
	server.liveMu.RUnlock()
	if !registered {
		return roomstate.Snapshot{}, false
	}
	state, exists := server.worldState().Room(target.roomID)
	if !exists || state != target.room {
		return roomstate.Snapshot{}, false
	}
	membership, snapshot, joined := server.worldState().PlayerRoom(target.worldUIN)
	if !joined || membership.RoomID != target.roomID || membership.PlayerID != target.playerID || membership.SectionID != target.sectionID ||
		snapshot.Signup.Instance != target.instance || snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		return roomstate.Snapshot{}, false
	}
	return snapshot, true
}

func (server *Server) projectRoomReadyAfterReentry(target *roomReadyReentryProjection) {
	if target == nil {
		return
	}
	if err := runRoomActor(server, target.roomID, "room-ready-reentry-projection", func() error {
		snapshot, valid := target.current(server)
		if !valid {
			return nil
		}
		section, err := server.worldState().Section(target.sectionID)
		if err != nil {
			return err
		}
		uins := make(map[uint16]uint32, len(snapshot.Members))
		for _, presence := range section.Snapshot(0).Players {
			if presence.RoomID == target.roomID {
				uins[presence.PlayerID] = presence.UIN
			}
		}
		// Prepare the bounded whole correction before enqueueing any of it.
		packets := make([][]byte, 0, len(snapshot.Members))
		for _, member := range snapshot.Members {
			uin := uins[member.PlayerID]
			if uin == 0 {
				return fmt.Errorf("ready projection member %d has no room account", member.PlayerID)
			}
			packet, err := game.BuildLocalReadyStateNotification(target.template, target.roomID, game.ReadyStateNotification{
				PlayerUIN: uin, PlayerID: member.PlayerID, Ready: member.Ready && member.PlayerID != snapshot.OwnerID,
			})
			if err != nil {
				return err
			}
			packets = append(packets, packet)
		}
		// Capture AND FIFO enqueue remain in the same actor turn as READY
		// mutations. A later READY must queue after this correction; an earlier
		// one is already reflected above. Queue acceptance is not client receipt.
		for _, packet := range packets {
			if !server.enqueueTCPIfCurrent(target.connection, target.id, target.local, target.remote, packet,
				"qqt_room_ready_reentry_projection", func() bool { _, valid := target.current(server); return valid }) {
				return fmt.Errorf("ready projection queue refused original recipient")
			}
		}
		return nil
	}); err != nil {
		server.log(logEvent{Level: "warn", Event: "room_ready_reentry_projection_failed", RoomID: fmt.Sprint(target.roomID), ErrorContext: err.Error()})
	}
}
