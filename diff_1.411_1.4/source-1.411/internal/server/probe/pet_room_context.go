package probe

import (
	"errors"
	"fmt"

	roomstate "qqtang/internal/game/room"
)

var errPetMutationContext = errors.New("pet mutation requires an idle account or an unready preparation-room member")

// The TCP dispatcher already routes every room-session packet through its
// room actor before acquiring session.mu. This check therefore shares the
// same serial boundary as Ready/Start/Leave; it never enters a second actor
// or takes another connection's lock. Existing repository transactions and
// competitive revision triggers remain the only inventory/pet writers.
func (server *Server) requirePetMutationContext(session *connectionSession) error {
	if session == nil || session.UIN == 0 {
		return fmt.Errorf("pet mutation requires an authenticated session: %w", errPetMutationContext)
	}
	if session.auxiliary {
		return fmt.Errorf("auxiliary shop session cannot mutate pets: %w", errPetMutationContext)
	}
	// Clear a stale match projection left by a reconnect or a long-lived
	// process before treating it as a current match. Live World scenes and
	// pre-created start deliveries are preserved by the helper.
	server.reconcileContestSessionProjection(session)
	if session.CurrentGameID != 0 {
		return fmt.Errorf("session still projects game %d: %w", session.CurrentGameID, errPetMutationContext)
	}
	// This also reconciles obsolete runtime contest runs that otherwise keep
	// the account guard closed after a quit, disconnect or server maintenance.
	if server.accountContestActive(session.UIN) {
		return fmt.Errorf("account has a live contest run: %w", errPetMutationContext)
	}
	membership, snapshot, present := server.worldState().PlayerRoom(sessionWorldUIN(session))
	if !present {
		if session.RoomID == 0 {
			return nil
		}
		return fmt.Errorf("pet session room is stale: %w", errPetMutationContext)
	}
	// A lobby/shop auxiliary socket must not bypass the primary room's lane
	// or its ready flag. Native room-pet actions use the actual room socket.
	if session.RoomID == 0 || membership.RoomID != session.RoomID || membership.PlayerID != session.Profile.PlayerID {
		return fmt.Errorf("pet request is not on the room session: %w", errPetMutationContext)
	}
	if snapshot.Phase != roomstate.PhasePreparing || snapshot.ActiveGameID != 0 {
		return fmt.Errorf("pet request room %d is not preparing: %w", snapshot.RoomID, errPetMutationContext)
	}
	for _, member := range snapshot.Members {
		if member.PlayerID == session.Profile.PlayerID {
			if member.Ready {
				return fmt.Errorf("pet request room %d member is ready: %w", snapshot.RoomID, errPetMutationContext)
			}
			return nil
		}
	}
	return fmt.Errorf("pet request player is not in room %d: %w", snapshot.RoomID, errPetMutationContext)
}
