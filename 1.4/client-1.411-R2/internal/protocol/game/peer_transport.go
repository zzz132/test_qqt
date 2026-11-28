package game

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
)

const (
	PeerTransportHeaderSize      = 60
	PeerTransportMACSize         = 32
	PeerTransportMaxSize         = 1200 // 1024-byte native input plus envelope fits.
	PeerOfferSize                = 100
	PeerProbeOnly           byte = 1
)

const (
	PeerHello byte = iota + 1
	PeerOffer
	PeerProbe
	PeerProbeAck
	PeerProof
	PeerReady
	PeerAudit
	PeerAuditAck
	PeerData
	PeerRelayData
	PeerPrepare
	PeerCommit
	PeerRecovery
	PeerFailure
)

var peerTransportDomain = []byte("QQTang direct transport v1\x00")
var peerOfferDomain = []byte("QQTang private direct offer v1\x00")

// A login-key authenticated server leg and a separate random per-link peer
// leg use the same bounded format. Never send the login key to another peer.
type PeerTransportPacket struct {
	Kind       byte
	Identity   [16]byte
	UIN        uint32
	PeerUIN    uint32
	PlayerID   uint16
	RoomID     uint16
	GameID     uint32
	Generation uint64
	Counter    uint64
	Payload    []byte
}

func IsPeerTransport(data []byte) bool {
	return len(data) >= 4 && bytes.Equal(data[:4], []byte("QDP1"))
}

func DecodePeerTransport(data []byte) (PeerTransportPacket, error) {
	var packet PeerTransportPacket
	if len(data) < PeerTransportHeaderSize+PeerTransportMACSize || len(data) > PeerTransportMaxSize || !IsPeerTransport(data) || data[4] != 1 || data[6] != 0 || data[7] != 0 || data[58] != 0 || data[59] != 0 {
		return packet, fmt.Errorf("invalid direct transport header")
	}
	if int(binary.BigEndian.Uint16(data[56:58])) != len(data)-PeerTransportHeaderSize-PeerTransportMACSize {
		return packet, fmt.Errorf("invalid direct transport length")
	}
	packet.Kind = data[5]
	copy(packet.Identity[:], data[8:24])
	packet.UIN = binary.BigEndian.Uint32(data[24:28])
	packet.PeerUIN = binary.BigEndian.Uint32(data[28:32])
	packet.PlayerID = binary.BigEndian.Uint16(data[32:34])
	packet.RoomID = binary.BigEndian.Uint16(data[34:36])
	packet.GameID = binary.BigEndian.Uint32(data[36:40])
	packet.Generation = binary.BigEndian.Uint64(data[40:48])
	packet.Counter = binary.BigEndian.Uint64(data[48:56])
	packet.Payload = data[PeerTransportHeaderSize : len(data)-PeerTransportMACSize]
	if packet.Kind < PeerHello || packet.Kind > PeerFailure || packet.Identity == ([16]byte{}) || packet.UIN == 0 || packet.PlayerID == 0 || packet.Counter == 0 {
		return PeerTransportPacket{}, fmt.Errorf("invalid direct transport identity")
	}
	if packet.Kind != PeerHello && (packet.RoomID == 0 || packet.GameID == 0 || packet.Generation == 0) {
		return PeerTransportPacket{}, fmt.Errorf("direct transport match binding missing")
	}
	return packet, nil
}

func peerTransportHeader(packet PeerTransportPacket, length int) []byte {
	data := make([]byte, PeerTransportHeaderSize)
	copy(data, "QDP1")
	data[4], data[5] = 1, packet.Kind
	copy(data[8:24], packet.Identity[:])
	binary.BigEndian.PutUint32(data[24:28], packet.UIN)
	binary.BigEndian.PutUint32(data[28:32], packet.PeerUIN)
	binary.BigEndian.PutUint16(data[32:34], packet.PlayerID)
	binary.BigEndian.PutUint16(data[34:36], packet.RoomID)
	binary.BigEndian.PutUint32(data[36:40], packet.GameID)
	binary.BigEndian.PutUint64(data[40:48], packet.Generation)
	binary.BigEndian.PutUint64(data[48:56], packet.Counter)
	binary.BigEndian.PutUint16(data[56:58], uint16(length))
	return data
}

