package probe

import (
	"fmt"
	"sync"

	"qqtang/internal/protocol/game"
)

func competitiveGameOverNotification(packet []byte) bool {
	inspection, err := game.InspectLocalPacket(packet)
	if err != nil || inspection.Command != game.GameEventNotifyCommand {
		return false
	}
	notification, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	return err == nil && notification.Schema == game.NotifyGameOverEvent
}

// Called under the producer's dispatch mutex; only capture values here. The
// returned callback executes outside that mutex and re-enters the original
// room actor, so neither a departed producer nor a new room can redirect it.
func (server *Server) competitiveCompletionBroadcast(roomID uint16, actorUIN uint32, commit competitiveRoomSettlementCommit, result string, playerIDs map[uint16]struct{}) func([]byte) {
	var selected map[uint16]struct{}
	if playerIDs != nil {
		selected = make(map[uint16]struct{}, len(playerIDs))
		for playerID := range playerIDs {
			selected[playerID] = struct{}{}
		}
	}
	var once sync.Once
	return func(notification []byte) {
		if commit.Battle == nil || roomID == 0 || !competitiveGameOverNotification(notification) {
			return
		}
		once.Do(func() {
			gameID := commit.Battle.GameID()
			err := runRoomActor(server, roomID, "competitive-completion-notification", func() error {
				registered, lookupErr := server.competitiveBattle(gameID)
				state, exists := server.worldState().Room(roomID)
				if lookupErr != nil || registered != commit.Battle || !exists || state.Snapshot().ActiveGameID != gameID {
					return nil
				}
				members := server.liveRoomMatchSessions(roomID, gameID)
				allowed := make(map[*connectionSession]struct{}, len(members))
				for _, member := range members {
					allowed[member] = struct{}{}
				}
				server.broadcastRoomNotificationWhere(roomID, actorUIN, result, func(member *connectionSession) bool {
					if member.spectatingRoomID.Load() == uint32(roomID) {
						return true
					}
					if _, ok := allowed[member]; !ok {
						return false
					}
					if selected == nil {
						return true
					}
					_, ok := selected[uint16(member.livePlayerID.Load())]
					return ok
				}, func(recipient []byte) ([]byte, error) {
					return game.RebindLocalServerNotification(recipient, notification)
				})
				return nil
			})
			if err != nil {
				server.log(logEvent{Level: "error", Event: "competitive_completion_notification_failed", RoomID: fmt.Sprint(roomID), Result: result, ErrorContext: err.Error()})
			}
		})
	}
}

// This rejects a producer who left before the delivery check. It never holds
// a session lock across socket I/O; bytes already queued or written still
// require client-side scene handling and are not withdrawn by this check.
func (server *Server) competitiveCompletionTargetCurrent(delivery tcpSequenceDelivery, packet []byte) bool {
	commit := delivery.competitiveRoomSettlement
	if commit == nil || commit.Battle == nil || commit.RoomID == 0 || !competitiveGameOverNotification(packet) {
		return true
	}
	if delivery.session == nil {
		return false
	}
	gameID := commit.Battle.GameID()
	delivery.session.mu.Lock()
	current := delivery.session.RoomID == commit.RoomID && delivery.session.CurrentGameID == gameID
	delivery.session.mu.Unlock()
	registered, err := server.competitiveBattle(gameID)
	return current && err == nil && registered == commit.Battle
}
