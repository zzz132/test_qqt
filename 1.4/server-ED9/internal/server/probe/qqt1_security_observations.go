package probe

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/game/securityaudit"
	"qqtang/internal/protocol/game"
)

func (server *Server) initSecurityObservations() error {
	if !server.config.EnableGameplaySecurityObservation && (!server.config.EnableAdventureClearGuard || server.config.EnableGameplayCompatibilityMode) {
		return nil
	}
	if server.config.DatabasePath == "" {
		return fmt.Errorf("gameplay observations require a database path for a separate sidecar")
	}
	var boot [16]byte
	if _, err := rand.Read(boot[:]); err != nil {
		return err
	}
	server.adventureGuardBoot = hex.EncodeToString(boot[:])
	recorder, err := securityaudit.Open(server.config.DatabasePath + ".security-observations.sqlite")
	if err != nil {
		return fmt.Errorf("open gameplay observations: %w", err)
	}
	server.securityRecorder = recorder
	if server.config.EnableGameplaySecurityObservation {
		server.securityObserver = securityaudit.NewObserver(boot, recorder.Record)
	}
	return nil
}

func (server *Server) querySecurityObservations(ctx context.Context, filter securityaudit.Filter) (securityaudit.Report, error) {
	result, err := server.securityRecorder.Query(ctx, filter)
	result.Enabled = server.config.EnableGameplaySecurityObservation
	result.AutomaticBan = server.config.EnableAdventureClearGuard && !server.config.EnableGameplayCompatibilityMode
	if server.securityObserver != nil {
		result.DroppedScopes = server.securityObserver.DroppedScopes()
	}
	return result, err
}

// Call after normal session/room/stage/producer validation. All fields come
// from the current server world, not the body's claimed game/actor identity.
// Caller owns the original request/UDP serialization; no peer locks are taken.
func (server *Server) securityObservationScope(session *connectionSession, roomID uint16, stageID uint32, now time.Time) (securityaudit.Scope, bool) {
	if server.securityObserver == nil || session == nil || session.liveUIN.Load() == 0 || session.liveRoomID.Load() != uint32(roomID) || session.moderationKicked.Load() || session.transportClosed.Load() {
		return securityaudit.Scope{}, false
	}
	uin, player := session.liveUIN.Load(), uint16(session.livePlayerID.Load())
	room, ok := server.worldState().Room(roomID)
	if !ok {
		return securityaudit.Scope{}, false
	}
	snapshot := room.Snapshot()
	if snapshot.Phase != roomstate.PhaseInMatch || snapshot.ActiveGameID == 0 {
		return securityaudit.Scope{}, false
	}
	member := false
	for _, item := range snapshot.Members {
		if item.PlayerID == player {
			member = true
			break
		}
	}
	if !member {
		return securityaudit.Scope{}, false
	}
	scope := securityaudit.Scope{UIN: uin, PlayerID: player, RoomID: roomID, GameID: snapshot.ActiveGameID, StageID: stageID, Session: session.connectionID, StageAge: -1}
	server.battleMu.RLock()
	adventure := server.battles[scope.GameID]
	competitive := server.competitiveBattles[scope.GameID]
	server.battleMu.RUnlock()
	if adventure != nil {
		if !adventure.HasParticipant(player) {
			return securityaudit.Scope{}, false
		}
		var currentStage uint32
		scope.MapID, currentStage, scope.StageAge = adventure.SecurityObservationScope(now)
		if stageID != currentStage {
			return securityaudit.Scope{}, false
		}
		scope.Adventure = true
		scope.Arbitrator = adventure.IsArbitrator(player)
	} else if competitive != nil {
		if stageID != scope.GameID || !competitive.HasParticipant(player) {
			return securityaudit.Scope{}, false
		}
		scope.MapID = competitive.MapID()
		scope.Arbitrator = competitive.IsArbitrator(player)
	} else {
		return securityaudit.Scope{}, false
	}
	return scope, scope.Session != ""
}

func (server *Server) observeSecurityMessage(scope securityaudit.Scope, schema uint32, body []byte, now time.Time) {
	// Initial tile occupancy is not a current collision/ability authority.
	// Do not classify legal competitive wall moves as TAB/cheating observations.
	server.securityObserver.Observe(scope, schema, body, now)
}

func (server *Server) observeSecurityPackages(session *connectionSession, roomID uint16, stageID uint32, packages []game.GameplayDataPackage) {
	if server.securityObserver == nil {
		return
	}
	now := time.Now()
	scope, ok := server.securityObservationScope(session, roomID, stageID, now)
	if !ok {
		return
	}
	for _, packet := range packages {
		for _, message := range packet.Messages {
			server.observeSecurityMessage(scope, message.DataID, message.Data, now)
		}
	}
}

func (server *Server) observeSecurityEvent(session *connectionSession, event game.GameEvent) {
	if server.securityObserver == nil {
		return
	}
	now := time.Now()
	scope, ok := server.securityObservationScope(session, session.RoomID, session.gameplayGameID(), now)
	if ok {
		server.observeSecurityMessage(scope, uint32(event.Schema), event.Body, now)
	}
}
