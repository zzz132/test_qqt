package probe

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/game/itemuse"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func parseRoomPetOperation(uin uint32, args []string) (persistence.RoomPetOperation, error) {
	operation := persistence.RoomPetOperation{UIN: uin}
	if len(args) != 7 || !persistence.ValidRoomPetToken(args[2]) {
		return operation, fmt.Errorf("room pet operation requires a token and immutable arguments")
	}
	room, roomErr := strconv.ParseUint(args[3], 10, 16)
	event, eventErr := strconv.ParseUint(args[4], 10, 32)
	pet, petErr := strconv.ParseUint(args[5], 10, 32)
	item, itemErr := strconv.ParseUint(args[6], 10, 16)
	if roomErr != nil || eventErr != nil || petErr != nil || itemErr != nil || room == 0 || item == 0 ||
		(event != uint64(game.PetEventFeed) && event != uint64(game.PetEventLearnSkill) && event != uint64(game.PetEventAdopt)) ||
		(event != uint64(game.PetEventAdopt) && pet == 0) {
		return operation, fmt.Errorf("invalid room pet operation arguments")
	}
	operation.Token, operation.RoomID, operation.EventID = args[2], uint16(room), game.PetEventID(event)
	operation.PetID, operation.ItemID = uint32(pet), uint16(item)
	return operation, nil
}

// Resolve exactly the same audited catalogs and item-use policy as the native
// handle-pet adapter. Room/ready/active-match/account context is checked first.
func (server *Server) roomPetMutation(session *connectionSession, operation persistence.RoomPetOperation, inRoom bool) (persistence.RoomPetMutation, error) {
	mutation := persistence.RoomPetMutation{Operation: operation}
	if !inRoom || session == nil || session.RoomID != operation.RoomID || session.UIN != operation.UIN {
		return mutation, errPetMutationContext
	}
	if err := server.requirePetMutationContext(session); err != nil {
		return mutation, err
	}
	if err := server.requirePetOperationCatalog(); err != nil {
		return mutation, err
	}
	kind := ""
	switch operation.EventID {
	case game.PetEventFeed:
		food, found := server.petFoodsByItem[operation.ItemID]
		if !found || !food.Complete {
			return mutation, fmt.Errorf("item %d is not canonical complete pet food", operation.ItemID)
		}
		mutation.Food, mutation.Thresholds, kind = food.Effect, server.petExperienceTable, "pet-food"
	case game.PetEventLearnSkill:
		book, found := server.petSkillBooksByItem[operation.ItemID]
		if !found || !book.Skill.Learned || book.Skill.SkillID == 0 || book.Skill.Level == 0 {
			return mutation, fmt.Errorf("item %d is not a canonical learned pet skill book", operation.ItemID)
		}
		mutation.SkillID, mutation.SkillLevel, kind = book.Skill.SkillID, book.Skill.Level, "pet-skill-book"
	case game.PetEventAdopt:
		card, found := server.petCard(operation.ItemID)
		if !found || card.PetTypeID == 0 {
			return mutation, fmt.Errorf("item %d is not a canonical pet card", operation.ItemID)
		}
		mutation.PetTypeID, mutation.PetName, kind = card.PetTypeID, card.Name, "pet-card"
	}
	_, err := itemuse.Resolve(itemuse.Intent{Path: itemuse.PathPetOperation, Context: sessionInventoryItemUseContext(session), ItemID: uint32(operation.ItemID), Kind: kind})
	return mutation, err
}

