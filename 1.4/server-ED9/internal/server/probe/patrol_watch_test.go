package probe

import (
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestPatrolWatchRecognizesStoredStaffIdentity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		identity  uint32
		authority persistence.Authority
		want      string
	}{
		{"net admin", uint32(game.IdentityNetAdmin), persistence.AuthorityPlayer, "net_admin"},
		{"net admin with perks", game.IdentityWithStaffPerks(uint32(game.IdentityNetAdmin)), persistence.AuthorityPlayer, "net_admin"},
		{"patrol identity", game.IdentityWithStaffPerks(uint32(game.IdentityPatrol)), persistence.AuthorityPlayer, "patrol"},
		{"inspector grant", 0, persistence.AuthorityInspector, "inspector"},
		{"senior GM grant", 0, persistence.AuthoritySeniorGM, "senior_gm"},
		{"ordinary player", 0, persistence.AuthorityPlayer, ""},
		{"purple diamond", uint32(game.IdentityPurpleDiamond), persistence.AuthorityPlayer, ""},
		{"referee", game.IdentityWithStaffPerks(uint32(game.IdentityReferee)), persistence.AuthorityPlayer, ""},
		{"streamer", game.IdentityWithStaffPerks(uint32(game.IdentityStreamer)), persistence.AuthorityPlayer, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "watch.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			profile := game.DefaultPlayerProfile()
			profile.Identity = tc.identity
			if err := store.Save(t.Context(), 1, profile); err != nil {
				t.Fatal(err)
			}
			if err := store.SetAuthority(t.Context(), 1, tc.authority); err != nil {
				t.Fatal(err)
			}
			server := &Server{playerStore: store}
			got, err := server.patrolWatchAuthority(1)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("watch authority = %q, %v; want %q", got, err, tc.want)
			}
			// Exercise the real UI's screen CAP route as well as the helper.
			// A forged/stale session identity cannot grant an ordinary account
			// a button; the persisted staff identity or authority must permit it.
			session := &connectionSession{UIN: 1, Profile: game.DefaultPlayerProfile()}
			session.Profile.Identity = uint32(game.IdentityNetAdmin)
			session.liveUIN.Store(1)
			cap := server.executeSpectatorScreenCommand(session, []string{"screen", "status"})
			if strings.HasSuffix(cap, "CAP|1") != (tc.want != "") {
				t.Fatalf("screen CAP trusted the wrong identity: %q, want role %q", cap, tc.want)
			}
		})
	}
}

func TestNetAdminWatchesLockedFullRoomWithoutModerationGrant(t *testing.T) {
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	adminProfile := game.DefaultPlayerProfile()
	adminProfile.Identity = game.IdentityWithStaffPerks(uint32(game.IdentityNetAdmin))
	if err := store.Save(t.Context(), 1, adminProfile); err != nil {
		t.Fatal(err)
	}
	ownerProfile := game.DefaultPlayerProfile()
	ownerProfile.PlayerID = 2
	server := &Server{playerStore: store, logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	owner := &connectionSession{UIN: 2, Profile: ownerProfile}
	if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	state, _ := server.worldState().Room(63)
	properties := state.Snapshot().Properties
	properties.Flag |= roomstate.PropertyFlagPassword
	properties.HasPassword = true
	copy(properties.Password[:], "locked-room")
	if _, err := state.UpdateProperties(ownerProfile.PlayerID, properties); err != nil {
		t.Fatal(err)
	}
	ownerSeat := state.Snapshot().Members[0].SeatID
	for seat := byte(1); seat <= roomstate.RoomSeatCount; seat++ {
		if seat != ownerSeat {
			if _, err := state.SetSeatLocked(ownerProfile.PlayerID, seat, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := state.StartMatch(99); err != nil {
		t.Fatal(err)
	}
	// The login projection predates the GM grant. Authorization must read the
	// stored identity rather than trusting either a stale or forged live flag.
	admin := &connectionSession{UIN: 1, Profile: game.DefaultPlayerProfile()}
	message, after := server.executePlayerFeatureCommand(admin, "patrol watch 63")
	if after != nil || admin.spectatingRoomID.Load() != 63 || admin.RoomID != 0 || admin.liveRoomID.Load() != 0 || admin.CurrentGameID != 0 {
		t.Fatalf("net-admin watch = %q, room=%d", message, admin.spectatingRoomID.Load())
	}
	if snapshot := state.Snapshot(); len(snapshot.Members) != 1 || snapshot.Properties != properties || snapshot.Capacity() != 1 || snapshot.OwnerID != ownerProfile.PlayerID {
		t.Fatal("spectator changed room membership, password, seats or owner")
	}
	for _, command := range []string{"patrol warn 2 reason", "patrol ban 2 permanent reason", "patrol dissolve 63 reason"} {
		message, after = server.executePlayerFeatureCommand(admin, command)
		if after != nil || !strings.Contains(message, "没有巡查权限") {
			t.Fatalf("watch identity gained moderation authority: %s: %q", command, message)
		}
	}
	if authority, err := store.Authority(t.Context(), 1); err != nil || authority != persistence.AuthorityPlayer {
		t.Fatalf("watching changed stored authority: %q, %v", authority, err)
	}
	message, after = server.executePlayerFeatureCommand(admin, "patrol watch off")
	if after != nil || admin.spectatingRoomID.Load() != 0 || !strings.Contains(message, "已退出") {
		t.Fatalf("net-admin watch off = %q", message)
	}
	actions, err := store.ModerationActions(t.Context(), 10)
	if err != nil || len(actions) != 2 || actions[0].Action != "spectator_leave" || actions[1].Action != "spectator_join" {
		t.Fatalf("watch audit = %+v, %v", actions, err)
	}
	for _, action := range actions {
		if action.ActorUIN != 1 || action.ActorAuthority != "net_admin" || action.RoomID != 63 {
			t.Fatalf("incorrect net-admin audit attribution: %+v", action)
		}
	}
	admin.Profile.Identity = adminProfile.Identity
	adminProfile.Identity = 0
	if err := store.SaveWithManagedIdentity(t.Context(), 1, adminProfile); err != nil {
		t.Fatal(err)
	}
	message, after = server.executePlayerFeatureCommand(admin, "patrol watch 63")
	if after != nil || admin.spectatingRoomID.Load() != 0 || !strings.Contains(message, "没有旁观权限") {
		t.Fatalf("revoked stored identity was accepted via stale session: %q", message)
	}
}
