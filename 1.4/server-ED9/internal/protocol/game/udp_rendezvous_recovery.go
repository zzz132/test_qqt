package game

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"
)

// QRV1 wraps the unchanged QUR1 exchange using a different, peer-specific key.
// No QRV1 flight can move the login's gameplay endpoint or replay counters.
const (
	UDPRendezvousRecoverySize  = 10 + UDPRecoverySize
	UDPRendezvousRecoveryLimit = 8
)

var udpRendezvousRecoveryDomain = []byte("QQTang mode-0 peer rendezvous recovery v1\x00")

type UDPRendezvousRecoveryPacket struct {
	UDPRecoveryPacket
	TargetUIN      uint32
	TargetPlayerID uint16
}

func IsUDPRendezvousRecovery(data []byte) bool {
	return len(data) >= 4 && bytes.Equal(data[:4], []byte("QRV1"))
}

func DecodeUDPRendezvousRecovery(data []byte) (UDPRendezvousRecoveryPacket, error) {
	var p UDPRendezvousRecoveryPacket
	if len(data) != UDPRendezvousRecoverySize || !IsUDPRendezvousRecovery(data) {
		return p, fmt.Errorf("invalid UDP rendezvous recovery frame")
	}
	inner, err := DecodeUDPRecovery(data[10:])
	if err != nil {
		return p, err
	}
	p.UDPRecoveryPacket = inner
	p.TargetUIN = binary.BigEndian.Uint32(data[4:8])
	p.TargetPlayerID = binary.BigEndian.Uint16(data[8:10])
	if p.TargetUIN == 0 || p.TargetPlayerID == 0 || p.TargetUIN == p.UIN || p.TargetPlayerID == p.PlayerID {
		return p, fmt.Errorf("invalid UDP rendezvous peer identity")
	}
	return p, nil
}

// The KDF authenticates the outer peer tuple. The inner QUR1 already authenticates
// its sender, counter and nonce. The terminating NUL is part of this KDF domain.
func udpRendezvousRecoveryKey(p UDPRendezvousRecoveryPacket, key []byte) ([32]byte, error) {
	var out [32]byte
	if len(key) != 32 {
		return out, fmt.Errorf("UDP rendezvous requires a login key")
	}
	var context [28]byte
	copy(context[:16], p.Identity[:])
	binary.BigEndian.PutUint32(context[16:20], p.UIN)
	binary.BigEndian.PutUint16(context[20:22], p.PlayerID)
	binary.BigEndian.PutUint32(context[22:26], p.TargetUIN)
	binary.BigEndian.PutUint16(context[26:28], p.TargetPlayerID)
	mac := hmac.New(sha256.New, key)
	mac.Write(udpRendezvousRecoveryDomain)
	mac.Write(context[:])
	copy(out[:], mac.Sum(nil))
	return out, nil
}

func wrapUDPRendezvousRecovery(p UDPRendezvousRecoveryPacket, inner []byte) []byte {
	b := make([]byte, UDPRendezvousRecoverySize)
	copy(b, "QRV1")
	binary.BigEndian.PutUint32(b[4:8], p.TargetUIN)
	binary.BigEndian.PutUint16(b[8:10], p.TargetPlayerID)
	copy(b[10:], inner)
	return b
}

func SealUDPRendezvousRecovery(p UDPRendezvousRecoveryPacket, key []byte) ([]byte, error) {
	derived, err := udpRendezvousRecoveryKey(p, key)
	if err != nil {
		return nil, err
	}
	defer clear(derived[:])
	inner, err := SealUDPRecovery(p.UDPRecoveryPacket, derived[:])
	if err != nil {
		return nil, err
	}
	b := wrapUDPRendezvousRecovery(p, inner)
	if _, err = DecodeUDPRendezvousRecovery(b); err != nil {
		return nil, err
	}
	return b, nil
}

func OpenUDPRendezvousRecovery(data, key []byte) (UDPRendezvousRecoveryPacket, error) {
	p, err := DecodeUDPRendezvousRecovery(data)
	if err != nil {
		return p, err
	}
	derived, err := udpRendezvousRecoveryKey(p, key)
	if err != nil {
		return p, err
	}
	defer clear(derived[:])
	_, err = OpenUDPRecovery(data[10:], derived[:])
	return p, err
}

type udpRendezvousRecoverySlot struct {
	uin            uint32
	playerID       uint16
	targetUIN      uint32
	targetPlayerID uint16
	context        string
	lastUsed       time.Time
	replay         *SecureNextMapSession
}

