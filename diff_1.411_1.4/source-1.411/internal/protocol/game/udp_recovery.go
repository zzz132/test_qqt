package game

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"time"
)

const UDPRecoverySize = 83
const (
	UDPRecoveryProbe     byte = 1
	UDPRecoveryChallenge byte = 2
	UDPRecoveryConfirm   byte = 3
	UDPRecoveryAck       byte = 4
)

var udpRecoveryDomain = []byte("QQTang UDP endpoint recovery v1\x00")

type UDPRecoveryPacket struct {
	Kind     byte
	Identity [16]byte
	UIN      uint32
	PlayerID uint16
	Counter  uint64
	// Probe: monotonic socket epoch in the first eight bytes, then eight zeros.
	// Challenge/confirm/ACK: server-generated 128-bit return-path nonce.
	Nonce [16]byte
}

func IsUDPRecovery(data []byte) bool { return len(data) >= 4 && bytes.Equal(data[:4], []byte("QUR1")) }
func DecodeUDPRecovery(data []byte) (UDPRecoveryPacket, error) {
	var p UDPRecoveryPacket
	if len(data) != UDPRecoverySize || !IsUDPRecovery(data) {
		return p, fmt.Errorf("invalid UDP recovery frame")
	}
	p.Kind = data[4]
	copy(p.Identity[:], data[5:21])
	p.UIN = binary.BigEndian.Uint32(data[21:25])
	p.PlayerID = binary.BigEndian.Uint16(data[25:27])
	p.Counter = binary.BigEndian.Uint64(data[27:35])
	copy(p.Nonce[:], data[35:51])
	if p.Kind < UDPRecoveryProbe || p.Kind > UDPRecoveryAck || p.Identity == ([16]byte{}) || p.UIN == 0 || p.PlayerID == 0 || p.Counter == 0 {
		return p, fmt.Errorf("invalid UDP recovery identity")
	}
	return p, nil
}
func SealUDPRecovery(p UDPRecoveryPacket, key []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("UDP recovery requires a session key")
	}
	b := make([]byte, UDPRecoverySize)
	copy(b, "QUR1")
	b[4] = p.Kind
	copy(b[5:21], p.Identity[:])
	binary.BigEndian.PutUint32(b[21:25], p.UIN)
	binary.BigEndian.PutUint16(b[25:27], p.PlayerID)
	binary.BigEndian.PutUint64(b[27:35], p.Counter)
	copy(b[35:51], p.Nonce[:])
	if _, err := DecodeUDPRecovery(b); err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(udpRecoveryDomain)
	mac.Write(b[:51])
	copy(b[51:], mac.Sum(nil))
	return b, nil
}
func OpenUDPRecovery(data, key []byte) (UDPRecoveryPacket, error) {
	p, err := DecodeUDPRecovery(data)
	if err != nil {
		return p, err
	}
	signed, err := SealUDPRecovery(p, key)
	if err != nil || !hmac.Equal(data[51:], signed[51:]) {
		return p, fmt.Errorf("UDP recovery authentication failed")
	}
	return p, nil
}

type udpRecoveryPending struct {
	packet    UDPRecoveryPacket
	endpoint  string
	expires   time.Time
	transport uint64
}

func (pending udpRecoveryPending) matches(p UDPRecoveryPacket, endpoint string, now time.Time) bool {
	expected := pending.packet
	expected.Kind = p.Kind
	if p.Kind == UDPRecoveryProbe {
		expected.Nonce = [16]byte{}
		binary.BigEndian.PutUint64(expected.Nonce[:8], pending.transport)
	}
	return endpoint == pending.endpoint && now.Before(pending.expires) && p == expected
}

// RecoverUDPEndpoint uses the login key but an independent authentication domain
// and replay namespace. Endpoint includes the server listener AND observed source.
// commit runs only after return reachability and current-key proof; it must still
// verify current TCP ownership. Neither a probe nor a failed confirm changes routing.
// Lock order is sender mutex -> session.mu -> roomPeerUDPMu. The commit must
// never acquire authMu or connectionSession.mu or call another session method.
func (session *SecureNextMapSession) RecoverUDPEndpoint(data []byte, endpoint string, now time.Time, commit func(UDPRecoveryPacket, bool) bool) ([]byte, bool, error) {
	if session == nil {
		return nil, false, fmt.Errorf("UDP recovery session missing")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil, false, fmt.Errorf("UDP recovery session revoked")
	}
	p, err := OpenUDPRecovery(data, session.key[:])
	if err != nil || p.Identity != session.identity {
		return nil, false, fmt.Errorf("UDP recovery session authentication failed")
	}
	switch p.Kind {
	case UDPRecoveryProbe:
		transport := binary.BigEndian.Uint64(p.Nonce[:8])
		if p.Counter < session.udpReceived || transport == 0 || transport < session.udpTransport || !bytes.Equal(p.Nonce[8:], make([]byte, 8)) {
			return nil, false, fmt.Errorf("UDP recovery stale probe")
		}
		// Bound authenticated retries to one response/second. Retrying the same
		// flight returns the same challenge/ACK without extending its deadline or
		// committing an endpoint twice. A fresh flight still needs a new counter.
		if now.Before(session.udpNextProbe) {
			return nil, false, fmt.Errorf("UDP recovery probe rate limited")
		}
		if p.Counter == session.udpReceived {
			var response UDPRecoveryPacket
			switch {
			case session.udpPending.matches(p, endpoint, now):
				response = session.udpPending.packet
			case session.udpCompleted.matches(p, endpoint, now):
				response = session.udpCompleted.packet
				response.Kind = UDPRecoveryAck
			default:
				return nil, false, fmt.Errorf("UDP recovery stale retry or changed return path")
			}
			session.udpNextProbe = now.Add(time.Second)
			sealed, err := SealUDPRecovery(response, session.key[:])
			return sealed, false, err
		}
		p.Kind = UDPRecoveryChallenge
		if _, err := rand.Read(p.Nonce[:]); err != nil {
			return nil, false, err
		}
		session.udpReceived = p.Counter
		session.udpNextProbe = now.Add(time.Second)
		session.udpPending = udpRecoveryPending{packet: p, endpoint: endpoint, expires: now.Add(8 * time.Second), transport: transport}
		session.udpCompleted = udpRecoveryPending{}
		response, err := SealUDPRecovery(p, session.key[:])
		return response, false, err
	case UDPRecoveryConfirm:
		pending := session.udpPending
		if !pending.matches(p, endpoint, now) {
			if p.Counter == session.udpReceived && session.udpCompleted.matches(p, endpoint, now) && !now.Before(session.udpNextProbe) {
				session.udpNextProbe = now.Add(time.Second)
				p.Kind = UDPRecoveryAck
				response, err := SealUDPRecovery(p, session.key[:])
				return response, false, err
			}
			return nil, false, fmt.Errorf("UDP recovery stale or mismatched confirmation")
		}
		session.udpPending = udpRecoveryPending{}
		if commit == nil || !commit(p, pending.transport > 1 && pending.transport != session.udpTransport) {
			return nil, false, fmt.Errorf("UDP recovery TCP owner is no longer current")
		}
		session.udpTransport = pending.transport
		session.udpCompleted = pending
		session.udpNextProbe = now.Add(time.Second)
		p.Kind = UDPRecoveryAck
		response, err := SealUDPRecovery(p, session.key[:])
		return response, true, err
	default:
		return nil, false, fmt.Errorf("UDP recovery unexpected direction")
	}
}
