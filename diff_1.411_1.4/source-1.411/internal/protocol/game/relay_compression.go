package game

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
)

const (
	RelayCompressionControlSize      = 87
	RelayCompressionHello       byte = 1
	RelayCompressionAck         byte = 2
	RelayCompressionConfirm     byte = 3
	RelayCompressionOverhead         = 34 // 6-byte header, 12-byte nonce, 16-byte GCM tag.
)

var (
	relayCompressionControlDomain = []byte("QQTang relay codec control v1\x00")
	relayCompressionKeyDomain     = []byte("QQTang relay codec data key v1\x00")
	relayCompressionDataDomain    = []byte("QQTang relay codec data v1\x00")
)

// HELLO nonce identifies the receiver's socket/player/stage context, not an
// event. ACK/CONFIRM use a fresh server challenge in that same field. Counter
// belongs to the whole login and does not reset on room/stage changes.
type RelayCompressionControl struct {
	Kind     byte
	Identity [16]byte
	UIN      uint32
	PlayerID uint16
	GameID   uint32
	Counter  uint64
	Nonce    [16]byte
}

func (p RelayCompressionControl) valid() bool {
	return (p.Kind == RelayCompressionHello || p.Kind == RelayCompressionAck || p.Kind == RelayCompressionConfirm) &&
		p.Identity != ([16]byte{}) && p.UIN != 0 && p.PlayerID != 0 && p.GameID != 0 &&
		p.Counter != 0 && p.Nonce != ([16]byte{})
}

func IsRelayCompressionControl(data []byte) bool {
	return len(data) >= 4 && string(data[:4]) == "QRC1"
}

func IsRelayCompressedData(data []byte) bool {
	return len(data) >= 4 && string(data[:4]) == "QRZ1"
}

func DecodeRelayCompressionControl(data []byte) (RelayCompressionControl, error) {
	var p RelayCompressionControl
	if len(data) != RelayCompressionControlSize || !IsRelayCompressionControl(data) {
		return p, fmt.Errorf("invalid relay compression control length or magic")
	}
	p.Kind = data[4]
	copy(p.Identity[:], data[5:21])
	p.UIN = binary.BigEndian.Uint32(data[21:25])
	p.PlayerID = binary.BigEndian.Uint16(data[25:27])
	p.GameID = binary.BigEndian.Uint32(data[27:31])
	p.Counter = binary.BigEndian.Uint64(data[31:39])
	copy(p.Nonce[:], data[39:55])
	if !p.valid() {
		return RelayCompressionControl{}, fmt.Errorf("incomplete relay compression context")
	}
	return p, nil
}

func SealRelayCompressionControl(p RelayCompressionControl, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("relay compression requires login key")
	}
	data := make([]byte, RelayCompressionControlSize)
	copy(data, "QRC1")
	data[4] = p.Kind
	copy(data[5:21], p.Identity[:])
	binary.BigEndian.PutUint32(data[21:25], p.UIN)
	binary.BigEndian.PutUint16(data[25:27], p.PlayerID)
	binary.BigEndian.PutUint32(data[27:31], p.GameID)
	binary.BigEndian.PutUint64(data[31:39], p.Counter)
	copy(data[39:55], p.Nonce[:])
	if _, err := DecodeRelayCompressionControl(data); err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(relayCompressionControlDomain)
	mac.Write(data[:55])
	copy(data[55:], mac.Sum(nil))
	return data, nil
}

func OpenRelayCompressionControl(data, key []byte) (RelayCompressionControl, error) {
	p, err := DecodeRelayCompressionControl(data)
	if err != nil {
		return p, err
	}
	expected, err := SealRelayCompressionControl(p, key)
	if err != nil || !hmac.Equal(data[55:], expected[55:]) {
		return RelayCompressionControl{}, fmt.Errorf("relay compression control authentication failed")
	}
	return p, nil
}

