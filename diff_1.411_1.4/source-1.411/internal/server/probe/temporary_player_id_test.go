package probe

import (
	"net"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestTemporaryPlayerIDIsAllocatedPerLiveSessionAndReused(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession)}
	firstServer, firstClient := net.Pipe()
	secondServer, secondClient := net.Pipe()
	thirdServer, thirdClient := net.Pipe()
	defer firstServer.Close()
	defer firstClient.Close()
	defer secondServer.Close()
	defer secondClient.Close()
	defer thirdServer.Close()
	defer thirdClient.Close()

	first := &connectionSession{Profile: game.PlayerProfile{PlayerID: 21688}}
	second := &connectionSession{Profile: game.PlayerProfile{PlayerID: 21688}}
	third := &connectionSession{Profile: game.PlayerProfile{PlayerID: 21688}}
	server.registerLiveSession(first, firstServer, "first", "local", "remote")
	server.registerLiveSession(second, secondServer, "second", "local", "remote")
	server.registerLiveSession(third, thirdServer, "third", "local", "remote")

	if !server.claimLiveUIN(first, 1_000_001) || first.Profile.PlayerID != 1 {
		t.Fatalf("first temporary ID = %d", first.Profile.PlayerID)
	}
	if !server.claimLiveUIN(second, 1_000_002) || second.Profile.PlayerID != 2 {
		t.Fatalf("second temporary ID = %d", second.Profile.PlayerID)
	}
	if first.Profile.PlayerID == second.Profile.PlayerID {
		t.Fatalf("live sessions share temporary ID %d", first.Profile.PlayerID)
	}

	first.setUIN(0)
	if !server.claimLiveUIN(third, 1_000_003) || third.Profile.PlayerID != 1 {
		t.Fatalf("released temporary ID was not reused: %d", third.Profile.PlayerID)
	}

	updated := game.DefaultPlayerProfile()
	updated.PlayerID = 21688
	second.replaceProfile(updated)
	if second.Profile.PlayerID != 2 {
		t.Fatalf("profile refresh changed temporary ID: got %d want 2", second.Profile.PlayerID)
	}
}
