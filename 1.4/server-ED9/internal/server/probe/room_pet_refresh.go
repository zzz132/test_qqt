package probe

import (
	"context"
	"fmt"
	"strconv"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Reconcile a legacy non-consumable operation whose authenticated completion
// already said committed/refresh-failed. This endpoint never executes an action,
// consumes an item or infers that a missing completion was successful.
func (server *Server) handleRoomPetRefresh(session *connectionSession, template []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: template, result: "qqt_room_pet_refresh_ignored"}
	if len(args) != 6 || args[1] != "refresh" || session == nil || session.auxiliary ||
		!persistence.ValidRoomPetToken(args[2]) || session.CurrentGameID != 0 || server.validateMatchInputConnection(session) != nil {
		return result
	}
	roomID, e1 := strconv.ParseUint(args[3], 10, 16)
	event, e2 := strconv.ParseUint(args[4], 10, 32)
	petID, e3 := strconv.ParseUint(args[5], 10, 32)
	if e1 != nil || e2 != nil || e3 != nil || roomID == 0 || petID == 0 || event < 2 || event > 5 {
		return result
	}
	uin, token, playerID := session.UIN, args[2], session.Profile.PlayerID
	if uin == 0 || session.liveUIN.Load() != uin {
		return result
	}
	// A room request must still belong to that preparing room. A lobby request
	// may reconcile a committed operation after leaving, on this same account.
	if inRoom {
		member, snapshot, present := server.worldState().PlayerRoom(sessionWorldUIN(session))
		if !present || session.RoomID != uint16(roomID) || member.RoomID != session.RoomID ||
			member.PlayerID != session.Profile.PlayerID || snapshot.Phase != roomstate.PhasePreparing {
			return result
		}
	} else if session.RoomID != 0 || session.CurrentGameID != 0 {
		return result
	}
	result.result = "qqt_room_pet_refresh"
	result.postResponse = func() {
		if session.liveUIN.Load() != uin || session.transportClosed.Load() || session.moderationKicked.Load() {
			return
		}
		if inRoom {
			member, snapshot, present := server.worldState().PlayerRoom(sessionWorldUIN(session))
			if !present || member.RoomID != uint16(roomID) || session.liveRoomID.Load() != uint32(roomID) ||
				member.PlayerID != playerID || snapshot.Phase != roomstate.PhasePreparing {
				return
			}
		} else if session.liveRoomID.Load() != 0 {
			return
		}
		state := 2
		players, err := server.players()
		if err == nil {
			var pets []game.PetInfo
			pets, err = players.ListPets(context.Background(), uin)
			if err == nil {
				var packet []byte
				packet, err = game.BuildLocalPlayerPetsRefresh(template, server.projectPetsForClient(pets))
				if err == nil && server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "room_pet_reconciled_pets") {
					state = 0
				}
			}
		}
		if state == 0 && inRoom {
			message, err := server.roomPetAppearanceRecord(uin, uint16(roomID), playerID)
			if err != nil {
				state = 2
			} else if message != "" {
				if session.roomPetAppearanceReady.Load() {
					packet, err := game.BuildLocalRawSectionChatNotification(template, message)
					if err != nil || !server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "room_pet_reconciled_appearance") {
						state = 2
					}
				}
				if state == 0 {
					server.broadcastRoomNotificationWhere(uint16(roomID), uin, "room_pet_reconciled_appearance_peer", func(peer *connectionSession) bool {
						return peer.roomPetAppearanceReady.Load()
					}, func(template []byte) ([]byte, error) {
						return game.BuildLocalRawSectionChatNotification(template, message)
					})
				}
			}
		}
		// FIFO: an ACK of zero is queued only after the entire current cache.
		text := fmt.Sprintf("QQT_ROOM_PET|3|%d|%d|%s|%d|%d|0|%d", uin, roomID, token, event, petID, state)
		if packet, err := game.BuildLocalRawSectionChatNotification(template, text); err == nil {
			server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "room_pet_reconciled_ack")
		}
	}
	return result
}
