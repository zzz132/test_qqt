package probe

import (
	"net"
	"runtime"
	"testing"
	"time"
)

// Uses real applicationMu as a barrier, not a production-global test hook.
// Swap(nil) on pendingProfile proves initial candidate selection has finished.
// Holding applicationMu then prevents hydration from finishing until the
// selected candidate has completed departure AND unregister.
func TestMainPromotionCannotPromoteUnregisteredCandidate(t *testing.T) {
	server, primary, _ := sugarCacheFixture(t)
	security := &adventureLoginSecurity{attached: 1, expires: time.Now().Add(time.Hour)}
	server.adventureSecurity = map[accountAuthGrant]*adventureLoginSecurity{
		{RemoteHost: remoteHost(primary.remoteAddress), UIN: primary.UIN}: security,
	}
	primary.adventureSecurity.Store(security)
	connection, peer := net.Pipe()
	t.Cleanup(func() { server.stopTCP(connection); connection.Close(); peer.Close() })
	next := &connectionSession{connection: connection, remoteAddress: "192.0.2.10:41000"}
	server.liveSessions[connection] = next
	if err := server.bindSessionContinuation(next, primary.UIN); err != nil {
		t.Fatal(err)
	}
	if next.adventureSecurity.Load() != security || security.attached != 2 {
		t.Fatal("fixture did not attach the pending candidate")
	}
	server.roomPeerUDPPresence = map[uint32]roomPeerUDPEndpoint{
		primary.UIN: {PlayerID: primary.Profile.PlayerID, Session: primary},
	}
	queued := clonePlayerProfile(primary.Profile)
	primary.pendingProfile.Store(&queued)
	server.playerService = nil // Force actual players() through applicationMu.
	server.applicationMu.Lock()
	locked := true
	defer func() {
		if locked {
			server.applicationMu.Unlock()
		}
	}()
	finished := make(chan bool, 1)
	go func() {
		primary.mu.Lock()
		promoted := server.promoteSessionContinuation(primary, "barrier-owner")
		primary.mu.Unlock()
		finished <- promoted
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for primary.pendingProfile.Load() != nil {
		select {
		case <-deadline.C:
			server.applicationMu.Unlock()
			locked = false
			<-finished
			t.Fatal("promotion never reached post-selection hydration barrier")
		default:
			runtime.Gosched()
		}
	}

	// The selected candidate completely terminates while promotion is stopped.
	next.mu.Lock()
	server.handleConnectionDeparture(next, "barrier-candidate")
	next.mu.Unlock()
	server.unregisterLiveSession(next.connection)
	if next.adventureSecurity.Load() != nil || security.attached != 1 {
		t.Fatal("candidate departure did not detach security before resume")
	}
	if _, present := server.liveSessions[next.connection]; present {
		t.Fatal("candidate remained registered")
	}
	server.applicationMu.Unlock()
	locked = false
	var promoted bool
	select {
	case promoted = <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("promotion did not finish after barrier release")
	}
	if promoted || next.liveUIN.Load() != 0 || primary.liveUIN.Load() == 0 {
		t.Errorf("unexpected owner transfer: promoted=%t next=%d old=%d", promoted, next.liveUIN.Load(), primary.liveUIN.Load())
	}
	if server.roomPeerUDPPresence[primary.UIN].Session != primary {
		t.Error("UDP ownership moved to a dead candidate")
	}
	// Drop the only legitimate remaining attachment. A dead candidate must not
	// regain a reference after its terminal cleanup.
	server.detachAdventureSecurity(primary)
	if next.adventureSecurity.Load() != nil || security.attached != 0 {
		t.Errorf("post-unregister security reattachment: nextAttached=%t attached=%d, want false/0", next.adventureSecurity.Load() != nil, security.attached)
	}
}
