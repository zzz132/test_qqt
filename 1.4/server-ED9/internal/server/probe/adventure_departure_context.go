package probe

import (
	"time"

	"qqtang/internal/server/application"
)

// Capture only reward inputs while the departure still owns its scene binding.
// World departure clears the live game IDs before the terminal reward commits.
// Construct a separate session; never copy mutexes/atomics or restore old IDs.
func (server *Server) captureAdventureDepartureReward(session *connectionSession, connectionID string) *connectionSession {
	frozen := &connectionSession{
		UIN: session.UIN, Profile: clonePlayerProfile(session.Profile),
		temporaryPlayerID: session.temporaryPlayerID, SelectedRoleID: session.SelectedRoleID, SelectedTeamID: session.SelectedTeamID,
		RoomID: session.RoomID, CurrentGameID: session.CurrentGameID, CurrentStageGameID: session.CurrentStageGameID, CurrentMapID: session.CurrentMapID,
		connection: session.connection, connectionID: connectionID, localAddress: session.localAddress, remoteAddress: session.remoteAddress,
		departureRewardContext: &departureRewardContext{
			observableElapsedMS: server.observablePetRound(session, application.PetRoundSettlement{}).ObservableElapsedMS,
			room:                server.currentSettlementRoom(session.RoomID),
			gameID:              session.CurrentGameID, playerID: session.Profile.PlayerID, uin: session.UIN,
			capturedAt: time.Now(), captured: true,
		},
	}
	server.registerFrozenDeparture(frozen.departureRewardContext.gameID, frozen.departureRewardContext)
	frozen.notePacket(session.packetTemplate())
	return frozen
}
