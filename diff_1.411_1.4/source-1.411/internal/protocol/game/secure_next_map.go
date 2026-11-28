package game

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
)

const (
	// The encrypted request is still REQUEST_PLAY opaque GameData. Native TDR
	// must serialize the legacy body before the client adapter seals it; this
	// ID is intentionally not sent through the original type registry.
	RequestSecureGameNextMap uint16 = 0xA178
	secureNextMapVersion            = 1
	secureNextMapHeaderSize         = 39
	secureNextMapBodySize           = secureNextMapHeaderSize + 14 + 16
)

type SecureNextMapContext struct {
	SessionID   [16]byte
	UIN         uint32
	ClientTag   uint32
	RoomID      uint16
	GameID      uint32
	StageGameID uint32
	MapID       uint32
}

func (context SecureNextMapContext) validate() error {
	if context.SessionID == ([16]byte{}) || context.UIN == 0 || context.RoomID == 0 || context.GameID == 0 || context.StageGameID == 0 || context.MapID == 0 {
		return fmt.Errorf("secure next-map context requires a session, UIN, room, match, stage, and map")
	}
	return nil
}

// SealSecureNextMap emits a new schema with AES-256-GCM authentication and
// encryption. Sequence must increase for the entire login lifetime, including
// across matches; never reset it while reusing a key. No nonce is random: the
// domain marker and monotonic counter make nonce uniqueness explicit.
func SealSecureNextMap(context SecureNextMapContext, sequence uint64, request GameNextMapRequest, key []byte) (GameEvent, error) {
	if err := context.validate(); err != nil {
		return GameEvent{}, err
	}
	if sequence == 0 || request.PlayerID == 0 {
		return GameEvent{}, fmt.Errorf("secure next-map sequence and player must be non-zero")
	}
	box, err := nextMapAEAD(key)
	if err != nil {
		return GameEvent{}, err
	}
	header := secureNextMapHeader(context, sequence)
	plaintext := make([]byte, 14)
	binary.BigEndian.PutUint16(plaintext[0:2], request.PlayerID)
	binary.BigEndian.PutUint32(plaintext[2:6], request.ClientTime)
	binary.BigEndian.PutUint32(plaintext[6:10], request.ContinueID)
	binary.BigEndian.PutUint32(plaintext[10:14], request.NextMapID)
	nonce := nextMapNonce(sequence)
	sealed := box.Seal(header, nonce[:], plaintext, nextMapAAD(context, header))
	clear(plaintext)
	return GameEvent{UIN: context.UIN, ClientTag: context.ClientTag, Schema: RequestSecureGameNextMap, Body: sealed}, nil
}

// OpenSecureNextMap only authenticates and decrypts. A connection-owned replay
// guard must consume the returned counter after successful authentication and
// reject counters at or below its previous value. Objective map-clear checks
// remain mandatory after decryption; an authenticated client is not trusted to
// decide that a map has been completed.
func OpenSecureNextMap(context SecureNextMapContext, event GameEvent, key []byte) (GameNextMapRequest, uint64, error) {
	if err := context.validate(); err != nil {
		return GameNextMapRequest{}, 0, err
	}
	if event.Schema != RequestSecureGameNextMap || event.UIN != context.UIN || event.ClientTag != context.ClientTag || len(event.Body) != secureNextMapBodySize || event.Body[0] != secureNextMapVersion {
		return GameNextMapRequest{}, 0, fmt.Errorf("invalid secure next-map envelope")
	}
	header := event.Body[:secureNextMapHeaderSize]
	sequence := binary.BigEndian.Uint64(header[31:39])
	if sequence == 0 || subtle.ConstantTimeCompare(header, secureNextMapHeader(context, sequence)) != 1 {
		return GameNextMapRequest{}, 0, fmt.Errorf("secure next-map session or stage mismatch")
	}
	box, err := nextMapAEAD(key)
	if err != nil {
		return GameNextMapRequest{}, 0, err
	}
	nonce := nextMapNonce(sequence)
	plaintext, err := box.Open(nil, nonce[:], event.Body[secureNextMapHeaderSize:], nextMapAAD(context, header))
	if err != nil {
		return GameNextMapRequest{}, 0, fmt.Errorf("authenticate secure next-map: %w", err)
	}
	defer clear(plaintext)
	request, err := ParseGameNextMapRequest(GameEvent{Schema: RequestGameNextMap, Body: plaintext})
	if err != nil {
		return GameNextMapRequest{}, 0, err
	}
	return request, sequence, nil
}

func nextMapAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secure next-map requires a 256-bit session key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func secureNextMapHeader(context SecureNextMapContext, sequence uint64) []byte {
	header := make([]byte, secureNextMapHeaderSize)
	header[0] = secureNextMapVersion
	copy(header[1:17], context.SessionID[:])
	binary.BigEndian.PutUint16(header[17:19], context.RoomID)
	binary.BigEndian.PutUint32(header[19:23], context.GameID)
	binary.BigEndian.PutUint32(header[23:27], context.StageGameID)
	binary.BigEndian.PutUint32(header[27:31], context.MapID)
	binary.BigEndian.PutUint64(header[31:39], sequence)
	return header
}

func nextMapNonce(sequence uint64) [12]byte {
	nonce := [12]byte{'N', 'X', 'M', '1'}
	binary.BigEndian.PutUint64(nonce[4:], sequence)
	return nonce
}

func nextMapAAD(context SecureNextMapContext, header []byte) []byte {
	aad := append([]byte("QQTang secure next-map v1\x00"), byte(RequestSecureGameNextMap>>8), byte(RequestSecureGameNextMap&0xFF))
	aad = binary.BigEndian.AppendUint32(aad, context.UIN)
	aad = binary.BigEndian.AppendUint32(aad, context.ClientTag)
	return append(aad, header...)
}
