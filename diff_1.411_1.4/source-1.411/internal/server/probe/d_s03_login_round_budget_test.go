package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/memorywindow"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/server/persistence"
)

// This setup reuses the existing genuine room start/end fixture. Only the
// inert fixture authentication and t.TempDir SQLite are added. No production
// budget layout or private clock is specified or modified.
func dS03AdventureWindowFixture(t *testing.T) matchStartDeliveryFixture {
	t.Helper()
	f := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	f.config.Response.QQTGameEventRelay = true
	f.server.config.EnableIntegrity15Monitor = true
	f.server.config.EnableIntegrity15DirectBan = false
	f.server.config.EnableMemoryWindowMonitor = true
	f.server.authenticationState = newAuthenticationState()
	f.server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	t.Cleanup(f.server.closeAdventureSecurity)
	var err error
	f.server.playerStore, err = persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "d-s03-round-health.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.server.playerStore.Close() })
	for i, actor := range []*connectionSession{f.owner, f.peer} {
		actor.connectionID = fmt.Sprintf("d-s03-round-owner-%d", i)
		actor.Profile.Nickname = fmt.Sprintf("owned-synthetic-%d", i)
		actor.Profile.GameInfo.Point, actor.Profile.GameInfo.ExtPoint = 100000, 100000
		if err = f.server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
			t.Fatal(err)
		}
		key := bytes.Repeat([]byte{byte(0x51 + i)}, 32)
		if err = f.server.grantSecureAccountAuth(actor, actor.remoteAddress, actor.UIN, key); err != nil || !f.server.bindAdventureSecurity(actor, actor.remoteAddress, actor.UIN, nil) {
			t.Fatal("isolated original password-grant fixture failed", err)
		}
	}
	return f
}

func dS03HealthProofs(t *testing.T, o *dS03WireObserver) []persistence.MemoryWindowObservationAudit {
	t.Helper()
	rows, err := o.f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var result []persistence.MemoryWindowObservationAudit
	for _, row := range rows {
		if row.UIN != o.f.owner.UIN || row.Kind != "memory_window_v1" || row.Action != "health_only" {
			continue
		}
		var proof persistence.MemoryWindowObservationAudit
		if err = json.Unmarshal(row.Evidence, &proof); err != nil {
			t.Fatal(err)
		}
		if proof.ActualAction != "none" || proof.ExperienceDebit != 0 {
			t.Fatal("health evidence became punitive", proof)
		}
		result = append(result, proof)
	}
	return result
}

