package probe

import (
	"errors"
	"fmt"
	"sync"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

const roomReadyOwnerTimeout = 60 * time.Second

// A deadline belongs to one exact preparing-room generation. Room IDs can be
// reused, so revision alone is insufficient; retain the State identity too.
type roomReadyDeadline struct {
	state    *roomstate.State
	revision uint64
	ownerID  uint16
	deadline time.Time
	timer    *time.Timer
}

func (pending *roomReadyDeadline) matches(state *roomstate.State, snapshot roomstate.Snapshot) bool {
	return pending != nil && pending.state == state && pending.revision == snapshot.Revision &&
		pending.ownerID == snapshot.OwnerID && roomAllPeersReady(snapshot)
}

type roomReadyTimeoutRegistry struct {
	mu      sync.Mutex
	closed  bool
	pending map[uint16]*roomReadyDeadline
}

func roomAllPeersReady(snapshot roomstate.Snapshot) bool {
	if snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 ||
		snapshot.OwnerID == 0 || len(snapshot.Members) < 2 || snapshot.Settings.GameType == roomstate.GameTypeChat {
		return false
	}
	ownerPresent := false
	for _, member := range snapshot.Members {
		if member.PlayerID == snapshot.OwnerID {
			ownerPresent = true
		} else if !member.Ready {
			return false
		}
	}
	return ownerPresent
}

func (registry *roomReadyTimeoutRegistry) cancel(roomID uint16) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if pending := registry.pending[roomID]; pending != nil {
		if pending.timer != nil {
			pending.timer.Stop()
		}
		delete(registry.pending, roomID)
	}
}

func (registry *roomReadyTimeoutRegistry) close() {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.closed = true
	for roomID, pending := range registry.pending {
		if pending.timer != nil {
			pending.timer.Stop()
		}
		delete(registry.pending, roomID)
	}
}