func (server *Server) handleRoomPetOperationCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_room_pet_operation_ignored"}
	if session == nil || session.UIN == 0 || len(args) < 3 || !persistence.ValidRoomPetToken(args[2]) {
		return result
	}
	uin, token := session.UIN, args[2]
	players, err := server.players()
	if err != nil {
		return result
	}
	var known *persistence.RoomPetOperation
	if args[1] == "use" || args[1] == "cancel" {
		operation, parseErr := parseRoomPetOperation(uin, args)
		if parseErr != nil {
			return result
		}
		mutation := persistence.RoomPetMutation{Operation: operation, Reject: "cancelled before item use"}
		if args[1] == "use" {
			mutation, err = server.roomPetMutation(session, operation, inRoom)
			if err != nil {
				// Persist the refusal too. A late copy of this token cannot become
				// a valid item use after Ready/Leave/role changes.
				mutation.Reject = err.Error()
			}
		}
		receipt, applyErr := players.ApplyRoomPetOperation(context.Background(), mutation)
		if applyErr == nil {
			known = &receipt
		} else if errors.Is(applyErr, persistence.ErrRoomPetOperationConflict) {
			operation.Status, operation.Reason = 1, applyErr.Error()
			result.postResponse = func() { server.sendRoomPetOperationMarker(session, response, operation, "1") }
			result.result = "qqt_room_pet_operation_conflict"
			return result
		} else {
			server.log(logEvent{Level: "warn", Event: "room_pet_operation_uncertain", AccountID: fmt.Sprint(uin), ErrorContext: applyErr.Error()})
		}
	} else if args[1] != "status" || len(args) != 3 {
		return result
	}
	roomID, playerID := session.RoomID, session.Profile.PlayerID
	result.result = "qqt_room_pet_operation_" + args[1]
	result.postResponse = func() {
		// Resolve at delivery time; never publish the old mutation's cached
		// inventory over a later purchase, feeding or pet switch.
		err := players.WithRoomPetOperationSnapshot(context.Background(), uin, token, func(operation persistence.RoomPetOperation, found bool, profile game.PlayerProfile, pets []game.PetInfo) error {
			if !found {
				server.sendRoomPetOperationMarker(session, response, operation, "unknown")
				return nil
			}
			if err := server.queuePetInventorySnapshot(session, response, uin, operation.ItemID, profile, pets); err != nil {
				return err
			}
			if operation.Status == 1 && !strings.HasPrefix(operation.Reason, "cancelled") {
				notice, err := game.BuildLocalSystemMessageNotification(response, roomPetOperationUserMessage(operation.Reason))
				if err != nil {
					return err
				}
				if !server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, notice, "room_pet_operation_refusal") {
					return fmt.Errorf("room pet refusal notice was not queued")
				}
			}
			server.sendRoomPetOperationMarker(session, response, operation, strconv.Itoa(int(operation.Status)))
			return nil
		})
		if err != nil {
			server.log(logEvent{Level: "warn", Event: "room_pet_operation_refresh_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
			if known != nil {
				state := "2"
				if known.Status == 1 {
					state = "1"
				}
				server.sendRoomPetOperationMarker(session, response, *known, state)
			} else {
				server.sendRoomPetOperationMarker(session, response, persistence.RoomPetOperation{UIN: uin, Token: token}, "unknown")
			}
			return
		}
		// Model projection is separate from (and cannot reenter) the account-
		// locked cache publisher. Current membership is checked by the helper.
		server.sendRoomPetOperationAppearance(session, response, uin, roomID, playerID)
	}
	return result
}

func (server *Server) queuePetInventorySnapshot(session *connectionSession, template []byte, uin uint32, itemID uint16, profile game.PlayerProfile, pets []game.PetInfo) error {
	petPacket, err := game.BuildLocalPlayerPetsRefresh(template, server.projectPetsForClient(pets))
	if err != nil {
		return err
	}
	item := game.NewPermanentItemInfo(itemID, 0)
	if current, found := inventoryItemByID(profile.Inventory, itemID); found {
		item = current
	}
	itemPacket, err := game.BuildLocalPlayerItemAddNotification(template, game.PlayerItemAddNotification{
		UIN: uin, Time: uint32(time.Now().Unix()), SourceUIN: uin, Items: []game.ItemInfo{item},
	})
	if err != nil {
		return err
	}
	if session.liveUIN.Load() != uin || session.moderationKicked.Load() || session.transportClosed.Load() {
		return fmt.Errorf("room pet operation connection no longer owns the account")
	}
	server.queueRoomPetOperationProfiles(session, uin, profile)
	if !server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, petPacket, "room_pet_operation_pets") ||
		!server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, itemPacket, "room_pet_operation_inventory") {
		return fmt.Errorf("room pet operation cache reconciliation was not queued")
	}
	return nil
}

