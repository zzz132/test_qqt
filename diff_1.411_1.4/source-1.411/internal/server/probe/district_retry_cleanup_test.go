package probe

import (
	"net"
	"sync"
	"testing"
	"time"
)

// A slow departure must not turn an already verified local navigation attempt
// into a password rejection after that departure finally completes.
func TestDistrictRetryAfterCleanupTimeout(t *testing.T) {
	server, address, _ := districtTestServer(t)
	old := districtTestLogin(t, address, "", districtTestUIN)
	owner := districtTestSession(t, server, old)
	if !districtTestProof(t, address, "", districtTestUIN, districtTestPassword) {
		t.Fatal("fresh local fixture login was not accepted")
	}
	owner.mu.Lock()
	var once sync.Once
	unlock := func() { once.Do(func() { owner.mu.Unlock() }) }
	defer unlock()
	first := districtTestDial(t, address, "")
	if _, err := first.Write(welcomeLoginRequestPacket(t, districtTestUIN)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-owner.done:
	case <-time.After(2 * time.Second):
		t.Fatal("old local fixture transport was not retired")
	}
	first.SetReadDeadline(time.Now().Add(districtTakeoverTimeout + 2*time.Second))
	if _, err := districtTestReadFrame(first); err == nil {
		t.Fatal("first login completed while old cleanup was blocked")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatalf("server did not finish its bounded cleanup wait: %v", err)
	}
	unlock()
	select {
	case <-owner.cleanupDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old local fixture did not finish cleanup")
	}
	retry := districtTestDial(t, address, "")
	if _, err := retry.Write(welcomeLoginRequestPacket(t, districtTestUIN)); err != nil {
		t.Fatal(err)
	}
	packet, err := districtTestReadFrame(retry)
	if err != nil {
		t.Fatalf("same verified local navigation could not retry after cleanup: %v", err)
	}
	if response := welcomeLoginResponse(t, packet); response.ResultID != 0 {
		t.Fatalf("retry failed: %d", response.ResultID)
	}
}
