package game

import (
	"encoding/hex"
	"testing"
	"time"
)

func TestUDPRecoveryAuthenticationReplayAndReturnPath(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	p := UDPRecoveryPacket{Kind: UDPRecoveryProbe, Identity: [16]byte{1, 2, 3}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
	s, _ := NewSecureNextMapSession(key, p.Identity)
	now := time.Unix(1000, 0)
	commits := 0
	commit := func(UDPRecoveryPacket, bool) bool { commits++; return true }
	probe, _ := SealUDPRecovery(p, key)
	challenge, accepted, err := s.RecoverUDPEndpoint(probe, "listener|new", now, commit)
	if err != nil || accepted || commits != 0 {
		t.Fatalf("probe changed endpoint: %v", err)
	}
	ch, err := OpenUDPRecovery(challenge, key)
	if err != nil || ch.Kind != UDPRecoveryChallenge || ch.Nonce == ([16]byte{}) {
		t.Fatal("no authenticated challenge")
	}
	ch.Kind = UDPRecoveryConfirm
	confirm, _ := SealUDPRecovery(ch, key)
	forged := append([]byte(nil), confirm...)
	forged[51] ^= 1
	for _, test := range []struct {
		data     []byte
		endpoint string
	}{{forged, "listener|new"}, {confirm, "listener|old"}, {confirm, "other-listener|new"}, {probe, "listener|new"}} {
		if _, ok, e := s.RecoverUDPEndpoint(test.data, test.endpoint, now, commit); e == nil || ok {
			t.Fatal("forgery, replay or wrong return path accepted")
		}
	}
	ack, accepted, err := s.RecoverUDPEndpoint(confirm, "listener|new", now, commit)
	if err != nil || !accepted || commits != 1 {
		t.Fatalf("valid confirmation rejected: %v", err)
	}
	a, _ := OpenUDPRecovery(ack, key)
	if a.Kind != UDPRecoveryAck {
		t.Fatal("missing ack")
	}
	if _, ok, e := s.RecoverUDPEndpoint(confirm, "listener|new", now, commit); e == nil || ok {
		t.Fatal("confirmation replay accepted")
	}
	p.Counter = 2
	probe, _ = SealUDPRecovery(p, key)
	if _, _, e := s.RecoverUDPEndpoint(probe, "listener|third", now, commit); e == nil {
		t.Fatal("probe rate bound missing")
	}
	challenge, _, err = s.RecoverUDPEndpoint(probe, "listener|third", now.Add(3*time.Second), commit)
	if err != nil {
		t.Fatal(err)
	}
	ch, _ = OpenUDPRecovery(challenge, key)
	ch.Kind = UDPRecoveryConfirm
	confirm, _ = SealUDPRecovery(ch, key)
	if _, ok, e := s.RecoverUDPEndpoint(confirm, "listener|third", now.Add(12*time.Second), commit); e == nil || ok {
		t.Fatal("expired confirmation accepted")
	}
	s.Close()
	if _, _, e := s.RecoverUDPEndpoint(probe, "listener|third", now.Add(15*time.Second), commit); e == nil {
		t.Fatal("revoked login accepted")
	}
	if commits != 1 {
		t.Fatal("failed exchanges mutated routing")
	}
}
func TestUDPRecoveryNativeVectorAndIndependentCounter(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	p := UDPRecoveryPacket{Kind: 1, Identity: [16]byte{1, 2, 3}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
	b, _ := SealUDPRecovery(p, key)
	const expected = "515552310101020300000000000000000000000000000f424100010000000000000001000000000000000100000000000000008337b965725c52818452f1af1a2774059619adf1c0560ab56d705f0f6fb70b0f"
	if hex.EncodeToString(b) != expected {
		t.Fatalf("native wire disagreement: %x", b)
	}
	t.Logf("native vector: %x", b)
	s, _ := NewSecureNextMapSession(key, p.Identity)
	s.received = 500
	_, _, e := s.RecoverUDPEndpoint(b, "endpoint", time.Now(), nil)
	if e != nil || s.received != 500 {
		t.Fatal("UDP recovery changed next-map replay counter")
	}
	wrong := p
	wrong.UIN++
	bad, _ := SealUDPRecovery(wrong, make([]byte, 32))
	if _, e := OpenUDPRecovery(bad, key); e == nil {
		t.Fatal("other account key accepted")
	}
}

func TestUDPRecoveryCloseSerializesWithEndpointCommit(t *testing.T) {
	key := make([]byte, 32)
	p := UDPRecoveryPacket{Kind: 1, Identity: [16]byte{1}, UIN: 1000001, PlayerID: 1, Counter: 1, Nonce: [16]byte{7: 1}}
	s, _ := NewSecureNextMapSession(key, p.Identity)
	now := time.Now()
	probe, _ := SealUDPRecovery(p, key)
	challenge, _, err := s.RecoverUDPEndpoint(probe, "listener|endpoint", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	ch, _ := OpenUDPRecovery(challenge, key)
	ch.Kind = 3
	confirm, _ := SealUDPRecovery(ch, key)
	entered, release, finished, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		s.RecoverUDPEndpoint(confirm, "listener|endpoint", now, func(UDPRecoveryPacket, bool) bool { close(entered); <-release; return true })
	}()
	<-entered
	go func() { s.Close(); close(closed) }()
	close(release)
	for _, done := range []chan struct{}{finished, closed} {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("endpoint commit / key revocation deadlocked")
		}
	}
	if _, ok, e := s.RecoverUDPEndpoint(confirm, "listener|endpoint", now, nil); e == nil || ok {
		t.Fatal("revocation failed after in-flight commit")
	}
}

func TestUDPRecoverySocketEpochDoesNotRollBackOrResetOnHeartbeat(t *testing.T) {
	key := make([]byte, 32)
	identity := [16]byte{1}
	s, _ := NewSecureNextMapSession(key, identity)
	now := time.Unix(1000, 0)
	for i, test := range []struct {
		epoch             byte
		accepted, restart bool
	}{{1, true, false}, {1, true, false}, {2, true, true}, {1, false, false}, {2, true, false}} {
		p := UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: 1000001, PlayerID: 1, Counter: uint64(i + 1), Nonce: [16]byte{7: test.epoch}}
		probe, _ := SealUDPRecovery(p, key)
		challenge, _, err := s.RecoverUDPEndpoint(probe, "endpoint", now.Add(time.Duration(i)*3*time.Second), nil)
		if !test.accepted {
			if err == nil {
				t.Fatal("old socket epoch rolled back current transport")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		ch, _ := OpenUDPRecovery(challenge, key)
		ch.Kind = 3
		confirm, _ := SealUDPRecovery(ch, key)
		_, ok, err := s.RecoverUDPEndpoint(confirm, "endpoint", now.Add(time.Duration(i)*3*time.Second), func(_ UDPRecoveryPacket, restart bool) bool {
			if restart != test.restart {
				t.Errorf("epoch %d restart=%v", test.epoch, restart)
			}
			return true
		})
		if err != nil || !ok {
			t.Fatalf("valid epoch/heartbeat rejected: %v", err)
		}
	}
}
