package probe

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func isCombineBatchCommand(content string) bool {
	command, ok := normalizePlayerFeatureCommand(content)
	args := strings.Fields(command)
	return ok && len(args) > 0 && args[0] == "combine"
}

func combineBatchStatus(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, persistence.ErrCombineBatchInvalid):
		return "invalid"
	case errors.Is(err, persistence.ErrRecipeNotLearned):
		return "book"
	case errors.Is(err, persistence.ErrInventoryItemMissing):
		return "materials"
	case errors.Is(err, persistence.ErrInventoryKindLimitReached), errors.Is(err, persistence.ErrCombineProductFull):
		return "full"
	default:
		// An unknown error can occur after commit. The client must keep the
		// same operation ID and retry, not start another batch automatically.
		return "unknown"
	}
}

func (server *Server) handleCombineBatchCommand(session *connectionSession, packet, response []byte, args []string) protocolMessageResult {
	result := protocolMessageResult{handled: true, response: response, result: "combine_batch_invalid"}
	if len(args) != 4 || session == nil || session.UIN == 0 {
		return result
	}
	request, err := game.DecodeLocalSectionChatRequest(packet)
	if err != nil || request.UIN != session.UIN {
		return result
	}
	product, e1 := strconv.ParseUint(args[1], 10, 16)
	count, e2 := strconv.ParseUint(args[2], 10, 32)
	requestID := args[3]
	if len(requestID) != 32 {
		return result
	}
	if _, err := hex.DecodeString(requestID); err != nil {
		return result
	}
	status := "invalid"
	var operationErr error
	if session.CurrentGameID != 0 {
		status = "in_game"
	} else if e1 == nil && e2 == nil && product != 0 && count > 0 && count <= uint64(persistence.CombineBatchMaximum) {
		players, err := server.players()
		operationErr = err
		if err == nil {
			combined, err := players.CombineBatch(context.Background(), session.UIN, server.combineCatalog, uint16(product), uint32(count), requestID)
			operationErr = err
			if err == nil {
				session.replaceProfile(combined.Profile)
				// Native inventory must receive absolute quantities before the UI
				// consumes the success receipt and refreshes the material panel.
				result.beforeResponse, operationErr = game.BuildLocalPlayerItemAddNotification(packet, game.PlayerItemAddNotification{
					UIN: session.UIN, SourceUIN: session.UIN, Time: uint32(time.Now().Unix()), Items: combined.Items,
				})
				result.beforeResult = "combine_batch_inventory"
			}
		}
		status = combineBatchStatus(operationErr)
	}
	message := fmt.Sprintf("QQT_COMBINE|%d|%s|%s|%d|%d", session.UIN, requestID, status, product, count)
	result.followUp, _ = game.BuildLocalRawSectionChatNotification(packet, message)
	result.followUpResult = "combine_batch_receipt"
	result.result = "combine_batch_" + status
	event := logEvent{Level: "info", Event: "combine_batch", AccountID: fmt.Sprint(session.UIN), Result: message}
	if operationErr != nil {
		event.Level, event.ErrorContext = "warn", operationErr.Error()
	}
	server.log(event)
	return result
}