// This is the sole longer extension: about 31 seconds, with no private clock
// hook and no sleeps in the fast tests. Select separately with a >=75s Go
// timeout. It is not skipped by default and does not modify original tests.
func TestDS03LoginBudgetAndOrdinalAcrossREADYProducerRoundSocketReal30SecondWindow(t *testing.T) {
	o := dS03Observe(t, dS03AdventureWindowFixture(t))
	ready := o.ready(t, dS03Window, strings.Repeat("a", 32))
	zero := strings.Repeat("0", 32)
	firstID := dS03RequireACK(t, o.send(t, dS03Window, dS03WindowReport(ready, 1, "module_unknown", "0", zero)), ready, 1, "monitor_health")
	firstCommitted := time.Now()
	proofs := dS03HealthProofs(t, o)
	if len(proofs) != 1 || proofs[0].HealthOrdinal != 1 {
		t.Fatal("first persisted health ordinal", proofs)
	}
	assertLimited := func(label string, r dS03ReadyNotice, seq uint32) {
		t.Helper()
		if time.Since(firstCommitted) >= 30*time.Second {
			t.Fatal("fixture crossed real rate boundary before the assertion; this is not a product counterexample")
		}
		reply := o.send(t, dS03Window, dS03WindowReport(r, seq, "profile_unverified", "0", zero))
		t.Logf("transition=%s elapsed=%v result=%s ACK_count=%d", label, time.Since(firstCommitted), reply.result, len(dS03ACKs(reply)))
		if reply.result != "qqt_memorywindow_health_rate_limited" || len(dS03ACKs(reply)) != 0 {
			t.Fatalf("same trusted login health budget reset after %s: result=%s ACKs=%v", label, reply.result, dS03ACKs(reply))
		}
		if got := dS03HealthProofs(t, o); len(got) != 1 || got[0].HealthOrdinal != 1 {
			t.Fatal("rejected transition consumed a persisted ordinal", got)
		}
	}
	// Same producer READY preserves the sequence; a new producer starts its
	// own wire sequence, but neither creates a new trusted-login budget.
	same := o.ready(t, dS03Window, strings.Repeat("a", 32))
	assertLimited("same_READY", same, 2)
	changed := o.ready(t, dS03Window, strings.Repeat("b", 32))
	assertLimited("new_producer", changed, 1)
	startReadyReentryAdventure(t, o.f)
	firstGame := o.f.owner.CurrentGameID
	if firstGame == 0 {
		t.Fatal("first real round did not start")
	}
	inRound := o.ready(t, dS03Window, strings.Repeat("c", 32))
	assertLimited("preparing_to_round1", inRound, 1)
	finishReadyReentryAdventure(t, o.f)
	startReadyReentryAdventure(t, o.f)
	if o.f.owner.CurrentGameID == 0 || o.f.owner.CurrentGameID == firstGame {
		t.Fatal("actual end/start did not create a second round")
	}
	secondRound := o.ready(t, dS03Window, strings.Repeat("d", 32))
	assertLimited("round1_end_to_round2", secondRound, 1)
	o.reconnectSameGrant(t, "d-s03-real-round-short-reconnect")
	resumed := o.ready(t, dS03Window, strings.Repeat("e", 32))
	assertLimited("new_socket_same_grant", resumed, 1)

	// The only way to observe the next committed ordinal via the existing
	// public contract without implementation-specific timestamp mutation is
	// to let the real thirty-second budget expire once.
	deadline := firstCommitted.Add(31 * time.Second)
	if remaining := time.Until(deadline); remaining > 0 {
		t.Logf("waiting once for public 30s rate window: %v", remaining)
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	pending := dS03WindowReport(resumed, 1, "profile_unverified", "0", zero)
	secondID := dS03RequireACK(t, o.send(t, dS03Window, pending), resumed, 1, "monitor_health")
	if secondID == firstID {
		t.Fatal("different accepted health transition reused the old scope/state receipt")
	}
	proofs = dS03HealthProofs(t, o)
	if len(proofs) != 2 || proofs[0].HealthOrdinal != 1 || proofs[1].HealthOrdinal != 2 {
		t.Fatal("trusted-login ordinal reset or rejected/failed transition consumed it", proofs)
	}
	if got := dS03RequireACK(t, o.send(t, dS03Window, pending), resumed, 1, "monitor_health"); got != secondID {
		t.Fatal("identical retry changed its receipt")
	}
	baseline := dS03WindowReport(resumed, 2, "ok", "f", memorywindow.BaselineHex)
	dS03RequireACK(t, o.send(t, dS03Window, baseline), resumed, 2, "no_change")
	recovery := o.send(t, dS03Window, dS03WindowReport(resumed, 3, "window_unreadable", "0", zero))
	if recovery.result != "qqt_memorywindow_health_rate_limited" {
		t.Error("baseline recovery reset the trusted-login budget", recovery.result)
	}
	dS03RequireNoACK(t, recovery)
	if got := dS03HealthProofs(t, o); len(got) != 2 || got[1].HealthOrdinal != 2 {
		t.Fatal("post-recovery rejection consumed a persisted ordinal", got)
	}
	t.Log("wire sequence, actual two-round lifecycle, same grant reconnect, and persisted ordinal 1→2 observed without private budget access")
}
