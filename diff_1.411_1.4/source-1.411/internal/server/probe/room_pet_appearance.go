package probe

import (
	"context"
	"fmt"
	"strings"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func isRoomPetSyncCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return ok && len(args) > 0 && args[0] == "room-pet-sync"
}

// Pet ownership remains in the existing transactions. These records only
// refresh waiting-room models, which the retail pet-cache response never does.
func (server *Server) roomPetAppearanceRecord(uin uint32, roomID, playerID uint16) (string, error) {
	if uin == 0 || roomID == 0 {
		return "", nil
	}
	membership, snapshot, present := server.worldState().PlayerRoom(uin)
	if !present || membership.RoomID != roomID || snapshot.Phase != roomstate.PhasePreparing {
		return "", nil
	}
	var seat byte
	for _, member := range snapshot.Members {
		if member.PlayerID == playerID {
			seat = member.SeatID
		}
	}
	if seat == 0 {
		return "", nil
	}
	players, err := server.players()
	if err != nil {
		return "", err
	}
	profile, err := players.Load(context.Background(), uin)
	if err != nil {
		return "", err
	}
	var carried game.PetInfo
	if profile.GameInfo.PetID != 0 {
		pets, loadErr := players.ListPets(context.Background(), uin)
		if loadErr != nil {
			return "", loadErr
		}
		for _, pet := range pets {
			if pet.PetID == profile.GameInfo.PetID && pet.PetState == game.PetStateActive {
				carried = pet
				break
			}
		}
		if carried.PetID == 0 {
			return "", fmt.Errorf("room pet %d is missing or inactive", profile.GameInfo.PetID)
		}
	}
	return fmt.Sprintf("QQT_ROOM_PET_APPEARANCE|1|%d|%d|%d|%d|%d|%d", roomID, uin, seat,
		carried.PetID, carried.PetTypeID, carried.PetLevel), nil
}

func (server *Server) handleRoomPetSyncCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	if len(args) >= 2 && (args[1] == "batch-quote" || args[1] == "batch-use" || args[1] == "batch-status") {
		return server.handlePetFeedBatch(session, response, args, inRoom)
	}
	if len(args) >= 2 && args[1] == "refresh" {
		return server.handleRoomPetRefresh(session, response, args, inRoom)
	}
	if len(args) >= 2 && (args[1] == "use" || args[1] == "status" || args[1] == "cancel") {
		return server.handleRoomPetOperationCommand(session, response, args, inRoom)
	}
	result := protocolMessageResult{handled: true, response: response, result: "qqt_room_pet_sync_ignored"}
	if (len(args) != 2 && len(args) != 3) || args[1] != "ready" || (len(args) == 3 && args[2] != "2") || !inRoom || session == nil || session.UIN == 0 || session.RoomID == 0 {
		return result
	}
	if membership, _, present := server.worldState().PlayerRoom(sessionWorldUIN(session)); !present || membership.RoomID != session.RoomID {
		return result
	}
	session.roomPetAppearanceReady.Store(true)
	session.roomPetResultsReady.Store(len(args) == 3)
	roomID := session.RoomID
	result.result = "qqt_room_pet_sync_ready"
	template := response
	if len(template) == 0 {
		template = session.packetTemplate()
	}
	// Reuse the existing immutable room-recipient binding (no READY values).
	// A delayed hello must not follow a connection into another membership.
	target := server.captureRoomReadyReentry(session, roomID, template)
	result.postResponse = func() {
		server.sendRoomPetBootstrap(target)
	}
	return result
}

func (server *Server) sendRoomPetBootstrap(target *roomReadyReentryProjection) {
	if target == nil {
		return
	}
	if err := runRoomActor(server, target.roomID, "room-pet-bootstrap", func() error {
		snapshot, valid := target.current(server)
		if !valid || !target.session.roomPetAppearanceReady.Load() {
			return nil
		}
		if len(snapshot.Members) > roomstate.RoomSeatCount {
			return fmt.Errorf("room pet bootstrap exceeds room seat bound")
		}
		packets := make([][]byte, 0, len(snapshot.Members))
		// Read persistent selections after the hello response, rather than
		// retaining pet A across another member's committed switch to pet B.
		for _, member := range snapshot.Members {
			live := server.liveRoomSessionForPlayer(target.roomID, member.PlayerID)
			if live == nil {
				continue
			}
			message, err := server.roomPetAppearanceRecord(live.liveUIN.Load(), target.roomID, member.PlayerID)
			if err != nil || message == "" {
				continue
			}
			packet, err := game.BuildLocalRawSectionChatNotification(target.template, message)
			if err != nil {
				return err
			}
			packets = append(packets, packet)
		}
		// Snapshot and bounded FIFO enqueue share the room actor with pet
		// mutations. Never wait for this recipient's socket inside the actor.
		for _, packet := range packets {
			if !server.enqueueTCPIfCurrent(target.connection, target.id, target.local, target.remote, packet, "qqt_room_pet_snapshot", func() bool {
				_, valid := target.current(server)
				return valid && target.session.roomPetAppearanceReady.Load()
			}) {
				return fmt.Errorf("room pet bootstrap queue refused original recipient")
			}
		}
		return nil
	}); err != nil {
		server.log(logEvent{Level: "warn", Event: "room_pet_bootstrap_failed", RoomID: fmt.Sprint(target.roomID), ErrorContext: err.Error()})
	}
}

func (server *Server) appendRoomPetAppearance(result *loginServiceResult, session *connectionSession, template []byte) error {
	message, err := server.roomPetAppearanceRecord(session.UIN, session.RoomID, session.Profile.PlayerID)
	if err != nil || message == "" {
		return err
	}
	if session.roomPetAppearanceReady.Load() {
		packet, buildErr := game.BuildLocalRawSectionChatNotification(template, message)
		if buildErr != nil {
			return buildErr
		}
		result.followUps = append(result.followUps, tcpFollowUpPacket{data: packet, result: "qqt_room_pet_appearance"})
	}
	roomID, actorUIN := session.RoomID, session.UIN
	target := server.captureRoomReadyReentry(session, roomID, template)
	result.postResponse = func() {
		if target == nil {
			return
		}
		if err := runRoomActor(server, roomID, "room-pet-mutation-projection", func() error {
			// Another connection may have kicked the source while its own
			// native response was waiting for the socket. Do not restore that
			// departed member's model after the leave notification.
			if _, valid := target.current(server); !valid {
				return nil
			}
			server.broadcastRoomNotificationWhere(roomID, actorUIN, "qqt_room_pet_appearance_peer", func(peer *connectionSession) bool {
				return peer.roomPetAppearanceReady.Load()
			}, func(recipient []byte) ([]byte, error) {
				return game.BuildLocalRawSectionChatNotification(recipient, message)
			})
			return nil
		}); err != nil {
			server.log(logEvent{Level: "warn", Event: "room_pet_appearance_peer_failed", RoomID: fmt.Sprint(roomID), ErrorContext: err.Error()})
		}
	}
	return nil
}