// Called inside the room executor, after the command's session lock is
// released. No timer callback or connection thread changes membership itself.
func (server *Server) refreshRoomReadyTimeout(roomID uint16) {
	if roomID == 0 {
		return
	}
	state, active := server.worldState().Room(roomID)
	if !active || state == nil {
		server.roomReadyTimeouts.cancel(roomID)
		return
	}
	snapshot := state.Snapshot()
	registry := &server.roomReadyTimeouts
	registry.mu.Lock()
	if registry.closed {
		registry.mu.Unlock()
		return
	}
	pending := registry.pending[roomID]
	unchanged := pending.matches(state, snapshot)
	registry.mu.Unlock()
	// Repeated READY and unrelated packets cannot postpone the same deadline.
	if unchanged {
		return
	}
	registry.cancel(roomID)
	if !roomAllPeersReady(snapshot) || !server.roomReadyStartable(state, snapshot) {
		return
	}
	pending = &roomReadyDeadline{state: state, revision: snapshot.Revision, ownerID: snapshot.OwnerID,
		deadline: time.Now().Add(roomReadyOwnerTimeout)}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.closed {
		return
	}
	if registry.pending == nil {
		registry.pending = make(map[uint16]*roomReadyDeadline)
	}
	registry.pending[roomID] = pending
	pending.timer = time.AfterFunc(time.Until(pending.deadline), func() {
		if err := runRoomActor(server, roomID, "ready-owner-timeout", func() error {
			return server.expireRoomReadyTimeout(roomID, pending, time.Now())
		}); err != nil && !errors.Is(err, errRoomActorShutdown) {
			server.log(logEvent{Level: "error", Event: "room_ready_timeout_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
		}
	})
}

// now is explicit for deterministic boundary tests. A stale callback never
// consumes a newer deadline, removes a replacement owner, or affects a game.
func (server *Server) expireRoomReadyTimeout(roomID uint16, pending *roomReadyDeadline, now time.Time) error {
	registry := &server.roomReadyTimeouts
	registry.mu.Lock()
	if registry.closed || pending == nil || registry.pending[roomID] != pending || now.Before(pending.deadline) {
		registry.mu.Unlock()
		return nil
	}
	delete(registry.pending, roomID)
	if pending.timer != nil {
		pending.timer.Stop()
	}
	registry.mu.Unlock()
	state, active := server.worldState().Room(roomID)
	if !active || state == nil {
		return nil
	}
	snapshot := state.Snapshot()
	if !pending.matches(state, snapshot) || !server.roomReadyStartable(state, snapshot) {
		return nil
	}
	return server.removeReadyTimeoutOwner(snapshot)
}

// This is a server-owned readiness policy, not an impersonated staff kick.
// It only removes the idle host from the preparing room; their connection and
// account remain active. World.LeaveRoom retains the ordinary successor rule.
func (server *Server) removeReadyTimeoutOwner(snapshot roomstate.Snapshot) error {
	roomID := snapshot.RoomID
	target := server.liveRoomSessionForPlayer(roomID, snapshot.OwnerID)
	if target == nil || target.liveRoomID.Load() != uint32(roomID) || target.routingPlayerID() != snapshot.OwnerID {
		return nil
	}
	uin := target.liveUIN.Load()
	if uin == 0 {
		return nil
	}
	membership, current, joined := server.worldState().PlayerRoom(uin)
	if !joined || membership.RoomID != roomID || membership.PlayerID != snapshot.OwnerID ||
		current.Revision != snapshot.Revision || current.OwnerID != snapshot.OwnerID || !roomAllPeersReady(current) {
		return nil
	}
	template := target.packetTemplate()
	if len(template) == 0 {
		return nil
	}
	kicked, err := game.BuildLocalKickOffRoomNotification(template, roomID, game.KickOffRoomNotification{
		RoomID: roomID, PlayerUIN: uin,
	})
	if err != nil {
		return err
	}
	// Validate both mandatory target packet builders before committing the
	// membership change. The real successor is filled from World afterward.
	if _, err = game.BuildLocalLeaveRoomNotification(template, roomID, game.LeaveRoomNotification{
		PlayerID: snapshot.OwnerID, NewRoomOwnerID: snapshot.OwnerID, MapID: selectedRoomMapID(snapshot),
	}); err != nil {
		return err
	}
	sectionID := uint16(target.liveSectionID.Load())
	departure, err := server.worldState().LeaveRoom(uin, roomstate.LeaveKicked)
	if err != nil {
		return err
	}
	ownerID, err := server.currentRoomOwnerAfterDeparture(roomID, departure)
	if err != nil {
		return err
	}
	notification := game.LeaveRoomNotification{PlayerID: snapshot.OwnerID, NewRoomOwnerID: ownerID,
		MapID: selectedRoomMapID(snapshot)}
	// Retire all authenticated projections for this same account, as the
	// membership transaction is account-scoped rather than socket-scoped.
	for _, session := range server.liveRoomRoutingSessions(roomID) {
		if session.liveUIN.Load() == uin {
			session.publishLiveRoomID(0)
			session.applyOrEnqueueProjection(sessionProjection{kind: sessionProjectionLeaveRoom, roomID: roomID})
		}
	}
	server.enqueueTCP(target.connection, target.connectionID, target.localAddress, target.remoteAddress, kicked, "qqt_ready_timeout_kicked")
	left, err := game.BuildLocalLeaveRoomNotification(template, roomID, notification)
	if err != nil {
		return err
	}
	server.enqueueTCP(target.connection, target.connectionID, target.localAddress, target.remoteAddress, left, "qqt_ready_timeout_leave")
	server.broadcastRoomNotification(roomID, uin, "qqt_ready_timeout_peer_leave", func(recipient []byte) ([]byte, error) {
		return game.BuildLocalLeaveRoomNotification(recipient, roomID, notification)
	})
	if sectionID != 0 {
		server.broadcastRoomLobbyMutation(sectionID, roomID, departure.Empty, "qqt_ready_timeout_lobby")
	}
	server.log(logEvent{Level: "info", Event: "room_ready_owner_timeout", RoomID: fmt.Sprint(roomID),
		AccountID: fmt.Sprint(uin), Result: fmt.Sprintf("player_%d_successor_%d", snapshot.OwnerID, ownerID)})
	return nil
}
