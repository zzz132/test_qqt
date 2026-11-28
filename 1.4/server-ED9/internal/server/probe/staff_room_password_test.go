package probe

import (
	"io"
	"net"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomPasswordRequiresPatrolCredentials(t *testing.T) {
	patrol := uint32(game.IdentityPatrol)
	admin := uint32(game.IdentityNetAdmin)
	captain := game.IdentityWithStaffPerks(uint32(game.IdentityAntiCheatCaptain))
	for _, tc := range []struct {
		name          string
		identity      uint32
		ownerIdentity uint32
		password      string
		unlocked      bool
		allowed       bool
	}{
		{name: "patrol missing password", identity: patrol},
		{name: "patrol wrong password", identity: patrol, password: "wrong"},
		{name: "patrol correct password", identity: patrol, password: "secret", allowed: true},
		{name: "patrol administrator owner missing password", identity: patrol, ownerIdentity: admin},
		{name: "patrol administrator owner correct password", identity: patrol, ownerIdentity: admin, password: "secret", allowed: true},
		{name: "patrol inherited perks missing password", identity: game.IdentityWithStaffPerks(patrol)},
		{name: "captain inherited patrol missing password", identity: captain},
		{name: "captain correct password", identity: captain, password: "secret", allowed: true},
		{name: "administrator missing password", identity: admin, allowed: true},
		{name: "administrator with patrol bit", identity: admin | patrol, allowed: true},
		{name: "ordinary missing password"},
		{name: "referee missing password", identity: uint32(game.IdentityReferee)},
		{name: "patrol unlocked room", identity: patrol, unlocked: true, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := &Server{logWriter: io.Discard}
			t.Cleanup(server.roomActors.close)
			ownerProfile := game.DefaultPlayerProfile()
			ownerProfile.PlayerID = 2
			ownerProfile.Identity = tc.ownerIdentity
			owner := &connectionSession{Profile: ownerProfile}
			owner.setUIN(1_000_002)
			owner.livePlayerID.Store(2)
			server.liveSessions = map[net.Conn]*connectionSession{nil: owner}
			if err := server.createSessionRoom(owner, 63, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
				t.Fatal(err)
			}
			state, _ := server.worldState().Room(63)
			if !tc.unlocked {
				properties := state.Snapshot().Properties
				properties.Flag |= roomstate.PropertyFlagPassword
				properties.HasPassword = true
				copy(properties.Password[:], "secret")
				if _, err := state.UpdateProperties(owner.Profile.PlayerID, properties); err != nil {
					t.Fatal(err)
				}
			}
			joinerProfile := game.DefaultPlayerProfile()
			joinerProfile.PlayerID = 1
			joinerProfile.Identity = tc.identity
			joiner := &connectionSession{UIN: 1_000_001, Profile: joinerProfile}
			request := game.EnterRoomRequest{UIN: joiner.UIN, RoomID: 63, RoleID: 1}
			copy(request.Password[:], tc.password)
			response, joined, err := server.enterSessionRoom(joiner, request)
			if !tc.allowed {
				if err == nil || enterRoomRejectionResult(err) != game.EnterRoomResultPasswordIncorrect || joined {
					t.Fatalf("password rejection: joined=%t err=%v", joined, err)
				}
				if joiner.RoomID != 0 || len(state.Snapshot().Members) != 1 {
					t.Fatal("password rejection changed authoritative membership")
				}
				return
			}
			if err != nil || !joined || response.RoomOwnerID != 2 || joiner.RoomID != 63 {
				t.Fatalf("authorized entry: joined=%t owner=%d room=%d err=%v", joined, response.RoomOwnerID, joiner.RoomID, err)
			}
			// A retained member rebuilding the room UI is not a new entry.
			request.Password = [16]byte{}
			_, joined, err = server.enterSessionRoom(joiner, request)
			if err != nil || joined {
				t.Fatalf("retained room re-entry: joined=%t err=%v", joined, err)
			}
		})
	}
}
