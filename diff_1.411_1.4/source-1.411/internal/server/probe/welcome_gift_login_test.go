package probe

import (
	"context"
	"encoding/binary"
	"io"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
	"qqtang/internal/server/persistence"
)

func TestWelcomeGiftAuthenticatedLoginProjectsTimedPurpleWithoutRepeatingRewards(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	const uin uint32 = 1_000_781
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Money = 137
	profile.Identity = uint32(game.IdentityOrdinary)
	if err := store.Save(ctx, uin, profile); err != nil {
		t.Fatal(err)
	}
	shipped, err := LoadConfig(filepath.Join("..", "..", "..", "configs", "server-directory-local-ui.json"))
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the actual shipped campaign through authenticated login instead
	// of a hand-copied reward list that could drift from release configuration.
	config := Config{WelcomeGift: shipped.WelcomeGift}
	packet := welcomeLoginRequestPacket(t, uin)
	firstTimed := make(map[uint16]game.ItemInfo)
	for attempt := range 2 {
		// A new server/session models a fully disconnected player logging in again.
		server := &Server{
			config: config, playerStore: store, logWriter: io.Discard,
			authenticationState: newAuthenticationState(),
		}
		remote := "192.0.2.10:41000"
		server.grantAccountAuth(remote, uin)
		session := &connectionSession{Profile: game.DefaultPlayerProfile()}
		result := server.handleLoginRequest(session, "welcome-login", remote, packet)
		if !result.handled || !result.keepConnection || len(result.response) == 0 {
			t.Fatalf("login %d did not succeed: handled=%t keep=%t response=%d", attempt+1, result.handled, result.keepConnection, len(result.response))
		}
		if session.Profile.Identity&uint32(game.IdentityPurpleDiamond) != 0 {
			t.Fatalf("login %d put temporary purple diamond into session profile: identity=%d", attempt+1, session.Profile.Identity)
		}
		if session.Profile.GameInfo.Money != 137 {
			t.Fatalf("login %d session money = %d, want 137", attempt+1, session.Profile.GameInfo.Money)
		}
		wire := welcomeLoginResponse(t, result.response)
		if wire.Identity&uint32(game.IdentityPurpleDiamond) == 0 {
			t.Fatalf("login %d did not project temporary purple diamond to client: identity=%d", attempt+1, wire.Identity)
		}
		if wire.GameInfo.Money != 137 {
			t.Fatalf("login %d client money = %d, want 137", attempt+1, wire.GameInfo.Money)
		}
		seenTimed := make(map[uint16]bool)
		for _, item := range wire.Items {
			var expected uint32
			switch item.ItemID {
			case 121, 99:
				expected = 7
			case 400:
				expected = 180
			case 1666:
				start := time.Unix(int64(item.BuyTime), 0).UTC()
				expected = uint32(start.AddDate(10, 0, 0).Sub(start) / (24 * time.Hour))
			default:
				continue
			}
			if item.AvailPeriod != expected || item.BuyTime == 0 {
				t.Fatalf("login %d did not preserve timed item: %+v, want period %d", attempt+1, item, expected)
			}
			if attempt == 0 {
				firstTimed[item.ItemID] = item
			} else if item != firstTimed[item.ItemID] {
				t.Fatalf("repeat login extended timed item %d: %+v vs %+v", item.ItemID, item, firstTimed[item.ItemID])
			}
			seenTimed[item.ItemID] = true
		}
		if len(seenTimed) != 4 {
			t.Fatalf("login %d projected %d timed items, want 4", attempt+1, len(seenTimed))
		}
	}

	stored, err := store.Load(ctx, uin)
	if err != nil {
		t.Fatal(err)
	}
	if stored.GameInfo.Money != 137 || stored.Identity&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatalf("durable profile after two logins = money %d, identity %d", stored.GameInfo.Money, stored.Identity)
	}
	for itemID, want := range map[uint16]uint32{20050: 360, 20045: 60, 20057: 5, 20056: 5, 460: 15, 453: 15, 437: 15, 436: 15, 435: 15, 403: 15, 402: 15} {
		found := false
		for _, item := range stored.Inventory {
			if item.ItemID == itemID {
				found = true
				if item.NumOfItem != want {
					t.Fatalf("item %d quantity after two logins = %d, want %d", itemID, item.NumOfItem, want)
				}
			}
		}
		if !found {
			t.Fatalf("welcome item %d missing after login", itemID)
		}
	}
	for _, item := range stored.Inventory {
		if item.ItemID == 20044 {
			t.Fatalf("superseded small stamina welcome reward remains: %+v", item)
		}
	}
	pets, err := store.ListPets(ctx, uin)
	if err != nil || len(pets) != 1 || pets[0].PetTypeID != 25029 {
		t.Fatalf("pets after two logins = %+v, %v", pets, err)
	}
	projected, err := (&Server{playerStore: store}).effectivePublicProfile(ctx, uin, stored, time.Now().Add(31*24*time.Hour))
	if err != nil || projected.Identity&uint32(game.IdentityPurpleDiamond) != 0 {
		t.Fatalf("purple diamond remained active after 31 days: identity=%d, err=%v", projected.Identity, err)
	}
}

func welcomeLoginRequestPacket(t *testing.T, uin uint32) []byte {
	t.Helper()
	payload := make([]byte, 53)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	copy(payload[8:28], []byte("LocalPlayer"))
	binary.BigEndian.PutUint16(payload[32:34], 1)
	payload[38] = game.DefaultPlayerProfile().GameInfo.RoleID
	return testLocalRoutedPacketWithPayload(t, game.LoginCommand, 2, 0xffff, 1, uin, payload)
}

func welcomeLoginResponse(t *testing.T, packet []byte) game.LoginResponse {
	t.Helper()
	if len(packet) < 50 || string(packet[18:50]) != string(directory.LocalST) {
		t.Fatal("login response has no local game envelope")
	}
	plaintext, err := qqtea.Decrypt(packet[50:], directory.LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(plaintext) < 14 || binary.BigEndian.Uint16(plaintext[0:2]) != game.LoginCommand {
		t.Fatalf("unexpected login response command or length: %x", plaintext)
	}
	response, err := game.ParseLoginResponseNetwork(plaintext[14:])
	if err != nil {
		t.Fatal(err)
	}
	return response
}
