package game

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func peerTransportFixture() (PeerTransportPacket, DirectPeerOffer, []byte) {
	packet := PeerTransportPacket{Kind: PeerOffer, Identity: [16]byte{1, 2, 3}, UIN: 1000001, PeerUIN: 1000002, PlayerID: 1, RoomID: 7, GameID: 1001, Generation: 1234, Counter: 1}
	offer := DirectPeerOffer{Identity: [16]byte{4, 5, 6}, PlayerID: 2, Endpoint: LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: 2222}, ExpiresUnix: 2000000000,
		Key: [32]byte{31, 32}, LocalNonce: [16]byte{10}, RemoteNonce: [16]byte{20}, Mode: PeerProbeOnly}
	return packet, offer, bytes.Repeat([]byte{77}, 32)
}

func TestPeerTransportPrivateOfferAndDomainSeparation(t *testing.T) {
	packet, offer, key := peerTransportFixture()
	sealed, err := EncryptDirectPeerOffer(packet, offer, key)
	if err != nil || bytes.Contains(sealed, offer.Key[:]) || bytes.Contains(sealed, key) {
		t.Fatal("key disclosure", err)
	}
	opened, got, err := DecryptDirectPeerOffer(sealed, key)
	if err != nil || got != offer || opened.Generation != packet.Generation || opened.GameID != 1001 || opened.Kind != PeerOffer {
		t.Fatal(opened, got, err)
	}
	for _, offset := range []int{5, 8, 24, 28, 32, 34, 36, 40, 48, 56, 60, len(sealed) - 1} {
		forged := append([]byte(nil), sealed...)
		forged[offset] ^= 1
		if _, _, err := DecryptDirectPeerOffer(forged, key); err == nil {
			t.Fatalf("tamper accepted at %d", offset)
		}
	}
	if _, _, err := DecryptDirectPeerOffer(sealed, bytes.Repeat([]byte{78}, 32)); err == nil {
		t.Fatal("wrong login key accepted")
	}
	for _, size := range []int{0, 3, 59, 91, PeerTransportMaxSize + 1} {
		if _, err := DecodePeerTransport(make([]byte, size)); err == nil {
			t.Fatal("invalid length accepted", size)
		}
	}
	packet.Kind, packet.Payload = PeerData, make([]byte, LegacyUDPMaxDatagramSize)
	sealed, err = SealPeerTransport(packet, offer.Key[:])
	if err != nil || len(sealed) != LegacyUDPMaxDatagramSize+PeerTransportHeaderSize+PeerTransportMACSize || len(sealed) > PeerTransportMaxSize {
		t.Fatal("path MTU exceeded", len(sealed), err)
	}
	packet.Payload = make([]byte, PeerTransportMaxSize)
	if _, err := SealPeerTransport(packet, key); err == nil {
		t.Fatal("oversized payload accepted")
	}
}