func (slot *udpRendezvousRecoverySlot) matches(p UDPRendezvousRecoveryPacket) bool {
	return slot.replay != nil && slot.uin == p.UIN && slot.playerID == p.PlayerID &&
		slot.targetUIN == p.TargetUIN && slot.targetPlayerID == p.TargetPlayerID
}

func (slot *udpRendezvousRecoverySlot) clear() {
	if slot.replay != nil {
		slot.replay.Close()
	}
	*slot = udpRendezvousRecoverySlot{}
}

// RecoverUDPRendezvous authenticates only a mode-0 pair. context is a trusted
// server binding for the current room and room generations, both TCP owners and
// both login security objects; it is never supplied by the datagram. endpoint
// includes the exact listener instance and source address. The caller checks
// current membership before this call and again in commit. Room generations
// prevent a same-room rejoin from reviving old flights; ClearUDPRendezvous(0)
// also releases outgoing slots immediately whenever the sender changes rooms.
//
// Lock order: sender mutex -> parent session.mu -> child replay.mu -> endpoint
// table. commit must not acquire either session mutex or live/auth registries.
// The existing QUR1 state machine supplies nonce, expiry, retry, socket-epoch
// and return-path checks, using an independent child and derived key per peer.
func (session *SecureNextMapSession) RecoverUDPRendezvous(data []byte, endpoint, context string, now time.Time, commit func(UDPRendezvousRecoveryPacket) bool) ([]byte, bool, error) {
	if session == nil || context == "" || endpoint == "" {
		return nil, false, fmt.Errorf("UDP rendezvous context missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil, false, fmt.Errorf("UDP rendezvous login revoked")
	}
	p, err := OpenUDPRendezvousRecovery(data, session.key[:])
	if err != nil || p.Identity != session.identity {
		return nil, false, fmt.Errorf("UDP rendezvous authentication failed")
	}
	if p.Kind != UDPRecoveryProbe && p.Kind != UDPRecoveryConfirm {
		return nil, false, fmt.Errorf("UDP rendezvous unexpected direction")
	}
	// No peer state is allocated or evicted before the current login MAC passes.
	var slot, free *udpRendezvousRecoverySlot
	for i := range session.udpRendezvous {
		candidate := &session.udpRendezvous[i]
		if candidate.matches(p) {
			slot = candidate
			break
		}
		if free == nil && (candidate.replay == nil || now.Sub(candidate.lastUsed) > 15*time.Second) {
			free = candidate
		}
	}
	if slot != nil && (slot.context != context || now.Sub(slot.lastUsed) > 15*time.Second) {
		// A confirmation from a prior owner/room cannot initialize a new flight.
		slot.clear()
	}
	if slot == nil {
		slot = free
	}
	if slot == nil {
		return nil, false, fmt.Errorf("UDP rendezvous peer bound exceeded")
	}
	if slot.replay == nil || !slot.matches(p) {
		if p.Kind != UDPRecoveryProbe {
			return nil, false, fmt.Errorf("UDP rendezvous confirmation has no current flight")
		}
		slot.clear()
		derived, deriveErr := udpRendezvousRecoveryKey(p, session.key[:])
		if deriveErr != nil {
			return nil, false, deriveErr
		}
		replay, createErr := NewSecureNextMapSession(derived[:], session.identity)
		clear(derived[:])
		if createErr != nil {
			return nil, false, createErr
		}
		*slot = udpRendezvousRecoverySlot{uin: p.UIN, playerID: p.PlayerID, targetUIN: p.TargetUIN,
			targetPlayerID: p.TargetPlayerID, context: context, replay: replay}
	}
	response, accepted, err := slot.replay.RecoverUDPEndpoint(data[10:], endpoint, now, func(inner UDPRecoveryPacket, _ bool) bool {
		p.UDPRecoveryPacket = inner
		return commit != nil && commit(p)
	})
	if err != nil {
		return nil, false, err
	}
	slot.lastUsed = now
	if len(response) == 0 {
		return nil, accepted, nil
	}
	return wrapUDPRendezvousRecovery(p, response), accepted, nil
}

// ClearUDPRendezvous(0) clears all outgoing pair flights on departure. Passing
// a UIN clears only flights to that target when its room/login ownership ends.
// Mode-1 recovery, gameplay ACKs and all other replay namespaces are untouched.
func (session *SecureNextMapSession) ClearUDPRendezvous(targetUIN uint32) {
	if session == nil {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	for i := range session.udpRendezvous {
		if targetUIN == 0 || session.udpRendezvous[i].targetUIN == targetUIN {
			session.udpRendezvous[i].clear()
		}
	}
}
