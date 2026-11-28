package game

import (
	"encoding/binary"
	"fmt"
)

const (
	ShopPresentRequestSchema   uint32 = 0x040E
	ShopPresentResponseSchema  uint32 = 0x07F6
	ShopPresentResultFailed    uint16 = 1
	ShopPresentDisabledMessage        = "商城赠送功能已关闭"

	shopPresentRequestMinimumSize = 27
	shopPresentResponseSize       = 138
	shopPresentResultStringSize   = 128
)

// ShopPresentRequest mirrors REQUEST_PRESENT in the original QQTMsgData.bin.
// Both BuyCommodity and PresentCommodity send DealType=2; only the transport
// command and this request's recipient distinguish a gift from a purchase.
type ShopPresentRequest struct {
	UIN               uint32
	ClientTime        uint32
	CommodityID       uint32
	DealType          ShopDealType
	PayType           ShopPaymentMethod
	RecipientUIN      uint32
	AttachInfo        []byte
	ClientVersion     uint32
	AgreeMixedPayment uint16
}

func DecodeLocalShopPresentRequest(requestPacket []byte) (ShopPresentRequest, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return ShopPresentRequest{}, err
	}
	if request.Command != ShopPresentCommand {
		return ShopPresentRequest{}, fmt.Errorf("shop-present command 0x%04X, want 0x%04X", request.Command, ShopPresentCommand)
	}
	payload := request.Plaintext[localInnerHeaderSize:]
	if len(payload) < shopPresentRequestMinimumSize {
		return ShopPresentRequest{}, fmt.Errorf("shop-present request payload length %d, want at least %d", len(payload), shopPresentRequestMinimumSize)
	}
	// AttachInfo is a counted byte vector, not a fixed 256-byte wire buffer.
	// The trailing version and mixed-payment flag follow the transmitted bytes.
	noteLength := int(payload[20])
	if len(payload) != shopPresentRequestMinimumSize+noteLength {
		return ShopPresentRequest{}, fmt.Errorf("shop-present request payload length %d, want %d", len(payload), shopPresentRequestMinimumSize+noteLength)
	}
	decoded := ShopPresentRequest{
		UIN:               binary.BigEndian.Uint32(payload[0:4]),
		ClientTime:        binary.BigEndian.Uint32(payload[4:8]),
		CommodityID:       binary.BigEndian.Uint32(payload[8:12]),
		DealType:          ShopDealType(binary.BigEndian.Uint16(payload[12:14])),
		PayType:           ShopPaymentMethod(binary.BigEndian.Uint16(payload[14:16])),
		RecipientUIN:      binary.BigEndian.Uint32(payload[16:20]),
		AttachInfo:        append([]byte(nil), payload[21:21+noteLength]...),
		ClientVersion:     binary.BigEndian.Uint32(payload[21+noteLength : 25+noteLength]),
		AgreeMixedPayment: binary.BigEndian.Uint16(payload[25+noteLength : 27+noteLength]),
	}
	if decoded.UIN == 0 || decoded.UIN != request.EnvelopeUIN {
		return ShopPresentRequest{}, fmt.Errorf("shop-present UIN %d does not match envelope UIN %d", decoded.UIN, request.EnvelopeUIN)
	}
	return decoded, nil
}

// BuildLocalShopPresentDisabledResponse only builds a failure ACK. It requires
// a valid encrypted envelope but also answers malformed gift bodies: rejecting
// a disabled operation must never fall through to purchase settlement or leave
// the native shop waiting for a callback. No account or catalog lookup is needed.
func BuildLocalShopPresentDisabledResponse(requestPacket []byte) ([]byte, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return nil, err
	}
	if request.Command != ShopPresentCommand {
		return nil, fmt.Errorf("shop-present command 0x%04X, want 0x%04X", request.Command, ShopPresentCommand)
	}
	message, err := encodeLegacyGBKText(ShopPresentDisabledMessage, shopPresentResultStringSize-1)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, shopPresentResponseSize)
	binary.BigEndian.PutUint16(payload[0:2], ShopPresentResultFailed)
	copy(payload[2:130], message)
	requestPayload := request.Plaintext[localInnerHeaderSize:]
	if len(requestPayload) >= 16 {
		copy(payload[130:134], requestPayload[12:16])
	}
	// PayMoney stays zero. RESPONSE_PRESENT has no item IDs or balance fields.
	return buildLocalResponse(requestPacket, request, ShopPresentCommand, payload, nil)
}
