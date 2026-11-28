package probe

import (
	"bytes"
	"crypto/hmac"
	"encoding/binary"
	"encoding/hex"
	"io"
	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/game"
	"qqtang/internal/shopauth"
	"testing"
	"time"
)

func shopSignedFixture(t *testing.T) (*Server, *connectionSession, *connectionSession, []byte, []byte) {
	t.Helper()
	s := adventureSecurityTestServer(t)
	if err := s.playerStore.CreateAccount(t.Context(), 1000001, game.DefaultPlayerProfile(), "secure88"); err != nil {
		t.Fatal(err)
	}
	primary, _ := secureTestSocket(t, s, "192.0.2.10:40000")
	aux, _ := secureTestSocket(t, s, "198.51.100.20:40001")
	key := bytes.Repeat([]byte{0x61}, 32)
	primary.authShopVersion = shopauth.Version
	if err := s.grantSecureAccountAuth(primary, primary.remoteAddress, 1000001, key); err != nil {
		t.Fatal(err)
	}
	if !s.bindAdventureSecurity(primary, primary.remoteAddress, 1000001, nil) {
		t.Fatal("bind security")
	}
	primary.UIN = 1000001
	primary.liveUIN.Store(primary.UIN)
	packet, err := hex.DecodeString("0000008a0000000002ffffff000f42410120202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f9b2bbf783f6fba79c99695e83b292ceba21ff302086b93c6f0ed0c2dbb68e93de0c66d9a636dcca575750c281b52b80de4147c6722bf86f29a6857e47fb9e96fca8838023b1f2c97c6e0aacb1160d067f571bb8dc993b6ee")
	if err != nil {
		t.Fatal(err)
	}
	return s, primary, aux, key, packet
}
func shopSealFixture(t *testing.T, p *connectionSession, key, packet []byte, counter uint64) []byte {
	t.Helper()
	result, err := game.SealShopRequestForTest(packet, key, p.adventureSecurity.Load().identity, counter, time.Now().Add(30*time.Second).Unix(), 0x1799)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestSignedShopCrossEgressAndSharedReplay(t *testing.T) {
	s, p, a, key, packet := shopSignedFixture(t)
	sealed := shopSealFixture(t, p, key, packet, 1)
	original, err := s.authenticateShopRequest(a, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(original, packet) {
		x, _ := game.InspectLocalPacket(original)
		y, _ := game.InspectLocalPacket(packet)
		if !bytes.Equal(x.Payload, y.Payload) {
			t.Fatal("payload changed")
		}
	}
	if !a.auxiliary || a.UIN != p.UIN || a.liveUIN.Load() != 0 {
		t.Fatal("not auxiliary")
	}
	b, _ := secureTestSocket(t, s, "203.0.113.3:40003")
	if _, err = s.authenticateShopRequest(b, sealed); err == nil {
		t.Fatal("cross socket replay accepted")
	}
	if _, err = s.authenticateShopRequest(a, packet); err == nil {
		t.Fatal("missing proof accepted")
	}
}
func TestSignedShopRejectMissingCorruptExpiredAndReplacement(t *testing.T) {
	for _, kind := range []string{"missing", "wrong_key", "expired", "replaced", "closed", "ban", "owner_gone"} {
		t.Run(kind, func(t *testing.T) {
			s, p, a, key, packet := shopSignedFixture(t)
			var candidate []byte
			switch kind {
			case "missing":
				candidate = packet
			case "wrong_key":
				a.remoteAddress = "192.0.2.10:45000"
				candidate = shopSealFixture(t, p, bytes.Repeat([]byte{0x62}, 32), packet, 1)
			case "expired":
				candidate, _ = game.SealShopRequestForTest(packet, key, p.adventureSecurity.Load().identity, 1, time.Now().Add(-time.Second).Unix(), 0x1799)
			default:
				candidate = shopSealFixture(t, p, key, packet, 1)
			}
			switch kind {
			case "replaced":
				if err := s.grantSecureAccountAuth(p, p.remoteAddress, p.UIN, bytes.Repeat([]byte{0x63}, 32)); err != nil {
					t.Fatal(err)
				}
			case "closed":
				s.closeAdventureSecurity()
			case "ban":
				p.moderationKicked.Store(true)
			case "owner_gone":
				delete(s.liveSessions, p.connection)
			}
			if _, err := s.authenticateShopRequest(a, candidate); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}
func TestShopDerivedSecretClearedOnClose(t *testing.T) {
	s, p, _, _, _ := shopSignedFixture(t)
	security := p.adventureSecurity.Load()
	key := security.shopKey
	s.closeAdventureSecurity()
	if !security.closed || security.shopKey != nil || !bytes.Equal(key, make([]byte, len(key))) {
		t.Fatal("shop key retained")
	}
}

func TestShopNegotiationRealAuthWire(t *testing.T) {
	for _, kind := range []string{"valid", "missing", "bad_tag"} {
		t.Run(kind, func(t *testing.T) {
			s := adventureSecurityTestServer(t)
			const uin uint32 = 1000001
			const password = "secure88"
			profile := game.DefaultPlayerProfile()
			profile.Nickname = "shop-test"
			verifier, err := accountauth.NewVerifierWithReader(password, bytes.NewReader(bytes.Repeat([]byte{0x61}, accountauth.SaltSize)))
			if err != nil {
				t.Fatal(err)
			}
			if err = s.playerStore.CreateAccountWithVerifier(t.Context(), uin, profile, verifier); err != nil {
				t.Fatal(err)
			}
			a, client := secureTestSocket(t, s, "192.0.2.10:40000")
			exchange := func(message accountauth.Message) accountauth.Message {
				t.Helper()
				done := make(chan bool, 1)
				go func() {
					done <- s.handleAccountAuthMessage(a.connection, a, "shop-auth-test", "local", a.remoteAddress, mustAuthFrame(t, message))
				}()
				client.SetReadDeadline(time.Now().Add(3 * time.Second))
				result := readAuthTestMessage(t, client)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("auth timeout")
				}
				return result
			}
			capability := exchange(accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: launchercompat.CurrentVersion | shopauth.CapabilityProbeFlag})
			if !capability.Accepted || capability.Reason != shopauth.CapabilityReason {
				t.Fatal("capability probe failed")
			}
			challenge := exchange(accountauth.Message{Type: accountauth.MessageHello, UIN: uin, LauncherVersion: launchercompat.CurrentVersion, ShopAuthVersion: shopauth.Version})
			if challenge.ShopAuthVersion != shopauth.Version || challenge.ShopAuthServerTime == 0 {
				t.Fatal("missing modern challenge")
			}
			proof, key, err := accountauth.ClientProofWithSessionKey([]byte(password), challenge.Salt, challenge.Iterations, challenge.Nonce, uin)
			if err != nil {
				t.Fatal(err)
			}
			defer clear(key)
			message := accountauth.Message{Type: accountauth.MessageProof, UIN: uin, Proof: proof}
			if kind != "missing" {
				message.ShopAuthVersion = shopauth.Version
				message.ShopAuthServerTime = challenge.ShopAuthServerTime
				message.ShopAuthTag, _ = shopauth.NegotiationTag(key, uin, shopauth.Version, challenge.ShopAuthServerTime, "accept")
				if kind == "bad_tag" {
					message.ShopAuthTag[0] ^= 1
				}
			}
			response := exchange(message)
			if kind != "valid" {
				if response.Accepted {
					t.Fatal("downgrade accepted")
				}
				return
			}
			expected, _ := shopauth.NegotiationTag(key, uin, shopauth.Version, challenge.ShopAuthServerTime, "offer")
			if !response.Accepted || response.ShopAuthVersion != shopauth.Version || response.ShopAuthServerTime != challenge.ShopAuthServerTime || !hmac.Equal(expected, response.ShopAuthTag) {
				t.Fatal("modern result invalid")
			}
			security := s.adventureSecurity[accountAuthGrant{RemoteHost: remoteHost(a.remoteAddress), UIN: uin}]
			if security == nil || !security.shopRequired {
				t.Fatal("required flag not attached to password grant")
			}
		})
	}
}

func TestSignedShopRealTCPDispatchEntry(t *testing.T) {
	s, p, _, key, packet := shopSignedFixture(t)
	a, peer := secureTestSocket(t, s, "198.51.100.20:45000")
	signed := shopSealFixture(t, p, key, packet, 1)
	config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTShopType2Session: true}}
	done := make(chan bool, 1)
	go func() {
		done <- s.handleTCPMessageReceived(a.connection, config, a, "signed-wire", "local", a.remoteAddress, signed, time.Now())
	}()
	peer.SetReadDeadline(time.Now().Add(3 * time.Second))
	var header [4]byte
	if _, err := io.ReadFull(peer, header[:]); err != nil {
		t.Fatal(err)
	}
	size := binary.BigEndian.Uint32(header[:])
	if size < 4 || size > 65536 {
		t.Fatal("invalid response size")
	}
	response := make([]byte, size)
	copy(response, header[:])
	if _, err := io.ReadFull(peer, response[4:]); err != nil {
		t.Fatal(err)
	}
	select {
	case keep := <-done:
		if keep {
			t.Fatal("config utility changed its disposable socket lifecycle")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("dispatch deadlocked")
	}
	if !a.auxiliary || a.UIN != p.UIN {
		t.Fatal("real entry did not bind")
	}
	// The same connection must not downgrade after one valid signed request.
	if s.handleTCPMessageReceived(a.connection, config, a, "signed-wire", "local", a.remoteAddress, packet, time.Now()) {
		t.Fatal("real entry allowed unsigned downgrade")
	}
}

func TestSignedShopPurchaseGateLinearizesLoginAndTransport(t *testing.T) {
	for _, kind := range []string{"new_login", "transport_close", "moderation", "owner_retire"} {
		t.Run(kind, func(t *testing.T) {
			s, p, a, key, packet := shopSignedFixture(t)
			if _, err := s.authenticateShopRequest(a, shopSealFixture(t, p, key, packet, 1)); err != nil {
				t.Fatal(err)
			}
			release, err := s.lockSignedShopPurchase(a, p.UIN)
			if err != nil {
				t.Fatal(err)
			}
			started, done := make(chan struct{}), make(chan error, 1)
			go func() {
				close(started)
				switch kind {
				case "new_login":
					done <- s.grantSecureAccountAuth(p, p.remoteAddress, p.UIN, bytes.Repeat([]byte{0x71}, 32))
				case "transport_close":
					p.closeTransport()
					done <- nil
				case "moderation":
					p.markShopModerationKicked()
					done <- nil
				case "owner_retire":
					p.retireShopLiveUIN()
					done <- nil
				}
			}()
			<-started
			select {
			case err := <-done:
				release()
				t.Fatalf("revocation crossed authorized commit: %v", err)
			case <-time.After(30 * time.Millisecond):
			}
			release()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("gate deadlocked")
			}
			// A debit which waited in the application account queue must reauthorize
			// against the new lifecycle, rather than reuse the earlier packet decision.
			if unlock, err := s.lockSignedShopPurchase(a, p.UIN); err == nil {
				unlock()
				t.Fatal("queued stale debit authorized")
			}
		})
	}
}
