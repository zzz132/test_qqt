package game

import (
	"fmt"
	"sync"
	"time"
)

// SecureNextMapSession owns the replay counter for exactly one authenticated
// login. Keep this object for the login lifetime, not per room/stage. A caller
// must still check objective map-clear conditions after Open succeeds.
type SecureNextMapSession struct {
	mu                 sync.Mutex
	key                [32]byte
	identity           [16]byte
	received           uint64
	closed             bool
	udpReceived        uint64
	udpTransport       uint64
	udpNextProbe       time.Time
	udpPending         udpRecoveryPending
	udpCompleted       udpRecoveryPending
	udpRendezvous      [UDPRendezvousRecoveryLimit]udpRendezvousRecoverySlot
	peerReceived       uint64
	peerResponse       uint64
	npcIntentReceived  uint64
	npcIntentResponse  uint64
	npcIntentWindow    time.Time
	npcIntentBudget    uint32
	relayCodecReceived uint64
}

func NewSecureNextMapSession(key []byte, identity [16]byte) (*SecureNextMapSession, error) {
	if len(key) != 32 || identity == ([16]byte{}) {
		return nil, fmt.Errorf("secure next-map session requires a key and identity")
	}
	session := &SecureNextMapSession{identity: identity}
	copy(session.key[:], key)
	return session, nil
}

func (session *SecureNextMapSession) Open(context SecureNextMapContext, event GameEvent) (GameNextMapRequest, error) {
	if session == nil {
		return GameNextMapRequest{}, fmt.Errorf("secure next-map session is unavailable")
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed || context.SessionID != session.identity {
		return GameNextMapRequest{}, fmt.Errorf("secure next-map session is unavailable")
	}
	request, sequence, err := OpenSecureNextMap(context, event, session.key[:])
	if err != nil {
		return GameNextMapRequest{}, err
	}
	// Authenticate first: a forged large counter must not suppress subsequent
	// legitimate requests or mutate the replay guard.
	if sequence <= session.received {
		return GameNextMapRequest{}, fmt.Errorf("secure next-map request was replayed or reordered")
	}
	session.received = sequence
	return request, nil
}

func (session *SecureNextMapSession) Close() {
	if session == nil {
		return
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	clear(session.key[:])
	session.udpPending = udpRecoveryPending{}
	session.udpCompleted = udpRecoveryPending{}
	for i := range session.udpRendezvous {
		session.udpRendezvous[i].clear()
	}
	session.closed = true
}
