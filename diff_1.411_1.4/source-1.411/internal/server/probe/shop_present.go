package probe

import (
	"fmt"

	"qqtang/internal/protocol/game"
)

// Gift rejection deliberately precedes auxiliary-session binding, catalog
// lookup and player-service access. Even an old client, replayed raw request,
// unknown recipient or unavailable store cannot cause a debit, grant or save.
func (server *Server) handleShopPresentMessage(connectionID string, data []byte) ([]byte, string, bool) {
	inspection, err := game.InspectLocalPacket(data)
	if err != nil || inspection.Command != game.ShopPresentCommand {
		return nil, "", false
	}
	request, decodeErr := game.DecodeLocalShopPresentRequest(data)
	result := "disabled"
	errorContext := ""
	if decodeErr != nil {
		result = "disabled_malformed_request"
		errorContext = decodeErr.Error()
	} else {
		result = fmt.Sprintf("disabled_pay_type_%d_mixed_%d_commodity_%d_requested_recipient_%d",
			request.PayType, request.AgreeMixedPayment, request.CommodityID, request.RecipientUIN)
	}
	response, buildErr := game.BuildLocalShopPresentDisabledResponse(data)
	if buildErr != nil {
		server.log(logEvent{
			Level: "error", Event: "shop_present_response_failed", ConnectionID: connectionID,
			AccountID: fmt.Sprint(inspection.EnvelopeUIN), MessageID: fmt.Sprintf("0x%04X", game.ShopPresentCommand),
			Result: result, ErrorContext: buildErr.Error(),
		})
		return nil, "qqt_shop_present_response_failed", true
	}
	server.log(logEvent{
		Level: "warn", Event: "shop_present_rejected", ConnectionID: connectionID,
		AccountID: fmt.Sprint(inspection.EnvelopeUIN), MessageID: fmt.Sprintf("0x%04X", game.ShopPresentCommand),
		Result: result, ErrorContext: errorContext,
	})
	return response, "qqt_shop_present_disabled", true
}
