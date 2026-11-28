package probe

import (
	"fmt"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Use the final wire roster for competitive, random-team, Boss and cooperative
// adventure starts. Room colours may intentionally differ from match teams.
func (server *Server) gameBeginTeamNotifications(owner *connectionSession, players []game.PlayerGameInfo) []game.ChangeTeamNotification {
	uins := map[uint16]uint32{owner.Profile.PlayerID: owner.UIN}
	for _, session := range server.liveRoomRoutingSessions(owner.RoomID) {
		uins[uint16(session.livePlayerID.Load())] = session.liveUIN.Load()
	}
	result := make([]game.ChangeTeamNotification, 0, len(players))
	for _, player := range players {
		if uin := uins[player.PlayerID]; uin != 0 {
			result = append(result, game.ChangeTeamNotification{PlayerUIN: uin, PlayerID: player.PlayerID, NewTeamID: player.TeamID})
		}
	}
	return result
}

func (server *Server) handleRoomTeamSelection(session *connectionSession, id string, data []byte) protocolMessageResult {
	selection, err := game.DecodeLocalChangeTeamRequest(data)
	if err != nil || session == nil || selection.UIN != session.UIN {
		return protocolMessageResult{handled: true, result: "qqt_room_team_invalid"}
	}
	roomID := session.RoomID
	err = server.updateSessionRoomTeam(session, selection.TeamID)
	status, result := uint16(0), fmt.Sprintf("qqt_room_team_selected_%d", selection.TeamID)
	if err != nil {
		status, result = 1, "qqt_room_team_rejected"
		server.log(logEvent{Level: "warn", Event: "room_team_selection_rejected", ConnectionID: id,
			MessageID: fmt.Sprintf("0x%04X", game.ChangeTeamCommand), Result: "rejected", ErrorContext: err.Error()})
	}
	response, buildErr := game.BuildLocalChangeTeamResult(data, status)
	if buildErr != nil {
		return protocolMessageResult{handled: true, result: "qqt_room_team_response_failed"}
	}
	return protocolMessageResult{handled: true, response: response, result: result, postResponse: func() {
		// Delivery happens outside the request actor. Never replay the captured
		// selection here: another command may already have changed these teams.
		server.syncRoomTeamColors(roomID)
	}}
}

// Caller is on the room actor. Queueing is nonblocking and uses only routing
// atomics, never another player's session lock. FIFO enqueue order therefore
// matches authoritative room transitions even when ACK delivery is delayed.
func (server *Server) publishRoomTeamColors(snapshot roomstate.Snapshot, changes []game.ChangeTeamNotification, result string) {
	if changes == nil {
		for _, member := range snapshot.Members {
			if live := server.liveRoomSessionForPlayer(snapshot.RoomID, member.PlayerID); live != nil {
				changes = append(changes, game.ChangeTeamNotification{PlayerUIN: live.liveUIN.Load(),
					PlayerID: member.PlayerID, NewTeamID: member.TeamID})
			}
		}
	}
	for _, change := range changes {
		server.broadcastRoomNotification(snapshot.RoomID, 0, result, func(template []byte) ([]byte, error) {
			return game.BuildLocalChangeTeamNotificationForRecipient(template, snapshot.RoomID, change)
		})
	}
}

func (server *Server) syncRoomTeamColors(roomID uint16) {
	if roomID == 0 {
		return
	}
	if err := runRoomActor(server, roomID, "room-team-sync", func() error {
		if state, exists := server.worldState().Room(roomID); exists {
			snapshot := state.Snapshot()
			// A late lobby refresh must never overwrite the final match teams.
			if snapshot.Phase == roomstate.PhasePreparing {
				server.publishRoomTeamColors(snapshot, nil, "qqt_room_team_sync")
			}
		}
		return nil
	}); err != nil {
		server.log(logEvent{Level: "warn", Event: "room_team_sync_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
	}
}

func (server *Server) syncMatchTeamColors(roomID uint16, gameID uint32, changes []game.ChangeTeamNotification) {
	if len(changes) == 0 {
		return
	}
	if err := runRoomActor(server, roomID, "match-team-sync", func() error {
		if state, exists := server.worldState().Room(roomID); exists {
			snapshot := state.Snapshot()
			if snapshot.Phase == roomstate.PhaseInMatch && snapshot.ActiveGameID == gameID {
				server.publishRoomTeamColors(snapshot, changes, "qqt_match_team_sync")
			}
		}
		return nil
	}); err != nil {
		server.log(logEvent{Level: "warn", Event: "match_team_sync_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
	}
}
