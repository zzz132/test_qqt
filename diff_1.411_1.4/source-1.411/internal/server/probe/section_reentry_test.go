package probe

import (
	"testing"

	"qqtang/internal/protocol/game"
)

func TestDistrictLogoutClearsUDPRoutesBeforeTCPClosure(t *testing.T) {
	server, owner, _ := newRoomPeerUDPTestServer(t)
	uin := owner.UIN
	server.roomPeerUDPPresence = map[uint32]roomPeerUDPEndpoint{
		uin: {PlayerID: owner.Profile.PlayerID, Session: owner},
	}
	server.beginRoomPeerUDPSequenceGenerationLocked(uin, 700)
	if err := server.logoutSession(owner, "district-exit"); err != nil {
		t.Fatal(err)
	}
	if _, found := server.roomPeerUDPPresence[uin]; found {
		t.Fatal("district logout retained the old UDP receiver until socket closure")
	}
	state := server.roomPeerUDPSequences[uin]
	if state == nil || state.Active || state.NativeInitialized {
		t.Fatalf("district logout retained active native sequence: %+v", state)
	}
	server.unregisterLiveSession(owner.connection)
	if owner.UIN != 0 || owner.liveUIN.Load() != 0 || owner.RoomID != 0 || owner.worldUIN != 0 ||
		owner.CurrentGameID != 0 || owner.CurrentStageGameID != 0 || owner.CurrentMapID != 0 {
		t.Fatal("district logout left room/game identity behind")
	}
	// The process/account remain usable; selection opens a fresh hall identity.
	replacement := &connectionSession{Profile: game.DefaultPlayerProfile()}
	result := server.handleLoginRequest(replacement, "district-reenter", owner.remoteAddress, welcomeLoginRequestPacket(t, uin))
	if !result.keepConnection || result.result != "qqt_login_success" || replacement.RoomID != 0 {
		t.Fatalf("district reentry rejected or restored a room: %+v", result)
	}
}
