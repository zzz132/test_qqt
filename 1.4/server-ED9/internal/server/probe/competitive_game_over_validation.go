package probe

import (
	"fmt"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// validateMatchInputConnection runs while the caller holds session.mu. A
// transport that lost ownership must not consume a login replay counter or
// prepare a result for another connection. New always creates liveSessions;
// the nil registry fallback is limited to legacy state-machine test literals.
func (server *Server) validateMatchInputConnection(session *connectionSession) error {
	if session == nil || session.transportClosed.Load() || session.moderationKicked.Load() || session.auxiliary || session.continuation {
		return fmt.Errorf("match input requires the current owning connection")
	}
	if server.adventureSecurity == nil && session.connection == nil {
		// Existing domain integration fixtures register room/account state
		// without a transport. Production New always enables login security.
		return nil
	}
	server.liveMu.RLock()
	initialized := server.liveSessions != nil
	registered := session.connection != nil && server.liveSessions[session.connection] == session
	server.liveMu.RUnlock()
	if initialized && (session.UIN == 0 || session.liveUIN.Load() != session.UIN || !registered) {
		return fmt.Errorf("match input connection is no longer registered for this account")
	}
	return nil
}

func (server *Server) validateMatchInputMembership(session *connectionSession) error {
	if err := server.validateMatchInputRoomMembership(session); err != nil {
		return err
	}
	if _, pending := server.matchStarts.Load(session.CurrentGameID); pending {
		return fmt.Errorf("match is waiting for scene confirmations")
	}
	return nil
}

func (server *Server) validateMatchInputRoomMembership(session *connectionSession) error {
	if session == nil {
		return fmt.Errorf("match input requires an identified room participant")
	}
	server.liveMu.RLock()
	initialized := server.liveSessions != nil
	server.liveMu.RUnlock()
	if !initialized && server.world == nil {
		return nil // Legacy domain-only fixture without a connection registry.
	}
	member, snapshot, joined := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if !joined || member.RoomID != session.RoomID || member.PlayerID != session.Profile.PlayerID ||
		snapshot.ActiveGameID != session.CurrentGameID || session.CurrentGameID == 0 || snapshot.Phase != roomstate.PhaseInMatch {
		return fmt.Errorf("match input no longer belongs to the account's active room and game")
	}
	return nil
}

func validateCompetitiveGameOverParticipant(session *connectionSession, battle *match.CompetitiveBattle) error {
	for _, participant := range battle.Participants() {
		if participant.PlayerID != session.Profile.PlayerID {
			continue
		}
		// Real match starts freeze the account with its actor identity. Old
		// in-memory fixtures have no account field and retain their contract.
		if participant.UIN != 0 && participant.UIN != session.UIN {
			return fmt.Errorf("GAME_OVER actor is assigned to a different account")
		}
		return nil
	}
	return fmt.Errorf("GAME_OVER source is not a match participant")
}

func (server *Server) validateGameOverInput(session *connectionSession, data []byte, event game.GameEvent) error {
	if err := server.validateMatchInputConnection(session); err != nil {
		return err
	}
	server.liveMu.RLock()
	initialized := server.liveSessions != nil
	server.liveMu.RUnlock()
	domainOnly := server.adventureSecurity == nil && session.connection == nil
	if (!initialized || domainOnly) && len(data) == 0 {
		return nil // Existing domain-only fixtures do not construct a transport.
	}
	inspection, err := game.InspectLocalPacket(data)
	if err != nil {
		return err
	}
	wireEvent, err := game.ParseGameEventPayload(inspection.Payload)
	if err != nil {
		return err
	}
	// Legacy REQUEST_PLAY uses the actor section, not necessarily the room
	// section. Room and battle identity are checked against server state by the
	// match handler; do not reinterpret that actor section as a room ID.
	if inspection.Command != game.GameEventRequestCommand || inspection.Route != 3 ||
		event.Schema != game.NotifyGameOverEvent || wireEvent.Schema != event.Schema || wireEvent.UIN != session.UIN || inspection.EnvelopeUIN != session.UIN ||
		(initialized && !domainOnly || event.UIN != 0) && event.UIN != session.UIN {
		return fmt.Errorf("GAME_OVER does not belong to the authenticated account")
	}
	return nil
}
