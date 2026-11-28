package probe

import (
	"fmt"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/application"
)

// No detached goroutine: a departing connection still completes its own
// persistence before a logout reply, next request, or cleanupDone. Only the
// unrelated remaining room is released to keep processing movement/events.
type departureWork struct{ callbacks []func() }

func (work *departureWork) drain() {
	callbacks := work.callbacks
	work.callbacks = nil
	for _, callback := range callbacks {
		callback()
	}
}

type departureRewardContext struct {
	competitive         *match.CompetitiveBattle
	elapsedMS           uint32
	observableElapsedMS *uint32
	// room is captured before the departure clears the live session's room and
	// game IDs. The award gate then still evaluates the original match record
	// even when the player already left and the room was destroyed.
	room *roomstate.State
	// The identity below is written only by the real freeze helpers while the
	// session still owns its scene binding. A claimed room-wide gate accepts a
	// frozen departure only when these match that exact game; a non-nil context
	// is not by itself an authorization.
	gameID     uint32
	playerID   uint16
	uin        uint32
	capturedAt time.Time
	captured   bool
}

// scopedToClaimedGame reports whether this frozen departure is an authorized
// in-flight settlement of the exact claimed game. The gate must hold the exact
// server-issued frozen token that was registered before the room-wide claim;
// matching game/UIN/battle fields alone (or a context built after the claim)
// never authorize a new transaction. The room record itself never enters a
// Claimed state, so no fabricated room settlement state is consulted here.
func (server *Server) frozenDepartureScoped(gameID uint32, frozen *departureRewardContext, gate *roomSettlementGate) bool {
	if server == nil || frozen == nil || gate == nil || gameID == 0 {
		return false
	}
	if !frozen.captured || frozen.gameID != gameID || frozen.playerID == 0 || frozen.uin == 0 || frozen.room == nil {
		return false
	}
	if gate.owner == "" || gate.state != roomstate.MatchSettlementClaimed {
		return false
	}
	if !registeredFrozenDepartureLocked(gate, frozen) {
		return false
	}
	snapshot := frozen.room.Snapshot()
	if snapshot.ActiveGameID != gameID || (snapshot.Phase != roomstate.PhaseInMatch && snapshot.Phase != roomstate.PhaseSettling) {
		return false
	}
	if gate.roomID != 0 && snapshot.RoomID != gate.roomID {
		return false
	}
	current, exists := server.worldState().Room(snapshot.RoomID)
	if !exists || current != frozen.room {
		// The captured room was deleted or replaced; the old token cannot write
		// into a new room generation.
		return false
	}
	if frozen.competitive != nil {
		// The context must name the battle that is still registered for this
		// game; a stale/foreign battle cannot borrow another claim.
		registered, err := server.competitiveBattle(gameID)
		if err != nil || registered != frozen.competitive {
			return false
		}
	}
	return true
}

func (server *Server) competitiveRewardBattle(session *connectionSession) (*match.CompetitiveBattle, error) {
	if session == nil {
		return nil, fmt.Errorf("settlement has no session")
	}
	if frozen := session.departureRewardContext; frozen != nil && frozen.competitive != nil {
		return frozen.competitive, nil
	}
	return server.competitiveBattle(session.CurrentGameID)
}

// Capture the reward event and battle clock before leaving the World clears
// the live session's room and game IDs.
func (server *Server) freezeCompetitiveDeparture(session *connectionSession, battle *match.CompetitiveBattle, connectionID string) *connectionSession {
	frozen := &connectionSession{
		UIN: session.UIN, Profile: clonePlayerProfile(session.Profile),
		temporaryPlayerID: session.temporaryPlayerID, SelectedRoleID: session.SelectedRoleID, SelectedTeamID: session.SelectedTeamID,
		RoomID: session.RoomID, CurrentGameID: session.CurrentGameID, CurrentStageGameID: session.CurrentStageGameID, CurrentMapID: session.CurrentMapID,
		connection: session.connection, connectionID: connectionID, localAddress: session.localAddress, remoteAddress: session.remoteAddress,
		departureRewardContext: &departureRewardContext{competitive: battle, elapsedMS: server.competitiveRoundElapsed(session),
			observableElapsedMS: server.observablePetRound(session, application.PetRoundSettlement{}).ObservableElapsedMS,
			room:                server.currentSettlementRoom(session.RoomID),
			gameID:              session.CurrentGameID, playerID: session.Profile.PlayerID, uin: session.UIN,
			capturedAt: time.Now(), captured: true},
	}
	server.registerFrozenDeparture(frozen.departureRewardContext.gameID, frozen.departureRewardContext)
	frozen.notePacket(session.packetTemplate())
	return frozen
}

func (server *Server) queueDepartureReward(work *departureWork, frozen *connectionSession, commit func() error) {
	battle := frozen.departureRewardContext.competitive
	battle.BeginPendingExperienceCommit(frozen.Profile.PlayerID)
	work.callbacks = append(work.callbacks, func() {
		defer battle.EndPendingExperienceCommit(frozen.Profile.PlayerID)
		started := time.Now()
		if err := commit(); err != nil {
			server.log(logEvent{Level: "error", Event: "competitive_departure_settlement_failed", ConnectionID: frozen.connectionID,
				AccountID: fmt.Sprint(frozen.UIN), GameID: frozen.CurrentGameID, ErrorContext: err.Error()})
			return
		}
		// This invalidates any live owner using the durable record. In particular,
		// logout has already cleared the original UIN; never resurrect that login.
		server.syncPrimarySessionProfile(frozen, frozen.UIN, frozen.Profile)
		server.log(logEvent{Level: "info", Event: "departure_reward_completed_outside_room", ConnectionID: frozen.connectionID,
			AccountID: fmt.Sprint(frozen.UIN), GameID: frozen.CurrentGameID, Result: fmt.Sprintf("elapsed_ms_%d", time.Since(started).Milliseconds())})
	})
}
