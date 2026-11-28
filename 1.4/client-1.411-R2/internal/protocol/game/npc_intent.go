package game

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

const (
	NPCIntentHello      byte = 1
	NPCIntentBind       byte = 2
	NPCIntentSnapshot   byte = 3
	NPCIntentMaxRecords      = 32
	NPCIntentRecordSize      = 28
	NPCIntentFreshMS         = 350
	NPCIntentMaxSize         = PeerTransportHeaderSize + PeerTransportMACSize + 12 + NPCIntentMaxRecords*NPCIntentRecordSize
)

var npcIntentDomain = []byte("QQTang NPC intent v1\x00")

func IsNPCIntent(data []byte) bool { return len(data) >= 4 && string(data[:4]) == "QNI1" }

// Independent magic/MAC domain: an authenticated sideband is never a native
// movement message, a direct-transport control or an economic operation.
func DecodeNPCIntent(data []byte) (PeerTransportPacket, error) {
	if !IsNPCIntent(data) || len(data) < PeerTransportHeaderSize+PeerTransportMACSize || len(data) > NPCIntentMaxSize {
		return PeerTransportPacket{}, fmt.Errorf("invalid NPC intent length/magic")
	}
	shape := append([]byte(nil), data...)
	copy(shape, "QDP1")
	p, err := DecodePeerTransport(shape)
	if err != nil || p.GameID == 0 || !validNPCIntentPayload(p) {
		return PeerTransportPacket{}, fmt.Errorf("invalid NPC intent shape")
	}
	return p, nil
}

func validNPCIntentPayload(p PeerTransportPacket) bool {
	b := p.Payload
	switch p.Kind {
	case NPCIntentHello:
		return len(b) == 8 && binary.BigEndian.Uint64(b) != 0 && p.RoomID == 0 && p.PeerUIN == 0 && p.Generation == 0
	case NPCIntentBind:
		return len(b) == 16 && binary.BigEndian.Uint64(b) != 0 && binary.BigEndian.Uint32(b[8:]) != 0 && binary.BigEndian.Uint16(b[12:]) != 0 && binary.BigEndian.Uint16(b[14:]) == NPCIntentFreshMS
	case NPCIntentSnapshot:
		if len(b) < 12 || binary.BigEndian.Uint32(b[4:]) == 0 || b[10] != 0 || b[11] != 0 {
			return false
		}
		n := int(binary.BigEndian.Uint16(b[8:]))
		if n == 0 || n > NPCIntentMaxRecords || len(b) != 12+n*NPCIntentRecordSize {
			return false
		}
		var ids [NPCIntentMaxRecords]uint16
		for i := 0; i < n; i++ {
			r := b[12+i*NPCIntentRecordSize:]
			id := binary.BigEndian.Uint16(r)
			if id < 20000 || r[2]&^byte(3) != 0 || r[3] != 0 || binary.BigEndian.Uint32(r[4:]) == 0 || binary.BigEndian.Uint32(r[8:]) == 0 ||
				binary.BigEndian.Uint32(r[12:]) >= 1600*1024 || binary.BigEndian.Uint32(r[16:]) >= 1600*1024 || r[20] >= 40 || r[21] >= 40 || r[22] >= 4 || r[23] != 0 ||
				binary.BigEndian.Uint32(r[24:]) >= 4000*1024 || r[2]&1 != 0 && r[2]&2 == 0 {
				return false
			}
			for j := 0; j < i; j++ {
				if ids[j] == id {
					return false
				}
			}
			ids[i] = id
		}
		return true
	}
	return false
}

func SealNPCIntent(p PeerTransportPacket, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid NPC intent key")
	}
	b := append(peerTransportHeader(p, len(p.Payload)), p.Payload...)
	copy(b, "QNI1")
	m := hmac.New(sha256.New, key)
	m.Write(npcIntentDomain)
	m.Write(b)
	b = append(b, m.Sum(nil)...)
	if _, err := DecodeNPCIntent(b); err != nil {
		return nil, err
	}
	return b, nil
}

func OpenNPCIntent(data, key []byte) (PeerTransportPacket, error) {
	p, err := DecodeNPCIntent(data)
	if err != nil || len(key) != 32 {
		return PeerTransportPacket{}, fmt.Errorf("invalid NPC intent frame")
	}
	m := hmac.New(sha256.New, key)
	m.Write(npcIntentDomain)
	m.Write(data[:len(data)-32])
	if !hmac.Equal(m.Sum(nil), data[len(data)-32:]) {
		return PeerTransportPacket{}, fmt.Errorf("NPC intent authentication failed")
	}
	return p, nil
}

func (s *SecureNextMapSession) OpenNPCIntent(data []byte) (PeerTransportPacket, error) {
	if s == nil {
		return PeerTransportPacket{}, fmt.Errorf("NPC intent login missing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PeerTransportPacket{}, fmt.Errorf("NPC intent login revoked")
	}
	// This optional channel has an independent bounded CPU budget which
	// survives room/nonce changes. Exhaustion never drops native game input.
	now := time.Now()
	if s.npcIntentWindow.IsZero() || now.Sub(s.npcIntentWindow) >= time.Second {
		s.npcIntentWindow = now
		s.npcIntentBudget = 0
	}
	if s.npcIntentBudget >= 96 {
		return PeerTransportPacket{}, fmt.Errorf("NPC intent control budget exceeded")
	}
	s.npcIntentBudget++
	p, err := OpenNPCIntent(data, s.key[:])
	if err != nil || p.Identity != s.identity {
		return PeerTransportPacket{}, fmt.Errorf("NPC intent identity mismatch")
	}
	return p, nil
}
func (s *SecureNextMapSession) SealNPCIntent(p PeerTransportPacket) ([]byte, error) {
	if s == nil {
		return nil, fmt.Errorf("NPC intent login missing")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || p.Identity != s.identity || s.npcIntentResponse == math.MaxUint64 {
		return nil, fmt.Errorf("NPC intent login revoked/counter exhausted")
	}
	s.npcIntentResponse++
	p.Counter = s.npcIntentResponse
	return SealNPCIntent(p, s.key[:])
}
func (s *SecureNextMapSession) AcceptNPCIntentCounter(identity [16]byte, counter uint64) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || identity != s.identity || counter <= s.npcIntentReceived {
		return false
	}
	s.npcIntentReceived = counter
	return true
}