func TestPeerTransportLoginCounterSurvivesRoomCacheAndRevocation(t *testing.T) {
	packet, offer, key := peerTransportFixture()
	session, err := NewSecureNextMapSession(key, packet.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if !session.AcceptPeerTransportCounter(packet.Identity, 100) || session.AcceptPeerTransportCounter(packet.Identity, 100) || session.AcceptPeerTransportCounter([16]byte{2}, 101) {
		t.Fatal("replay counter or identity")
	}
	first, err := session.EncryptDirectPeerOffer(packet, offer)
	if err != nil {
		t.Fatal(err)
	}
	packet.RoomID, packet.GameID = 8, 2001
	second, err := session.EncryptDirectPeerOffer(packet, offer)
	a, _ := DecodePeerTransport(first)
	b, _ := DecodePeerTransport(second)
	if err != nil || b.Counter != a.Counter+1 || !session.AcceptPeerTransportCounter(packet.Identity, 101) {
		t.Fatal("room change reset login counters", a, b, err)
	}
	session.peerResponse = math.MaxUint64
	if _, err := session.EncryptDirectPeerOffer(packet, offer); err == nil {
		t.Fatal("reply counter overflow")
	}
	session.Close()
	if session.AcceptPeerTransportCounter(packet.Identity, 102) {
		t.Fatal("revoked login accepted")
	}
	if _, err := session.SealPeerTransport(packet); err == nil {
		t.Fatal("revoked login sealed control")
	}
}

func TestPeerTransportNativeCryptoFixtures(t *testing.T) {
	output := os.Getenv("QQT_DIRECT_FIXTURE_DIR")
	if output == "" {
		t.Skip("set QQT_DIRECT_FIXTURE_DIR for native cross-language fixtures")
	}
	packet, offer, key := peerTransportFixture()
	sealed, err := EncryptDirectPeerOffer(packet, offer, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		t.Fatal(err)
	}
	fixture := map[string]string{"login_key": hex.EncodeToString(key), "offer": hex.EncodeToString(sealed), "offer_plaintext": hex.EncodeToString(offer.Encode())}
	peer3 := offer
	peer3.Identity, peer3.PlayerID, peer3.Endpoint.Port, peer3.Key, peer3.LocalNonce, peer3.RemoteNonce = [16]byte{7, 8}, 3, 3333, [32]byte{42}, [16]byte{30}, [16]byte{40}
	p3 := packet
	p3.PeerUIN, p3.Counter = 1000003, 3
	third, err := EncryptDirectPeerOffer(p3, peer3, key)
	if err != nil {
		t.Fatal(err)
	}
	fixture["offer_peer3"] = hex.EncodeToString(third)
	nat := offer
	nat.Endpoint.Port = 4444
	natPacket := packet
	natPacket.Generation, natPacket.Counter = 1235, 10
	natWire, err := EncryptDirectPeerOffer(natPacket, nat, key)
	if err != nil {
		t.Fatal(err)
	}
	fixture["offer_nat"] = hex.EncodeToString(natWire)
	for name, kind := range map[string]byte{"hello": PeerHello, "probe": PeerProbe, "ack": PeerProbeAck, "ready": PeerReady} {
		p := packet
		p.Kind = kind
		signKey := key
		if kind == PeerProbe || kind == PeerProbeAck {
			signKey = offer.Key[:]
		}
		switch kind {
		case PeerHello:
			p.PeerUIN, p.RoomID, p.GameID, p.Generation, p.Payload = 0, 0, 0, 0, []byte{PeerProbeOnly}
		case PeerProbe:
			p.Payload = append([]byte(nil), offer.LocalNonce[:]...)
		case PeerProbeAck:
			p.Identity, p.UIN, p.PeerUIN, p.PlayerID = offer.Identity, packet.PeerUIN, packet.UIN, offer.PlayerID
			p.Payload = append(append([]byte(nil), offer.LocalNonce[:]...), offer.RemoteNonce[:]...)
		case PeerReady:
			p.Counter, p.Payload = 2, []byte{PeerProbeOnly}
		}
		wire, sealErr := SealPeerTransport(p, signKey)
		if sealErr != nil {
			t.Fatal(sealErr)
		}
		fixture[name] = hex.EncodeToString(wire)
	}
	for name, kind := range map[string]byte{"ack_peer3": PeerProbeAck, "ready_peer3": PeerReady} {
		p := p3
		p.Kind = kind
		signKey := key
		if kind == PeerProbeAck {
			p.Identity, p.UIN, p.PeerUIN, p.PlayerID = peer3.Identity, p3.PeerUIN, p3.UIN, peer3.PlayerID
			p.Payload = append(append([]byte(nil), peer3.LocalNonce[:]...), peer3.RemoteNonce[:]...)
			signKey = peer3.Key[:]
		} else {
			p.Counter, p.Payload = 4, []byte{PeerProbeOnly}
		}
		wire, err := SealPeerTransport(p, signKey)
		if err != nil {
			t.Fatal(err)
		}
		fixture[name] = hex.EncodeToString(wire)
	}
	encoded, _ := json.MarshalIndent(fixture, "", "  ")
	if err := os.WriteFile(filepath.Join(output, "direct-crypto-fixtures.json"), encoded, 0644); err != nil {
		t.Fatal(err)
	}
}
