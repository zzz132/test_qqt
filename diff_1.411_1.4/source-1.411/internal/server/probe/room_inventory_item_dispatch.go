package probe

import (
	"context"
	"fmt"
	"math"
	"time"

	"qqtang/internal/game/itemuse"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func roomMarriageRing(itemID uint32) bool {
	return itemID >= uint32(persistence.MarriageRingItemFirst) && itemID <= uint32(persistence.MarriageRingItemLast)
}

// handleRoomInventoryItemMessage owns account inventory use outside a match:
// timed-card activation, marriage-ring selection and synthesis-book learning.
// Battlefield props and pet operations stay on their distinct protocol paths.
func (server *Server) handleRoomInventoryItemMessage(session *connectionSession, connectionID string, data []byte) loginServiceResult {
	return server.handleRoomInventoryItemMessageAt(session, connectionID, data, time.Now())
}

// The clock comes from the server, never from the client's packet timestamp.
// A supplied instant lets day-boundary tests exercise the actual protocol path.
func (server *Server) handleRoomInventoryItemMessageAt(session *connectionSession, connectionID string, data []byte, now time.Time) loginServiceResult {
	request, err := game.DecodeLocalUseItemInRoomRequest(data)
	if err != nil {
		return loginServiceResult{keepConnection: true}
	}
	result := loginServiceResult{handled: true, keepConnection: true}
	if session.UIN == 0 || request.UIN != session.UIN {
		err = fmt.Errorf("room-item UIN %d does not match session UIN %d", request.UIN, session.UIN)
	} else if server.accountContestActive(session.UIN) {
		err = fmt.Errorf("赛事内禁止主动使用道具")
	} else if request.ItemID == 0 || request.ItemID > math.MaxUint16 {
		err = fmt.Errorf("room-item ID %d is outside inventory range", request.ItemID)
	} else if server.playerStore == nil {
		err = fmt.Errorf("player store is unavailable")
	}
	var changed []game.ItemInfo
	inventoryChanged := false
	if err == nil {
		if _, isVIPStock := persistence.VIPStockDuration(uint16(request.ItemID)); isVIPStock {
			players, serviceErr := server.players()
			if serviceErr != nil {
				err = serviceErr
			} else if session.CurrentGameID != 0 {
				err = fmt.Errorf("VIP card requires an out-of-match session")
			} else {
				var profile game.PlayerProfile
				profile, changed, _, err = players.ActivateVIPCard(context.Background(), session.UIN, uint16(request.ItemID), now)
				if err == nil {
					inventoryChanged = true
					session.replaceProfile(profile)
					server.syncPrimarySessionProfile(session, session.UIN, profile)
				}
			}
		} else if timedKind, _, timed := persistence.TimedEffectSpec(uint16(request.ItemID)); timed {
			players, serviceErr := server.players()
			if serviceErr != nil {
				err = serviceErr
			} else if session.CurrentGameID != 0 {
				err = fmt.Errorf("timed card requires an out-of-match session")
			} else {
				var profile game.PlayerProfile
				profile, changed, _, err = players.ActivateTimedCard(context.Background(), session.UIN, uint16(request.ItemID), now)
				// Activation may commit before the profile reload fails. Invalidate
				// even then so the durable paid bonus cannot remain hidden all day.
				if timedKind == persistence.TimedEffectChatTome {
					server.invalidateChatTomeBonus(session.UIN)
				}
				if err == nil {
					inventoryChanged = true
					session.replaceProfile(profile)
					server.syncPrimarySessionProfile(session, session.UIN, profile)
				}
			}
		} else if roomMarriageRing(request.ItemID) {
			_, err = server.playerStore.EquipMarriageRing(context.Background(), session.UIN, uint16(request.ItemID))
		} else {
			if server.combineCatalog == nil {
				err = fmt.Errorf("combine recipe catalog is unavailable")
			} else if _, found := server.combineCatalog.LookupBook(uint16(request.ItemID)); !found {
				err = fmt.Errorf("room item %d has no confirmed use handler", request.ItemID)
			} else {
				_, err = itemuse.Resolve(itemuse.Intent{
					Path: itemuse.PathRoomInventory, Context: sessionInventoryItemUseContext(session),
					ItemID: request.ItemID, Kind: "craft-recipe",
				})
				if err == nil {
					players, serviceErr := server.players()
					if serviceErr != nil {
						err = serviceErr
					} else {
						var profile game.PlayerProfile
						var learned game.ItemInfo
						learned, profile, err = players.LearnCombineRecipe(context.Background(), session.UIN, server.combineCatalog, uint16(request.ItemID))
						if err == nil {
							changed = []game.ItemInfo{learned}
							inventoryChanged = true
							session.replaceProfile(profile)
							server.syncPrimarySessionProfile(session, session.UIN, session.Profile)
						}
					}
				}
			}
		}
	}
	resultID := uint16(0)
	if err != nil {
		resultID = 1
		result.result = "room_item_rejected"
		server.log(logEvent{
			Level: "warn", Event: "room_inventory_item_rejected", ConnectionID: connectionID,
			AccountID: fmt.Sprint(request.UIN), MessageID: fmt.Sprintf("0x%04X", game.UseItemInRoomCommand),
			Result: "rejected", ErrorContext: err.Error(),
		})
	} else {
		if _, isVIPStock := persistence.VIPStockDuration(uint16(request.ItemID)); isVIPStock {
			result.result = fmt.Sprintf("vip_card_%d_activated", request.ItemID)
		} else if _, _, timed := persistence.TimedEffectSpec(uint16(request.ItemID)); timed {
			result.result = fmt.Sprintf("timed_card_%d_activated", request.ItemID)
		} else if roomMarriageRing(request.ItemID) {
			result.result = fmt.Sprintf("marriage_ring_%d_equipped", request.ItemID)
		} else {
			result.result = fmt.Sprintf("combine_book_%d_learned", request.ItemID)
		}
	}
	result.response, err = game.BuildLocalUseItemInRoomResponse(data, resultID)
	if err != nil {
		result.response = nil
		server.log(logEvent{Level: "error", Event: "room_inventory_item_response_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
		return result
	}
	if resultID == 0 && inventoryChanged {
		result.followUp, err = game.BuildLocalPlayerItemAddNotification(data, game.PlayerItemAddNotification{
			UIN: session.UIN, Time: uint32(now.Unix()), SourceUIN: session.UIN, Items: changed,
		})
		if err != nil {
			result.followUp = nil
			server.log(logEvent{Level: "warn", Event: "combine_book_refresh_failed", ConnectionID: connectionID, ErrorContext: err.Error()})
		} else {
			result.followUpResult = fmt.Sprintf("room_item_%d_inventory_refresh", request.ItemID)
		}
	}
	return result
}
