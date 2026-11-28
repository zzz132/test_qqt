package probe

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Both operations are consumed as private feature commands. Only the server's
// authenticated raw notice receiver handles their machine-readable replies.
func (server *Server) handlePetCardSaleCommand(session *connectionSession, response []byte, args []string, inRoom bool) protocolMessageResult {
	uin := uint32(0)
	if session != nil {
		uin = session.UIN
	}
	itemID := uint16(0)
	token := "-"
	operation := ""
	if len(args) > 1 {
		operation = args[1]
	}
	counted := operation == "quote-count" || operation == "sell-count"
	count := uint32(1)
	countOK := true
	if counted {
		countOK = false
		if len(args) >= 4 {
			if n, err := strconv.ParseUint(args[3], 10, 32); err == nil && n > 0 && n <= uint64(persistence.MaxPetCardSaleCount) {
				count, countOK = uint32(n), true
			}
		}
	}
	if len(args) >= 3 {
		if n, err := strconv.ParseUint(args[2], 10, 16); err == nil {
			itemID = uint16(n)
		}
	}
	tokenIndex := 3
	if counted {
		tokenIndex = 4
	}
	if len(args) == tokenIndex+1 && len(args[tokenIndex]) == 32 {
		if _, err := hex.DecodeString(args[tokenIndex]); err == nil {
			token = args[tokenIndex]
		}
	}
	isQuote := operation == "quote" && len(args) == 3 || operation == "quote-count" && len(args) == 4 && countOK
	isSell := operation == "sell" && len(args) == 4 || operation == "sell-count" && len(args) == 5 && countOK
	notice := func(kind string, id uint16, token string, price, inventory uint32, final int64, count uint32) string {
		if counted {
			return fmt.Sprintf("%s_count|%d|%s|%d|%d|%d|%d", kind, id, token, price, inventory, final, count)
		}
		return fmt.Sprintf("%s|%d|%s|%d|%d|%d", kind, id, token, price, inventory, final)
	}
	message := fmt.Sprintf("error|%d|%s|bad_request", itemID, token)
	var after func()
	if session != nil && session.UIN != 0 {
		if inRoom || session.RoomID != 0 || session.CurrentGameID != 0 || server.accountContestActive(session.UIN) {
			message = fmt.Sprintf("error|%d|%s|lobby_only", itemID, token)
		} else if itemID != 0 && (isQuote || isSell && token != "-") {
			players, err := server.players()
			if err != nil {
				message = fmt.Sprintf("error|%d|%s|unavailable", itemID, token)
			} else if isQuote {
				quote, err := players.QuotePetCardSaleCount(context.Background(), session.UIN, itemID, count)
				if err != nil {
					message = petCardSaleError(itemID, token, err)
				} else {
					message = notice("quote", quote.ItemID, quote.Token, quote.Price, quote.Quantity, quote.ExpiresUnix, quote.Count)
				}
			} else {
				sold, profile, err := players.SellPetCardCount(context.Background(), session.UIN, itemID, count, token)
				if err != nil {
					message = petCardSaleError(itemID, token, err)
				} else {
					session.replaceProfile(profile)
					server.syncPrimarySessionProfile(session, session.UIN, profile)
					message = notice("sold", itemID, token, sold.Price, sold.Item.NumOfItem, int64(sold.Balance), sold.Count)
					uin := session.UIN
					after = func() {
						err := players.WithPetCardSaleProjection(context.Background(), uin, itemID, func(current game.PlayerProfile, item game.ItemInfo) {
							server.sendUINNotification(uin, "qqt_pet_card_sale_balance", func(template []byte) ([]byte, error) {
								return game.BuildLocalGameMoneyNotificationFromRequest(template, game.GameMoneyNotification{Money: current.GameInfo.Money, UIN: uin})
							})
							// The projection already holds the account mutation lock.
							// Publish its snapshot without entering PlayerService again.
							if err := server.enqueuePrimaryInventorySnapshot(uin, 0, []game.ItemInfo{item}, current); err != nil {
								server.log(logEvent{Level: "warn", Event: "committed_inventory_refresh_failed", AccountID: fmt.Sprint(uin), ErrorContext: err.Error()})
							}
							message := notice("sold", itemID, token, sold.Price, item.NumOfItem, int64(current.GameInfo.Money), sold.Count)
							server.sendUINNotification(uin, "qqt_pet_card_sale_result", func(template []byte) ([]byte, error) {
								return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_SALE|%d|%s", uin, message))
							})
						})
						if err != nil {
							server.sendUINNotification(uin, "qqt_pet_card_sale_retry", func(template []byte) ([]byte, error) {
								return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_SALE|%d|error|%d|%s|retry", uin, itemID, token))
							})
						} else {
							// The retail 0x0094 callback does not update the wallet.
							// Read committed state through the native 0x009B path,
							// including token replays that repair a lost notification.
							server.scheduleCommittedCurrencyRefresh(uin)
						}
					}
				}
			}
		}
	}
	return protocolMessageResult{handled: true, response: response, result: "qqt_pet_card_sale", postResponse: func() {
		if uin == 0 {
			return
		}
		// Absolute inventory/money notifications are reissued even for a replay;
		// a lost earlier packet cannot require a second sale to repair the UI.
		if after != nil {
			after()
			return
		}
		server.sendUINNotification(uin, "qqt_pet_card_sale_result", func(template []byte) ([]byte, error) {
			return game.BuildLocalRawSectionChatNotification(template, fmt.Sprintf("QQT_PET_SALE|%d|%s", uin, message))
		})
	}}
}

func petCardSaleError(itemID uint16, token string, err error) string {
	code := "retry" // Includes failures after commit: retry the SAME token.
	switch {
	case errors.Is(err, persistence.ErrPetCardNotSellable):
		code = "not_sellable"
	case errors.Is(err, persistence.ErrInventoryItemMissing):
		code = "missing"
	case errors.Is(err, persistence.ErrPetCardQuote):
		code = "quote_invalid"
	case errors.Is(err, persistence.ErrPetCardMoneyLimit):
		code = "money_limit"
	case errors.Is(err, persistence.ErrPetCardSaleCount):
		code = "invalid_quantity"
	}
	return fmt.Sprintf("error|%d|%s|%s", itemID, token, code)
}
