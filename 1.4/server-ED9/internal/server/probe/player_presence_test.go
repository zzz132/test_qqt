package probe

import (
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func TestProtocolKinMembersProjectsLiveStatusIndependentlyOfAuthority(t *testing.T) {
	members := []persistence.KinMember{
		{UIN: 1_000_001, Nickname: "one", Status: 0, AuthorityID: persistence.KinAuthorityOwner},
		{UIN: 1_000_002, Nickname: "two", Status: 3, AuthorityID: persistence.KinAuthorityMember},
	}
	projected := protocolKinMembers(members, map[uint32]struct{}{1_000_001: {}})
	if projected[0].Status&1 == 0 {
		t.Fatalf("online owner status = %d, want bit 0 set", projected[0].Status)
	}
	if projected[1].Status&1 != 0 {
		t.Fatalf("offline member status = %d, want bit 0 clear", projected[1].Status)
	}
	if got := projected[0].Status >> 24 & 0x0f; got != persistence.KinAuthorityOwner {
		t.Fatalf("owner authority nibble = %d, want %d", got, persistence.KinAuthorityOwner)
	}
	if got := projected[1].Status >> 24 & 0x0f; got != persistence.KinAuthorityMember {
		t.Fatalf("member authority nibble = %d, want %d", got, persistence.KinAuthorityMember)
	}
	const unrelatedStatusBits = uint32(0xf0fffffe)
	if projected[1].Status&unrelatedStatusBits != members[1].Status&unrelatedStatusBits {
		t.Fatalf("unrelated status bits changed from %08x to %08x", members[1].Status, projected[1].Status)
	}
	if projected[0].Grade != persistence.KinAuthorityOwner || projected[1].Grade != persistence.KinAuthorityMember {
		t.Fatalf("wire authority grades = %d/%d", projected[0].Grade, projected[1].Grade)
	}
}

func TestOnlineUsersForGMUsesPrimaryUniqueSessions(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession)}
	oneServer, oneClient := net.Pipe()
	defer oneServer.Close()
	defer oneClient.Close()
	auxServer, auxClient := net.Pipe()
	defer auxServer.Close()
	defer auxClient.Close()

	opened := time.Date(2026, 9, 13, 2, 3, 4, 0, time.UTC)
	profile := game.DefaultPlayerProfile()
	profile.PlayerID = 17
	primary := &connectionSession{UIN: 1000001, Profile: profile, remoteAddress: "198.51.100.4:4000", openedAt: opened}
	primary.setUIN(primary.UIN)
	if err := server.createSessionRoom(primary, 9, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	auxiliary := &connectionSession{auxiliary: true, remoteAddress: "198.51.100.4:4001", openedAt: opened}
	auxiliary.liveUIN.Store(1000001)

	server.liveSessions[oneServer] = primary
	server.liveSessions[auxServer] = auxiliary
	users := server.onlineUsersForGM()
	if len(users) != 1 {
		t.Fatalf("online users = %+v", users)
	}
	user := users[0]
	if user.UIN != 1000001 || user.PlayerID != 17 || user.RoomID != 9 ||
		user.RemoteAddress != "198.51.100.4:4000" || !user.ConnectedAt.Equal(opened) {
		t.Fatalf("online user = %+v", user)
	}
}
