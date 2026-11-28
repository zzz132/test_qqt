package probe

// Independent proposed counterexample. NOT RUN by D. This uses only existing
// synthetic account fixtures, net.Pipe and the real lease/dispatcher functions.
// It intentionally does NOT call grantSecureAccountAuth for the replacement.
import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestDS01HealthBudgetSurvivesSameLoginGrantSocketReplacement(t *testing.T) {
	f, _ := windowFixture(t)
	old := f.owner
	windowReady(t, f, old, strings.Repeat("a", 32))
	zero := strings.Repeat("0", 32)
	_, first := windowDispatch(t, f, old, windowReportText(old, 1, "module_unknown", "0", zero))
	if first.result != "qqt_memorywindow_monitor_health" || old.memoryWindowHealthOrdinal != 1 {
		t.Fatal(first.result)
	}
	lastWrite := old.memoryWindowHealthLastWrite
	security := old.adventureSecurity.Load()
	if security == nil {
		t.Fatal("fixture lacks authenticated login grant")
	}
	identity, replay := security.identity, security.replay
	f.server.rememberAuthenticatedSession(old, old.remoteAddress)
	lease, ok := f.server.authenticatedSession(old.remoteAddress, old.UIN)
	if !ok || lease.AdventureSecurity != security {
		t.Fatal("original trusted login lease was not retained")
	}

	// Retire only this owned inert transport; retain the authoritative room
	// and authenticated reconnect lease, as in the existing continuation test.
	old.transportClosed.Store(true)
	old.liveUIN.Store(0)
	f.server.detachAdventureSecurity(old)
	f.server.liveMu.Lock()
	delete(f.server.liveSessions, old.connection)
	f.server.liveMu.Unlock()
	connection, peer := net.Pipe()
	t.Cleanup(func() { connection.Close(); peer.Close() })
	resumed := &connectionSession{}
	if !f.server.registerLiveSession(resumed, connection, "d-s01-same-grant-reconnect", old.localAddress, old.remoteAddress) {
		t.Fatal("own net.Pipe registration failed")
	}
	resumed.mu.Lock()
	claimed := f.server.claimLiveUINFromLease(resumed, resumed.remoteAddress, old.UIN)
	resumed.mu.Unlock()
	if !claimed {
		t.Fatal("real same-login lease claim failed: this is a fixture prerequisite, not the budget assertion")
	}
	if resumed.adventureSecurity.Load() != security || security.identity != identity || security.replay != replay {
		t.Fatal("replacement obtained a new login grant/key identity instead of reusing the old grant")
	}
	if resumed.connectionID == old.connectionID || resumed.UIN != old.UIN {
		t.Fatal("not a new socket of the same authenticated account")
	}
	f.owner = resumed // Existing MAC fixture selects the original owner's 0x51 key.
	_, ready := windowDispatch(t, f, resumed, windowReadyText(resumed, strings.Repeat("b", 32)))
	if ready.result != "qqt_memorywindow_ready" || resumed.memoryWindow == nil {
		t.Fatal("replacement READY prerequisite", ready.result)
	}
	if time.Since(lastWrite) >= 30*time.Second {
		t.Fatal("fixture exceeded the rate window; rerun instead of interpreting as product evidence")
	}
	_, got := windowDispatch(t, f, resumed, windowReportText(resumed, 1, "module_unknown", "0", zero))
	rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	t.Logf("same_grant=true same_identity=true same_replay=true old_ordinal=%d new_ordinal=%d new_last_write=%v result=%s rows=%d",
		old.memoryWindowHealthOrdinal, resumed.memoryWindowHealthOrdinal, resumed.memoryWindowHealthLastWrite, got.result, len(rows))
	// A new password proof may start a new lifetime. This test creates none.
	// Under a per-trusted-login 30s budget this second write must not happen.
	if got.result != "qqt_memorywindow_health_rate_limited" || got.postResponse != nil || resumed.memoryWindow.LastSequence != 0 {
		t.Errorf("same-login reconnect reset health budget: result=%s response=%t sequence=%d; want health_rate_limited/no ACK/sequence=0", got.result, got.postResponse != nil, resumed.memoryWindow.LastSequence)
	}
	if err != nil || len(rows) != 1 {
		t.Errorf("same-login reconnect appended health evidence within 30s: rows=%d error=%v; want one original row", len(rows), err)
	}
	assertMonitorAccountsUntouched(t, f)
}