// Stored reasons are internal diagnostics. Only fixed user messages cross the
// protocol boundary; SQL details, paths and raw error text never become UI.
func roomPetOperationUserMessage(reason string) string {
	switch {
	case strings.Contains(reason, persistence.ErrInventoryItemMissing.Error()):
		return "道具数量不足，请补充后再试。"
	case strings.Contains(reason, errPetMutationContext.Error()):
		return "请在未准备的房间内操作宠物。"
	case strings.Contains(reason, persistence.ErrPetNotFound.Error()):
		return "没有找到这只宠物，请重新选择。"
	case strings.Contains(reason, persistence.ErrPetAlreadyOwned.Error()):
		return "已经拥有这种宠物。"
	case strings.Contains(reason, persistence.ErrPetCapacityReached.Error()):
		return "宠物栏已满。"
	case strings.Contains(reason, persistence.ErrPetSkillKnown.Error()):
		return "宠物已经学会这个技能。"
	case strings.Contains(reason, "pet level is below the book's skill level"):
		return "宠物等级不足，暂时无法学习这本技能书。"
	case strings.Contains(reason, "cooldown"):
		return "操作过于频繁，请稍后再试。"
	case strings.Contains(reason, "canonical"):
		return "该道具不能用于这项宠物操作。"
	default:
		return "宠物操作失败，请重新选择后再试。"
	}
}

// Publish only atomically queued account fields while the account lock is
// held. Never take a target session mutex here: its dispatcher takes the
// opposite (session -> account) order. The receiving actor hydrates the current
// durable record via applyPendingSessionProfile before handling its next packet.
func (server *Server) queueRoomPetOperationProfiles(source *connectionSession, uin uint32, current game.PlayerProfile) {
	targets := []*connectionSession{source}
	server.liveMu.RLock()
	for _, candidate := range server.liveSessions {
		if candidate != nil && candidate != source && candidate.liveUIN.Load() == uin {
			targets = append(targets, candidate)
		}
	}
	server.liveMu.RUnlock()
	for _, target := range targets {
		if target == nil || target.liveUIN.Load() != uin {
			continue
		}
		for pending := target.pendingProfile.Load(); ; pending = target.pendingProfile.Load() {
			updated := clonePlayerProfile(current)
			if pending != nil {
				updated = clonePlayerProfile(*pending)
				updated.Inventory = append([]game.ItemInfo(nil), current.Inventory...)
				updated.GameInfo.Money, updated.GameInfo.Point = current.GameInfo.Money, current.GameInfo.Point
				updated.GameInfo.ExtPoint, updated.GameInfo.Degree = current.GameInfo.ExtPoint, current.GameInfo.Degree
				updated.GameInfo.PetID = current.GameInfo.PetID
			}
			if target.pendingProfile.CompareAndSwap(pending, &updated) {
				break
			}
		}
	}
}

func (server *Server) sendRoomPetOperationMarker(session *connectionSession, template []byte, operation persistence.RoomPetOperation, state string) {
	if session == nil || session.liveUIN.Load() != operation.UIN || session.transportClosed.Load() {
		return
	}
	content := fmt.Sprintf("QQT_ROOM_PET|2|%d|%d|%s|%d|%d|%d|%s", operation.UIN, operation.RoomID, operation.Token, operation.EventID, operation.PetID, operation.ItemID, state)
	if packet, err := game.BuildLocalRawSectionChatNotification(template, content); err == nil {
		server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "room_pet_operation_result_v2")
	}
}

func (server *Server) sendRoomPetOperationAppearance(session *connectionSession, template []byte, uin uint32, roomID, playerID uint16) {
	if roomID == 0 || session.liveUIN.Load() != uin {
		return
	}
	message, err := server.roomPetAppearanceRecord(uin, roomID, playerID)
	if err != nil || message == "" {
		return
	}
	if session.roomPetAppearanceReady.Load() {
		if packet, err := game.BuildLocalRawSectionChatNotification(template, message); err == nil {
			server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "qqt_room_pet_appearance")
		}
	}
	server.broadcastRoomNotificationWhere(roomID, uin, "qqt_room_pet_appearance_peer", func(peer *connectionSession) bool { return peer.roomPetAppearanceReady.Load() },
		func(recipient []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(recipient, message)
		})
}
