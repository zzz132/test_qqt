package game

import (
	"encoding/binary"
	"fmt"
)

const (
	// The transaction-center client uses one bidirectional command for its
	// account-item refresh. The payload schemas are owned by QQTDealer rather
	// than the ordinary item-shop module.
	DealCommitByUINRequestSchema  = 0x0BD1
	DealCommitByUINResponseSchema = 0x0BD2

	dealCommitByUINRequestSize  = 16
	dealCommitByUINResponseSize = 18
)

// DealCommitByUINRequest is the fixed request sent after LoginDeal receives
// the config-file response. The last field selects the item category; the
// local client currently sends category 7.
type DealCommitByUINRequest struct {
	UIN        uint32
	ClientTime uint32
	SourceUIN  uint32
	ItemType   uint32
}

// DecodeLocalDealCommitByUINRequest validates the native transaction-center
// request and binds its account identity to the local packet envelope.
func DecodeLocalDealCommitByUINRequest(packet []byte) (DealCommitByUINRequest, error) {
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return DealCommitByUINRequest{}, err
	}
	if decoded.Command != DealCommitByUINCommand {
		return DealCommitByUINRequest{}, fmt.Errorf("deal commit command 0x%04X, want 0x%04X", decoded.Command, DealCommitByUINCommand)
	}
	payload := decoded.Plaintext[localInnerHeaderSize:]
	if len(payload) != dealCommitByUINRequestSize {
		return DealCommitByUINRequest{}, fmt.Errorf("deal commit request payload length %d, want %d", len(payload), dealCommitByUINRequestSize)
	}
	request := DealCommitByUINRequest{
		UIN:        binary.BigEndian.Uint32(payload[0:4]),
		ClientTime: binary.BigEndian.Uint32(payload[4:8]),
		SourceUIN:  binary.BigEndian.Uint32(payload[8:12]),
		ItemType:   binary.BigEndian.Uint32(payload[12:16]),
	}
	if request.UIN == 0 || request.UIN != decoded.EnvelopeUIN {
		return DealCommitByUINRequest{}, fmt.Errorf("deal commit UIN %d does not match envelope UIN %d", request.UIN, decoded.EnvelopeUIN)
	}
	return request, nil
}

// BuildLocalDealCommitByUINSuccess returns an empty successful item snapshot.
// QQTDealer clears its pending transaction state only after receiving this
// response. The 18-byte prefix is the zero-item form of RESPONSE_ITEM_BYUIN;
// no item records follow the final count field.
func BuildLocalDealCommitByUINSuccess(packet []byte) ([]byte, error) {
	request, err := DecodeLocalDealCommitByUINRequest(packet)
	if err != nil {
		return nil, err
	}
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, dealCommitByUINResponseSize)
	binary.BigEndian.PutUint32(payload[0:4], request.UIN)
	// Bytes 4..6 are the native result code. Zero is success.
	// Bytes 6..10 identify the account whose item list was queried.
	binary.BigEndian.PutUint32(payload[6:10], request.UIN)
	// Bytes 10..14 are the item category used by QQTDealer's callback.
	binary.BigEndian.PutUint32(payload[10:14], request.ItemType)
	// Bytes 14..18 are zero for this empty snapshot; no item records follow.
	return buildLocalResponse(packet, decoded, DealCommitByUINCommand, payload, nil)
}
