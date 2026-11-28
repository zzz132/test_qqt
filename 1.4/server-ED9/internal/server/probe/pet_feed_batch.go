package probe

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"qqtang/internal/game/itemuse"
	"qqtang/internal/game/petcatalog"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Room pet sync already routes both room and section commands privately and
// the native notice pump already recognizes QQT_ROOM_PET. Version 4 is batch.
func (server *Server) handlePetFeedBatch(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "qqt_pet_feed_batch"}
	if session == nil || session.UIN == 0 || session.auxiliary || len(args) < 3 || !persistence.ValidRoomPetToken(args[2]) {
		return result
	}
	ctx := context.Background()
	req := persistence.PetFeedBatchRequest{UIN: session.UIN, Token: args[2]}
	verb := args[1]
	refusal := ""
	var effect petcatalog.FoodEffect
	if verb == "batch-status" {
		if len(args) != 3 {
			return result
		}
	} else {
		size := 6
		if verb == "batch-use" {
			size = 7
		}
		if len(args) != size {
			return result
		}
		room, roomErr := strconv.ParseUint(args[3], 10, 16)
		pet, petErr := strconv.ParseUint(args[4], 10, 32)
		item, itemErr := strconv.ParseUint(args[5], 10, 16)
		if roomErr != nil || petErr != nil || itemErr != nil || pet == 0 || item == 0 {
			return result
		}
		req.RoomID, req.PetID, req.ItemID = uint16(room), uint32(pet), uint16(item)
		if verb == "batch-use" {
			count, err := strconv.ParseUint(args[6], 10, 32)
			if err != nil || count == 0 || count > uint64(persistence.PetFeedBatchMaximum) {
				return result
			}
			req.Quantity = uint32(count)
		}
		food, found := server.petFoodsByItem[req.ItemID]
		switch {
		case req.RoomID != session.RoomID || inRoom != (req.RoomID != 0) || server.requirePetMutationContext(session) != nil:
			refusal = "context"
		case req.ItemID < 26001 || req.ItemID > 26010 || !found || !food.Complete || len(server.petExperienceTable) == 0:
			refusal = "item"
		default:
			_, err := itemuse.Resolve(itemuse.Intent{Path: itemuse.PathPetOperation, Context: sessionInventoryItemUseContext(session), ItemID: uint32(req.ItemID), Kind: "pet-food"})
			if err != nil {
				refusal = "context"
			}
			effect = food.Effect
		}
	}
	send := func(fields string) {
		if session.liveUIN.Load() != req.UIN || session.transportClosed.Load() {
			return
		}
		content := fmt.Sprintf("QQT_ROOM_PET|4|%d|%s|%s", req.UIN, req.Token, fields)
		if packet, err := game.BuildLocalRawSectionChatNotification(response, content); err == nil {
			server.enqueueTCP(session.connection, session.connectionID, session.localAddress, session.remoteAddress, packet, "pet_feed_batch_receipt")
		}
	}
	if verb == "batch-quote" {
		var quote persistence.PetFeedQuote
		var cap uint32
		if refusal == "" {
			refusal = "ok"
			cap = server.petExperienceTable[len(server.petExperienceTable)-1]
			if server.playerStore == nil {
				refusal = "unknown"
			} else {
				var err error
				quote, err = server.playerStore.QuotePetFeedBatch(ctx, req, effect, cap)
				if errors.Is(err, persistence.ErrPetNotFound) {
					refusal = "pet"
				} else if err != nil {
					refusal = "unknown"
				}
			}
		}
		result.postResponse = func() {
			send(fmt.Sprintf("quote|%s|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d|%d",
				refusal, req.RoomID, req.PetID, req.ItemID, quote.Stock, quote.Maximum, quote.Pet.PetExperience, cap,
				quote.Pet.PetLoyalty, quote.Pet.PetMood, effect.Experience, effect.Loyalty, effect.Mood))
		}
		return result
	}

	players, err := server.players()
	if err != nil {
		return result
	}
	receipt, err := players.PetFeedBatch(ctx, req, effect, server.petExperienceTable, refusal)
	if err != nil {
		receipt = persistence.PetFeedBatchReceipt{PetFeedBatchRequest: req, Status: "unknown"}
		if errors.Is(err, persistence.ErrPetFeedBatchConflict) {
			receipt.Status = "conflict"
		}
	}
	roomID, playerID := session.RoomID, session.Profile.PlayerID
	result.postResponse = func() {
		notify := func(status string) {
			send(fmt.Sprintf("result|%s|%d|%d|%d|%d|%d", status, receipt.RoomID, receipt.PetID, receipt.ItemID, receipt.Quantity, receipt.Maximum))
		}
		if receipt.Status != "ok" {
			notify(receipt.Status)
			return
		}
		err := players.WithPetInventorySnapshot(ctx, req.UIN, func(profile game.PlayerProfile, pets []game.PetInfo) error {
			if err := server.queuePetInventorySnapshot(session, response, req.UIN, receipt.ItemID, profile, pets); err != nil {
				return err
			}
			notify("ok")
			return nil
		})
		if err != nil {
			notify("refresh")
			return
		}
		server.sendRoomPetOperationAppearance(session, response, req.UIN, roomID, playerID)
	}
	return result
}
