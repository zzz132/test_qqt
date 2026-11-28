package game

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func npcIntentTestSnapshot() []byte {
	b := make([]byte, 12+NPCIntentRecordSize)
	binary.BigEndian.PutUint32(b, 1000)
	binary.BigEndian.PutUint32(b[4:], 1)
	binary.BigEndian.PutUint16(b[8:], 1)
	r := b[12:]
	binary.BigEndian.PutUint16(r, 20001)
	r[2] = 3
	binary.BigEndian.PutUint32(r[4:], 1)
	binary.BigEndian.PutUint32(r[8:], 1)
	binary.BigEndian.PutUint32(r[12:], 100*1024)
	binary.BigEndian.PutUint32(r[16:], 100*1024)
	r[20] = 7
	r[21] = 2
	binary.BigEndian.PutUint32(r[24:], 160*1024)
	return b
}
func TestNPCIntentMACShapeAndDomain(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	p := PeerTransportPacket{Kind: NPCIntentSnapshot, Identity: [16]byte{1}, UIN: 1000001, PlayerID: 1, RoomID: 7, GameID: 77, Generation: 123, Counter: 2, Payload: npcIntentTestSnapshot()}
	w, err := SealNPCIntent(p, key)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := OpenNPCIntent(w, key)
	if err != nil || !bytes.Equal(decoded.Payload, p.Payload) {
		t.Fatal("snapshot round trip", err)
	}
	if _, err := OpenPeerTransport(w, key); err == nil {
		t.Fatal("sideband accepted as QDP1")
	}
	wrongDomain := append([]byte(nil), w...)
	copy(wrongDomain, "QDP1")
	if _, err := OpenPeerTransport(wrongDomain, key); err == nil {
		t.Fatal("MAC domain interchangeable")
	}
	for i := range w {
		broken := append([]byte(nil), w...)
		broken[i] ^= 1
		if _, err := OpenNPCIntent(broken, key); err == nil {
			t.Fatalf("accepted tampering at %d", i)
		}
	}
	for _, mutate := range []func([]byte){func(b []byte) { b[15] = 1 }, func(b []byte) { b[35] = 1 }, func(b []byte) { b[32] = 40 }, func(b []byte) { b[14] = 7 }, func(b []byte) { b[8] = 255 }} {
		bad := p
		bad.Payload = append([]byte(nil), p.Payload...)
		mutate(bad.Payload)
		if _, err := SealNPCIntent(bad, key); err == nil {
			t.Fatal("accepted invalid record")
		}
	}
	bad := p
	bad.Payload = append(append([]byte(nil), p.Payload...), p.Payload[12:]...)
	binary.BigEndian.PutUint16(bad.Payload[8:], 2)
	if _, err := SealNPCIntent(bad, key); err == nil {
		t.Fatal("duplicate NPC IDs accepted")
	}
	t.Logf("cross_language_fixture=%x", w)
	// Zero delegates speed to the proven native remote movement receiver;
	// the host's actor+0x3b0 is not initialized as a speed field.
	b := p
	b.Payload = append([]byte(nil), p.Payload...)
	binary.BigEndian.PutUint32(b.Payload[12+24:], 0)
	if _, err := SealNPCIntent(b, key); err != nil {
		t.Fatal("native remote-speed delegation rejected", err)
	}
}
func TestNPCIntentLoginReplayAndBudgetAreIndependent(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 32)
	id := [16]byte{1}
	s, err := NewSecureNextMapSession(key, id)
	if err != nil {
		t.Fatal(err)
	}
	p := PeerTransportPacket{Kind: NPCIntentHello, Identity: id, UIN: 1000001, PlayerID: 1, GameID: 77, Counter: 1, Payload: []byte{0, 0, 0, 0, 0, 0, 0, 1}}
	w, err := SealNPCIntent(p, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenNPCIntent(w); err != nil || !s.AcceptNPCIntentCounter(id, 1) || s.AcceptNPCIntentCounter(id, 1) {
		t.Fatal("login replay guard failed", err)
	}
	if !s.AcceptPeerTransportCounter(id, 1) {
		t.Fatal("NPC replay floor contaminated legacy peer control")
	}
	for i := 0; i < 95; i++ {
		if _, err := s.OpenNPCIntent(w); err != nil {
			t.Fatal("budget early", i, err)
		}
	}
	if _, err := s.OpenNPCIntent(w); err == nil {
		t.Fatal("unbounded optional-channel MAC work")
	}
	s.Close()
	if _, err := s.OpenNPCIntent(w); err == nil || s.AcceptNPCIntentCounter(id, 2) {
		t.Fatal("revoked login accepted")
	}
}
