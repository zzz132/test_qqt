package game

import (
	"encoding/binary"
	"fmt"

	"qqtang/internal/shopauth"
)

// DecodeShopAuthenticatedRequest extracts the proof and restores an otherwise
// identical request for the existing typed decoders. It does not authorize it.
func DecodeShopAuthenticatedRequest(packet []byte) ([]byte, shopauth.Proof, bool, error) {
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return nil, shopauth.Proof{}, false, err
	}
	payload, proof, present, err := shopauth.Split(decoded.Plaintext[localInnerHeaderSize:])
	if err != nil {
		return nil, proof, present, err
	}
	if !present {
		return packet, proof, false, nil
	}
	if len(payload) < 4 || binary.BigEndian.Uint32(payload[:4]) != decoded.EnvelopeUIN {
		return nil, proof, true, fmt.Errorf("shop payload identity does not match its envelope")
	}
	stripped, err := buildLocalMessage(packet, decoded, decoded.Command, payload, nil, false, nil)
	return stripped, proof, true, err
}

// SealShopRequestForTest is also useful to protocol interoperability tooling;
// it signs exactly the same payload and routing fields as the native encoder.
func SealShopRequestForTest(packet []byte, master []byte, identity [16]byte, counter uint64, expires int64, schema uint32) ([]byte, error) {
	decoded, err := decodeLocalPacket(packet)
	if err != nil {
		return nil, err
	}
	section := binary.BigEndian.Uint16(decoded.Plaintext[12:14])
	payload, err := shopauth.Seal(master, identity, counter, expires, decoded.EnvelopeUIN, decoded.Command, section, schema, decoded.Plaintext[localInnerHeaderSize:], decoded.Plaintext[:localInnerHeaderSize])
	if err != nil {
		return nil, err
	}
	return buildLocalMessage(packet, decoded, decoded.Command, payload, nil, false, nil)
}
