package probe

import (
	"net"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestLiveRoomParticipantIgnoresAuxiliaryIdentity(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession)}
	add := func(uin uint32, roomID uint16, auxiliary bool) *connectionSession {
		s := &connectionSession{Profile: game.DefaultPlayerProfile(), auxiliary: auxiliary}
		s.Profile.PlayerID = 91
		s.setUIN(uin)
		s.setRoomID(roomID)
		c, remote := net.Pipe()
		t.Cleanup(func() { c.Close(); remote.Close() })
		server.liveSessions[c] = s
		return s
	}
	server.liveSessions[nil] = nil
	add(2_000_001, 42, true)
	add(2_000_002, 43, false)
	add(2_000_003, 0, false).spectatingRoomID.Store(42)
	if got := server.liveRoomSessionForPlayer(42, 91); got != nil {
		t.Fatal("an auxiliary, spectator or different room supplied the participant identity")
	}
	primary := add(1_000_001, 42, false)
	for attempt := 0; attempt < 20; attempt++ {
		if got := server.liveRoomSessionForPlayer(42, 91); got != primary {
			t.Fatal("room participant lookup did not retain the primary connection")
		}
	}
	primary.setRoomID(0)
	if got := server.liveRoomSessionForPlayer(42, 91); got != nil {
		t.Fatal("departed participant fell back to an auxiliary connection")
	}
}
