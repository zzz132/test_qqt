package probe

import (
	"encoding/binary"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestSignedAccountPendingConfigDoesNotBindIdentity(t *testing.T) {
	s, p, a, key, _ := shopSignedFixture(t)
	packet := roundtripConfigRequest(t, p.UIN)
	sealed := shopSealFixture(t, p, key, packet, 1)
	original, err := s.authenticateSignedAccountRequest(a, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := game.DecodeLocalConfigFileRequest(original); err != nil {
		t.Fatal("signed probe did not restore a valid read-only request", err)
	}
	if a.UIN != 0 || a.boundUIN.Load() != 0 || a.liveUIN.Load() != 0 || a.auxiliary || a.shopSecurity != nil || a.shopPrimary != nil || a.adventureSecurity.Load() != nil {
		t.Fatal("pre-login config probe acquired account or shop ownership")
	}
	b, _ := secureTestSocket(t, s, "203.0.113.8:50100")
	if _, err := s.authenticateSignedAccountRequest(b, sealed); err == nil {
		t.Fatal("pre-login config replay accepted on another socket")
	}
	if _, err := s.authenticateShopRequest(b, sealed); err == nil {
		t.Fatal("config counter was not shared with shop proof replay protection")
	}
}

func TestSignedAccountPendingCannotAuthorizeShopCommands(t *testing.T) {
	for _, command := range []uint16{game.ShopListCommand, game.DealCommitByUINCommand, game.ShopBuyCommand, game.GameMoneyCommand, game.ItemStatusChangeCommand} {
		t.Run(gameCommandTestName(command), func(t *testing.T) {
			s, p, a, key, _ := shopSignedFixture(t)
			payload := make([]byte, 4)
			binary.BigEndian.PutUint32(payload, p.UIN)
			packet := testLocalRoutedPacketWithPayload(t, command, 4, 0xffff, 0, p.UIN, payload)
			if _, err := s.authenticateSignedAccountRequest(a, shopSealFixture(t, p, key, packet, 1)); err == nil {
				t.Fatal("pending grant authorized a non-config main-connection command")
			}
		})
	}
}

func gameCommandTestName(command uint16) string {
	const hex = "0123456789abcdef"
	return string([]byte{hex[command>>12], hex[(command>>8)&15], hex[(command>>4)&15], hex[command&15]})
}

func TestSignedAccountOwnerAndShopShareReplay(t *testing.T) {
	s, p, a, key, packet := shopSignedFixture(t)
	sealed := shopSealFixture(t, p, key, packet, 1)
	if _, err := s.authenticateSignedAccountRequest(p, sealed); err != nil {
		t.Fatal("current main owner key was rejected", err)
	}
	if _, err := s.authenticateShopRequest(a, sealed); err == nil {
		t.Fatal("main connection counter could be replayed on shop socket")
	}
	if _, err := s.authenticateShopRequest(a, shopSealFixture(t, p, key, packet, 2)); err != nil {
		t.Fatal("fresh shop counter was rejected", err)
	}
	if _, err := s.authenticateSignedAccountRequest(p, shopSealFixture(t, p, key, packet, 2)); err == nil {
		t.Fatal("shop counter could be replayed on main socket")
	}
}

func TestSignedAccountPendingConfigRevocation(t *testing.T) {
	for _, kind := range []string{"expired_grant", "closed", "kicked", "transport_closed", "wrong_key", "expired_proof", "replaced"} {
		t.Run(kind, func(t *testing.T) {
			s, p, a, key, _ := shopSignedFixture(t)
			packet := roundtripConfigRequest(t, p.UIN)
			sealed := shopSealFixture(t, p, key, packet, 1)
			switch kind {
			case "expired_grant":
				for grant := range s.pendingAuth {
					s.pendingAuth[grant] = time.Now().Add(-time.Second)
				}
			case "closed":
				s.closeAdventureSecurity()
			case "kicked":
				a.moderationKicked.Store(true)
			case "transport_closed":
				a.transportClosed.Store(true)
			case "wrong_key":
				sealed = shopSealFixture(t, p, make([]byte, 32), packet, 1)
			case "expired_proof":
				var err error
				sealed, err = game.SealShopRequestForTest(packet, key, p.adventureSecurity.Load().identity, 1, time.Now().Add(-time.Second).Unix(), 0x1799)
				if err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := s.grantSecureAccountAuth(p, p.remoteAddress, p.UIN, make([]byte, 32)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.authenticateSignedAccountRequest(a, sealed); err == nil {
				t.Fatal("invalid pre-login config request accepted")
			}
		})
	}
}

func TestSignedAccountMalformedPresentProofIsTerminal(t *testing.T) {
	s, p, a, key, _ := shopSignedFixture(t)
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload, p.UIN+1)
	packet := testLocalRoutedPacketWithPayload(t, game.GetConfigFileCommand, 2, 0xffff, 1, p.UIN, payload)
	sealed := shopSealFixture(t, p, key, packet, 1)
	if _, _, present, err := game.DecodeShopAuthenticatedRequest(sealed); !present || err == nil {
		t.Fatal("fixture did not produce a malformed recognized proof")
	}
	if _, err := s.authenticateSignedAccountRequest(a, sealed); err == nil {
		t.Fatal("malformed recognized proof fell through to legacy protocol")
	}
	if original, err := s.authenticateSignedAccountRequest(a, []byte("non-game frame")); err != nil || string(original) != "non-game frame" {
		t.Fatal("non-game protocol handoff was rejected", err)
	}
}
