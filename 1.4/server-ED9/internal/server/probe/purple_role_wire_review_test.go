package probe

import (
	"context"
	"encoding/binary"
	"io"
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/game/roledata"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// Independent review: the real admission and login handlers must project the
// corrected role into the actual legacy wire response, without persisting a
// temporary privilege. All accounts and entitlement clocks are local fixtures.
func TestRootPurpleExpiryAuthenticatedWireRecovery(t *testing.T) {
	cases := []struct {
		name               string
		role               byte
		expired, permanent bool
		want               byte
	}{
		{"expired13", 13, true, false, 23}, {"expired14", 14, true, false, 23},
		{"expired15", 15, true, false, 23}, {"expired16", 16, true, false, 23},
		{"active13", 13, false, false, 13}, {"permanent13", 13, true, true, 13},
		{"normal", 9, true, false, 9}, {"random", 23, true, false, 23},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { store.Close() })
			const uin uint32 = 1000997
			profile := game.DefaultPlayerProfile()
			profile.GameInfo.RoleID = tc.role
			if tc.permanent {
				profile.Identity |= uint32(game.IdentityPurpleDiamond)
			}
			if err = store.Save(ctx, uin, profile); err != nil {
				t.Fatal(err)
			}
			granted := time.Now().Add(-time.Minute)
			if tc.expired {
				granted = time.Now().Add(-48 * time.Hour)
			}
			_, err = store.ClaimWelcomeGift(ctx, uin, persistence.WelcomeGiftCampaign{
				ID: "root-offline-expiry-wire", PurpleDiamondDuration: 24 * time.Hour,
			}, granted)
			if err != nil {
				t.Fatal(err)
			}
			rules, err := roledata.LoadRules(filepath.Join("..", "..", "..", "configs", "role-rules.json"))
			if err != nil {
				t.Fatal(err)
			}
			server := &Server{playerStore: store, roleRules: rules, logWriter: io.Discard,
				authenticationState: newAuthenticationState()}
			session := &connectionSession{Profile: game.DefaultPlayerProfile()}
			payload := make([]byte, 53)
			binary.BigEndian.PutUint32(payload, uin)
			binary.BigEndian.PutUint16(payload[32:], 1)
			payload[38] = tc.role
			packet := testLocalRoutedPacketWithPayload(t, game.LoginCommand, 2, 0xffff, 1, uin, payload)
			request, err := game.DecodeLocalLoginRequest(packet)
			if err != nil {
				t.Fatal(err)
			}
			const remote = "192.0.2.55:41000"
			server.grantAccountAuth(remote, uin)
			if !server.prepareDistrictLoginTakeover(session, "root-wire-review", remote, request) {
				t.Fatal("authenticated stale-role admission rejected")
			}
			result := server.handleLoginRequest(session, "root-wire-review", remote, packet)
			if !result.handled || !result.keepConnection || len(result.response) == 0 {
				t.Fatalf("login failed: handled=%t keep=%t bytes=%d", result.handled, result.keepConnection, len(result.response))
			}
			response := welcomeLoginResponse(t, result.response)
			if response.GameInfo.RoleID != tc.want || session.selectedRoleID() != tc.want || session.Profile.GameInfo.RoleID != tc.want {
				t.Fatalf("role mismatch wire=%d selected=%d profile=%d want=%d", response.GameInfo.RoleID, session.selectedRoleID(), session.Profile.GameInfo.RoleID, tc.want)
			}
			wantPurple := !tc.expired || tc.permanent
			if (response.Identity&uint32(game.IdentityPurpleDiamond) != 0) != wantPurple {
				t.Fatalf("wire purple bit=%d wantActive=%t", response.Identity, wantPurple)
			}
			stored, err := store.Load(ctx, uin)
			if err != nil {
				t.Fatal(err)
			}
			if stored.Identity != profile.Identity || session.Profile.Identity != profile.Identity {
				t.Fatal("timed identity was persisted or stored in permanent session profile")
			}
			if len(stored.Inventory) != len(profile.Inventory) {
				t.Fatal("role recovery changed inventory")
			}
		})
	}
}