func SealPeerTransport(packet PeerTransportPacket, key []byte) ([]byte, error) {
	if len(key) != 32 || len(packet.Payload) > PeerTransportMaxSize-PeerTransportHeaderSize-PeerTransportMACSize {
		return nil, fmt.Errorf("direct transport key or payload length invalid")
	}
	data := append(peerTransportHeader(packet, len(packet.Payload)), packet.Payload...)
	mac := hmac.New(sha256.New, key)
	mac.Write(peerTransportDomain)
	mac.Write(data)
	data = append(data, mac.Sum(nil)...)
	if _, err := DecodePeerTransport(data); err != nil {
		return nil, err
	}
	return data, nil
}

func OpenPeerTransport(data, key []byte) (PeerTransportPacket, error) {
	packet, err := DecodePeerTransport(data)
	if err != nil || len(key) != 32 {
		return PeerTransportPacket{}, fmt.Errorf("invalid direct transport frame/key")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(peerTransportDomain)
	mac.Write(data[:len(data)-PeerTransportMACSize])
	if !hmac.Equal(data[len(data)-PeerTransportMACSize:], mac.Sum(nil)) {
		return PeerTransportPacket{}, fmt.Errorf("direct transport authentication failed")
	}
	return packet, nil
}

type DirectPeerOffer struct {
	Identity    [16]byte
	PlayerID    uint16
	Endpoint    LegacyUDPEndpoint
	ExpiresUnix uint64
	Key         [32]byte
	LocalNonce  [16]byte
	RemoteNonce [16]byte
	Mode        byte
}

func (offer DirectPeerOffer) Encode() []byte {
	data := make([]byte, PeerOfferSize)
	copy(data[:16], offer.Identity[:])
	binary.BigEndian.PutUint16(data[16:18], offer.PlayerID)
	copy(data[18:24], encodeLegacyUDPEndpoint(offer.Endpoint))
	binary.BigEndian.PutUint64(data[24:32], offer.ExpiresUnix)
	copy(data[32:64], offer.Key[:])
	copy(data[64:80], offer.LocalNonce[:])
	copy(data[80:96], offer.RemoteNonce[:])
	data[96] = offer.Mode
	return data
}

func DecodeDirectPeerOffer(data []byte) (DirectPeerOffer, error) {
	var offer DirectPeerOffer
	if len(data) != PeerOfferSize || data[97] != 0 || data[98] != 0 || data[99] != 0 {
		return offer, fmt.Errorf("invalid direct offer layout")
	}
	copy(offer.Identity[:], data[:16])
	offer.PlayerID = binary.BigEndian.Uint16(data[16:18])
	offer.Endpoint = decodeLegacyUDPEndpoint(data[18:24])
	offer.ExpiresUnix = binary.BigEndian.Uint64(data[24:32])
	copy(offer.Key[:], data[32:64])
	copy(offer.LocalNonce[:], data[64:80])
	copy(offer.RemoteNonce[:], data[80:96])
	offer.Mode = data[96]
	if offer.Identity == ([16]byte{}) || offer.PlayerID == 0 || offer.Endpoint.IPv4 == ([4]byte{}) || offer.Endpoint.Port == 0 || offer.ExpiresUnix == 0 || offer.Key == ([32]byte{}) || offer.LocalNonce == ([16]byte{}) || offer.RemoteNonce == ([16]byte{}) || offer.Mode != PeerProbeOnly {
		return DirectPeerOffer{}, fmt.Errorf("unsupported or incomplete direct offer")
	}
	return offer, nil
}

func peerOfferAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("private offer requires login key")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(peerOfferDomain)
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Private offer is additionally encrypted: passive observers cannot learn the
// per-link key. Different AEAD domain/key from existing secure-next-map traffic.
func EncryptDirectPeerOffer(packet PeerTransportPacket, offer DirectPeerOffer, key []byte) ([]byte, error) {
	if packet.Kind != PeerOffer {
		return nil, fmt.Errorf("wrong private offer direction")
	}
	if _, err := DecodeDirectPeerOffer(offer.Encode()); err != nil {
		return nil, err
	}
	box, err := peerOfferAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, box.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	length := len(nonce) + PeerOfferSize + box.Overhead()
	aad := append(append([]byte(nil), peerOfferDomain...), peerTransportHeader(packet, length)...)
	packet.Payload = box.Seal(nonce, nonce, offer.Encode(), aad)
	return SealPeerTransport(packet, key)
}

func DecryptDirectPeerOffer(data, key []byte) (PeerTransportPacket, DirectPeerOffer, error) {
	packet, err := OpenPeerTransport(data, key)
	if err != nil || packet.Kind != PeerOffer {
		return PeerTransportPacket{}, DirectPeerOffer{}, fmt.Errorf("invalid private offer")
	}
	box, err := peerOfferAEAD(key)
	if err != nil || len(packet.Payload) != box.NonceSize()+PeerOfferSize+box.Overhead() {
		return PeerTransportPacket{}, DirectPeerOffer{}, fmt.Errorf("invalid private offer encryption")
	}
	aad := append(append([]byte(nil), peerOfferDomain...), data[:PeerTransportHeaderSize]...)
	body, err := box.Open(nil, packet.Payload[:box.NonceSize()], packet.Payload[box.NonceSize():], aad)
	if err != nil {
		return PeerTransportPacket{}, DirectPeerOffer{}, fmt.Errorf("private offer authentication failed")
	}
	offer, err := DecodeDirectPeerOffer(body)
	clear(body)
	return packet, offer, err
}

// Keep the owning login key private. Revocation and identity checks happen
// under the existing security object's lock; no exported key accessor exists.
func (session *SecureNextMapSession) OpenPeerTransport(data []byte) (PeerTransportPacket, error) {
	if session == nil {
		return PeerTransportPacket{}, fmt.Errorf("direct transport login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return PeerTransportPacket{}, fmt.Errorf("direct transport login revoked")
	}
	packet, err := OpenPeerTransport(data, session.key[:])
	if err != nil || packet.Identity != session.identity {
		return PeerTransportPacket{}, fmt.Errorf("direct transport login identity mismatch")
	}
	return packet, nil
}

func (session *SecureNextMapSession) SealPeerTransport(packet PeerTransportPacket) ([]byte, error) {
	if session == nil {
		return nil, fmt.Errorf("direct transport login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || packet.Identity != session.identity || session.peerResponse == math.MaxUint64 {
		return nil, fmt.Errorf("direct transport login revoked")
	}
	session.peerResponse++
	packet.Counter = session.peerResponse
	return SealPeerTransport(packet, session.key[:])
}

func (session *SecureNextMapSession) EncryptDirectPeerOffer(packet PeerTransportPacket, offer DirectPeerOffer) ([]byte, error) {
	if session == nil {
		return nil, fmt.Errorf("direct transport login missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || packet.Identity != session.identity || session.peerResponse == math.MaxUint64 {
		return nil, fmt.Errorf("direct transport login revoked")
	}
	session.peerResponse++
	packet.Counter = session.peerResponse
	return EncryptDirectPeerOffer(packet, offer, session.key[:])
}

// Call only after MAC, current endpoint, room/match and operation checks. The
// counter survives capability-cache pruning, room changes and reconnects.
func (session *SecureNextMapSession) AcceptPeerTransportCounter(identity [16]byte, counter uint64) bool {
	if session == nil {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || identity != session.identity || counter <= session.peerReceived {
		return false
	}
	session.peerReceived = counter
	return true
}
