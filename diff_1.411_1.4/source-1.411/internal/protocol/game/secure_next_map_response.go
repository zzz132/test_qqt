package game

import "fmt"

// BuildLocalGameNextMapSuccessForRequest replies to an already authenticated
// request. It reads only the original envelope/event metadata: the new body
// is ciphertext and must never be interpreted by the legacy next-map parser.
func BuildLocalGameNextMapSuccessForRequest(requestPacket []byte, nextRequest GameNextMapRequest) ([]byte, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return nil, err
	}
	if request.Command != GameEventRequestCommand || nextRequest.PlayerID == 0 {
		return nil, fmt.Errorf("invalid authenticated next-map response context")
	}
	event, err := ParseGameEventPayload(request.Plaintext[localInnerHeaderSize:])
	if err != nil {
		return nil, err
	}
	if event.Schema != RequestSecureGameNextMap && event.Schema != RequestGameNextMap {
		return nil, fmt.Errorf("invalid next-map response schema")
	}
	if event.UIN != request.EnvelopeUIN {
		return nil, fmt.Errorf("next-map account does not match packet envelope")
	}
	payload, err := marshalGameEventPayload(event.UIN, event.ClientTag, ResponseGameNextMap, []byte{0, 0, 0})
	if err != nil {
		return nil, err
	}
	return buildLocalResponse(requestPacket, request, GameEventRequestCommand, payload, nil)
}

// BuildLocalGameNextMapNotifyForRequest is the authenticated-body counterpart
// of the legacy builder. The exact encrypted request remains the template for
// original sequence/ST metadata; only its body parser is bypassed.
func BuildLocalGameNextMapNotifyForRequest(requestPacket []byte, roomID uint16, sequence uint32, data GameBeginData, nextRequest GameNextMapRequest) ([]byte, error) {
	request, err := decodeLocalPacket(requestPacket)
	if err != nil {
		return nil, err
	}
	if request.Command != GameEventRequestCommand || nextRequest.PlayerID == 0 {
		return nil, fmt.Errorf("invalid authenticated next-map notification context")
	}
	event, err := ParseGameEventPayload(request.Plaintext[localInnerHeaderSize:])
	if err != nil {
		return nil, err
	}
	if (event.Schema != RequestSecureGameNextMap && event.Schema != RequestGameNextMap) || event.UIN != request.EnvelopeUIN {
		return nil, fmt.Errorf("invalid next-map notification event context")
	}
	return buildLocalGameNextMapNotification(requestPacket, request, roomID, sequence, data, nil)
}