func relayCompressionAEAD(p RelayCompressionControl, key []byte) (cipher.AEAD, error) {
	if !p.valid() || p.Kind != RelayCompressionHello || len(key) != 32 {
		return nil, fmt.Errorf("invalid relay compression key context")
	}
	context := make([]byte, 42)
	copy(context, p.Identity[:])
	binary.BigEndian.PutUint32(context[16:20], p.UIN)
	binary.BigEndian.PutUint16(context[20:22], p.PlayerID)
	binary.BigEndian.PutUint32(context[22:26], p.GameID)
	copy(context[26:], p.Nonce[:])
	mac := hmac.New(sha256.New, key)
	mac.Write(relayCompressionKeyDomain)
	mac.Write(context)
	derived := mac.Sum(nil)
	block, err := aes.NewCipher(derived)
	clear(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// SealRelayCompressedData wraps already encoded bytes. Selection happens after
// ALL authentication/encryption overhead: it never increases a gameplay packet.
func SealRelayCompressedData(p RelayCompressionControl, key, encoded []byte, originalLength int) ([]byte, bool, error) {
	return sealRelayCompressedDataWithReader(p, key, encoded, originalLength, rand.Reader)
}

func sealRelayCompressedDataWithReader(p RelayCompressionControl, key, encoded []byte, originalLength int, entropy io.Reader) ([]byte, bool, error) {
	if originalLength < 1 || originalLength > 1024 || len(encoded) == 0 || len(encoded) > 1024 {
		return nil, false, fmt.Errorf("relay compression size exceeds bound")
	}
	if len(encoded)+RelayCompressionOverhead >= originalLength {
		return nil, false, nil
	}
	box, err := relayCompressionAEAD(p, key)
	if err != nil {
		return nil, false, err
	}
	return sealRelayCompressionBox(box, encoded, originalLength, entropy)
}

func sealRelayCompressionBox(box cipher.AEAD, encoded []byte, originalLength int, entropy io.Reader) ([]byte, bool, error) {
	if originalLength < 1 || originalLength > 1024 || len(encoded) == 0 || len(encoded) > 1024 {
		return nil, false, fmt.Errorf("relay compression size exceeds bound")
	}
	if len(encoded)+RelayCompressionOverhead >= originalLength {
		return nil, false, nil
	}
	if entropy == nil {
		return nil, false, fmt.Errorf("relay compression entropy unavailable")
	}
	header := make([]byte, 6, len(encoded)+RelayCompressionOverhead)
	copy(header, "QRZ1")
	binary.BigEndian.PutUint16(header[4:6], uint16(originalLength))
	aad := append(append([]byte(nil), relayCompressionDataDomain...), header...)
	nonce := make([]byte, box.NonceSize())
	if _, err := io.ReadFull(entropy, nonce); err != nil {
		return nil, false, err
	}
	header = append(header, nonce...)
	return box.Seal(header, nonce, encoded, aad), true, nil
}

// Cache the derived AES context for one negotiated receiver, never the login
// key. Every use still checks revocation under the owning login's lock.
type RelayCompressionSealer struct {
	owner    *SecureNextMapSession
	identity [16]byte
	box      cipher.AEAD
}

func (session *SecureNextMapSession) NewRelayCompressionSealer(p RelayCompressionControl) (*RelayCompressionSealer, error) {
	if session == nil {
		return nil, fmt.Errorf("relay compression login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || p.Identity != session.identity {
		return nil, fmt.Errorf("relay compression login revoked")
	}
	box, err := relayCompressionAEAD(p, session.key[:])
	if err != nil {
		return nil, err
	}
	return &RelayCompressionSealer{owner: session, identity: p.Identity, box: box}, nil
}

func (sealer *RelayCompressionSealer) Seal(encoded []byte, originalLength int) ([]byte, bool, error) {
	if sealer == nil || sealer.owner == nil {
		return nil, false, fmt.Errorf("relay compression sealer missing")
	}
	sealer.owner.mu.Lock()
	defer sealer.owner.mu.Unlock()
	if sealer.owner.closed || sealer.owner.identity != sealer.identity {
		return nil, false, fmt.Errorf("relay compression login revoked")
	}
	return sealRelayCompressionBox(sealer.box, encoded, originalLength, rand.Reader)
}

// Authentication precedes decompression. Original native duplicates are NOT
// filtered here: their ACK/retry semantics belong to the unchanged receiver.
func OpenRelayCompressedData(p RelayCompressionControl, key, data []byte) ([]byte, int, error) {
	if !IsRelayCompressedData(data) || len(data) <= RelayCompressionOverhead || len(data) > 1024 {
		return nil, 0, fmt.Errorf("invalid relay compressed envelope")
	}
	original := int(binary.BigEndian.Uint16(data[4:6]))
	if original > 1024 || original <= len(data) {
		return nil, 0, fmt.Errorf("invalid relay compressed output bound")
	}
	box, err := relayCompressionAEAD(p, key)
	if err != nil {
		return nil, 0, err
	}
	aad := append(append([]byte(nil), relayCompressionDataDomain...), data[:6]...)
	decoded, err := box.Open(nil, data[6:18], data[18:], aad)
	if err != nil {
		return nil, 0, fmt.Errorf("relay compressed data authentication failed")
	}
	return decoded, original, nil
}

// Methods on the existing login object retain its revocation lock. No original
// login key accessor or gameplay/penalty authority is added by this transport.
func (session *SecureNextMapSession) OpenRelayCompressionControl(data []byte) (RelayCompressionControl, error) {
	if session == nil {
		return RelayCompressionControl{}, fmt.Errorf("relay compression login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return RelayCompressionControl{}, fmt.Errorf("relay compression login revoked")
	}
	p, err := OpenRelayCompressionControl(data, session.key[:])
	if err != nil || p.Identity != session.identity {
		return RelayCompressionControl{}, fmt.Errorf("relay compression login mismatch")
	}
	return p, nil
}

func (session *SecureNextMapSession) AcceptRelayCompressionControl(p RelayCompressionControl) bool {
	if session == nil {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || !p.valid() || p.Kind != RelayCompressionHello || p.Identity != session.identity || p.Counter <= session.relayCodecReceived {
		return false
	}
	session.relayCodecReceived = p.Counter
	return true
}

func (session *SecureNextMapSession) SealRelayCompressionAck(p RelayCompressionControl) ([]byte, error) {
	if session == nil {
		return nil, fmt.Errorf("relay compression login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || p.Identity != session.identity {
		return nil, fmt.Errorf("relay compression login revoked")
	}
	p.Kind = RelayCompressionAck
	return SealRelayCompressionControl(p, session.key[:])
}

func (session *SecureNextMapSession) SealRelayCompressedData(p RelayCompressionControl, encoded []byte, originalLength int) ([]byte, bool, error) {
	if session == nil {
		return nil, false, fmt.Errorf("relay compression login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || p.Identity != session.identity {
		return nil, false, fmt.Errorf("relay compression login revoked")
	}
	return SealRelayCompressedData(p, session.key[:], encoded, originalLength)
}
