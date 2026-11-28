package probe

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/server/persistence"
)

type dS03PublicHealthView struct {
	Kind, EventID, Status, Qualification string
	HealthOrdinal                        uint64
}

func dS03PublicWindowHealthViews(t *testing.T, o *dS03WireObserver) []dS03PublicHealthView {
	t.Helper()
	rows, err := o.f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var result []dS03PublicHealthView
	for _, row := range rows {
		if row.UIN != o.f.owner.UIN || row.Action != "health_only" {
			continue
		}
		switch row.Kind {
		case "memory_window_v1":
			var proof persistence.MemoryWindowObservationAudit
			if err := json.Unmarshal(row.Evidence, &proof); err != nil {
				t.Fatal(err)
			}
			if proof.Action != "health_only" || proof.ActualAction != "none" || proof.ExperienceDebit != 0 || proof.HealthOrdinal == 0 {
				t.Fatal("invalid or punitive v1 health audit DTO", proof)
			}
			result = append(result, dS03PublicHealthView{Kind: row.Kind, EventID: row.ID, Status: proof.Status, HealthOrdinal: proof.HealthOrdinal})
		case "memory_window_v2":
			var proof persistence.MemoryWindowV2ObservationAudit
			if err := json.Unmarshal(row.Evidence, &proof); err != nil {
				t.Fatal(err)
			}
			if proof.SchemaVersion != 2 || proof.Action != "health_only" || proof.ActualAction != "none" || proof.ExperienceDebit != 0 || proof.HealthOrdinal == 0 {
				t.Fatal("invalid or punitive v2 health audit DTO", proof)
			}
			result = append(result, dS03PublicHealthView{Kind: row.Kind, EventID: row.ID, Status: proof.Status, Qualification: proof.QualificationSHA256, HealthOrdinal: proof.HealthOrdinal})
		}
	}
	return result
}

// A round fixture may legitimately process a result between transitions. Check
// account immutability immediately around each monitor operation, rather than
// mistaking a real fixture round result for a monitor experience mutation.
func dS03PublicMonitorPreservesAccounts(t *testing.T, o *dS03WireObserver, action func() dS03WireReply) dS03WireReply {
	t.Helper()
	ownerBefore, err := o.f.server.playerStore.Load(t.Context(), o.f.owner.UIN)
	if err != nil {
		t.Fatal(err)
	}
	peerBefore, err := o.f.server.playerStore.Load(t.Context(), o.f.peer.UIN)
	if err != nil {
		t.Fatal(err)
	}
	reply := action()
	ownerAfter, err := o.f.server.playerStore.Load(t.Context(), o.f.owner.UIN)
	if err != nil || !reflect.DeepEqual(ownerBefore, ownerAfter) {
		t.Fatal("monitor request changed its owning account", err)
	}
	peerAfter, err := o.f.server.playerStore.Load(t.Context(), o.f.peer.UIN)
	if err != nil || !reflect.DeepEqual(peerBefore, peerAfter) {
		t.Fatal("monitor request changed another account", err)
	}
	return reply
}

// Select alone with a >=90s timeout. This performs one real 31-second wait;
// it neither reads nor mutates a monitor budget, private clock or binding.
func TestDS03V1V2ShareTrustedLoginBudgetAcrossPublicWireAndRealTime(t *testing.T) {
	f := dS03AdventureWindowFixture(t)
	f.server.config.EnableMemoryWindowV2Monitor = true
	f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = strings.Repeat("c", 64)
	o := dS03Observe(t, f)
	trusted := o.f.owner.adventureSecurity.Load()
	if trusted == nil {
		t.Fatal("synthetic trusted login prerequisite")
	}
	identity, replay := trusted.identity, trusted.replay
	assertSameGrant := func() {
		t.Helper()
		if o.f.owner.adventureSecurity.Load() != trusted || trusted.identity != identity || trusted.replay != replay {
			t.Fatal("fixture accidentally created a new password grant/key identity")
		}
	}

	firstReady := o.ready(t, dS03Window, strings.Repeat("a", 32))
	firstRequest := dS03PublicWindowRequest(t, o, dS03Window, dS03WindowReport(firstReady, 1, "module_unknown", "0", strings.Repeat("0", 32)))
	firstID := dS03RequireACK(t, dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
		return dS03PublicWindowSendBytes(t, o, dS03Window, firstRequest)
	}), firstReady, 1, "monitor_health")
	firstObserved := time.Now()
	views := dS03PublicWindowHealthViews(t, o)
	if len(views) != 1 || views[0].Kind != "memory_window_v1" || views[0].EventID != firstID || views[0].HealthOrdinal != 1 {
		t.Fatal("first v1 signed ACK/public ordinal prerequisite", views)
	}
	zero := strings.Repeat("0", 116)
	assertLimited := func(label string, ready dS03ReadyNotice) []byte {
		t.Helper()
		assertSameGrant()
		if time.Since(firstObserved) >= 25*time.Second {
			t.Fatal("fixture exhausted the early-window margin; this is not a product counterexample")
		}
		request := dS03PublicWindowRequest(t, o, dS03PublicV2, dS03PublicV2Report(ready, 1, "profile_unverified", "00000", zero))
		for attempt := 0; attempt < 2; attempt++ {
			reply := dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
				return dS03PublicWindowSendBytes(t, o, dS03PublicV2, request)
			})
			if time.Since(firstObserved) >= 30*time.Second {
				t.Fatal("fixture crossed the real interval during an early assertion")
			}
			t.Logf("transition=%s retry=%d since_v1_ACK=%v result=%s actual_ACK_count=%d", label, attempt, time.Since(firstObserved), reply.result, len(dS03ACKs(reply)))
			if reply.result != "qqt_memorywindow_v2_health_rate_limited" {
				t.Fatalf("same trusted login budget or pending sequence reset after %s: %s", label, reply.result)
			}
			dS03RequireNoACK(t, reply)
		}
		if got := dS03PublicWindowHealthViews(t, o); len(got) != 1 || got[0].HealthOrdinal != 1 {
			t.Fatal("rejected public v2 transition consumed persisted ordinal", got)
		}
		return request
	}

	ready := dS03PublicV2Ready(t, o, strings.Repeat("a", 32), memorywindowv2.ZeroDigest)
	assertLimited("v1_to_v2_same_socket", ready)
	ready = dS03PublicV2Ready(t, o, strings.Repeat("a", 32), memorywindowv2.ZeroDigest)
	assertLimited("same_READY", ready)
	ready = dS03PublicV2Ready(t, o, strings.Repeat("b", 32), memorywindowv2.ZeroDigest)
	assertLimited("new_producer", ready)

	startReadyReentryAdventure(t, o.f)
	firstGame := o.f.owner.CurrentGameID
	if firstGame == 0 {
		t.Fatal("actual first round fixture did not start")
	}
	ready = dS03PublicV2Ready(t, o, strings.Repeat("c", 32), memorywindowv2.ZeroDigest)
	assertLimited("preparing_to_round1", ready)
	finishReadyReentryAdventure(t, o.f)
	startReadyReentryAdventure(t, o.f)
	if o.f.owner.CurrentGameID == 0 || o.f.owner.CurrentGameID == firstGame {
		t.Fatal("actual round end/start did not produce a different game")
	}
	ready = dS03PublicV2Ready(t, o, strings.Repeat("d", 32), memorywindowv2.ZeroDigest)
	assertLimited("round1_end_to_round2", ready)
	o.reconnectSameGrant(t, "d-s03-v2-independent-real-time-reconnect")
	assertSameGrant()
	ready = dS03PublicV2Ready(t, o, strings.Repeat("e", 32), memorywindowv2.ZeroDigest)
	pending := assertLimited("same_grant_new_socket", ready)

	deadline := firstObserved.Add(31 * time.Second)
	if remaining := time.Until(deadline); remaining > 0 {
		t.Logf("one real public-window wait: %v", remaining)
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	}
	assertSameGrant()
	secondID := dS03RequireACK(t, dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
		return dS03PublicWindowSendBytes(t, o, dS03PublicV2, pending)
	}), ready, 1, "monitor_health")
	secondObserved := time.Now()
	if secondID == firstID {
		t.Fatal("different protocol/scope health transition reused v1 receipt")
	}
	views = dS03PublicWindowHealthViews(t, o)
	if len(views) != 2 || views[0].HealthOrdinal != 1 || views[1].Kind != "memory_window_v2" || views[1].HealthOrdinal != 2 || views[1].EventID != secondID || views[1].Status != "profile_unverified" || views[1].Qualification != memorywindowv2.ZeroDigest {
		t.Fatal("shared trusted-login public ordinal did not advance exactly 1 to 2", views)
	}
	if got := dS03RequireACK(t, dS03PublicWindowSendBytes(t, o, dS03PublicV2, pending), ready, 1, "monitor_health"); got != secondID {
		t.Fatal("accepted exact health retransmission changed its public receipt")
	}

	// An ordinary OK sample must declare the reviewed nonzero catalog; use a
	// real READY qualification change instead of constructing an illegal report.
	baselineReady := dS03PublicV2Ready(t, o, strings.Repeat("f", 32), strings.Repeat("c", 64))
	baseline := dS03PublicWindowRequest(t, o, dS03PublicV2, dS03PublicV2Report(baselineReady, 1, "ok", "1ffff", memorywindowv2.BaselineHex))
	dS03RequireACK(t, dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
		return dS03PublicWindowSendBytes(t, o, dS03PublicV2, baseline)
	}), baselineReady, 1, "no_change")
	recoveryReady := dS03PublicV2Ready(t, o, strings.Repeat("7", 32), memorywindowv2.ZeroDigest)
	recoveryRequest := dS03PublicWindowRequest(t, o, dS03PublicV2, dS03PublicV2Report(recoveryReady, 1, "profile_unverified", "00000", zero))
	recovery := dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
		return dS03PublicWindowSendBytes(t, o, dS03PublicV2, recoveryRequest)
	})
	if time.Since(secondObserved) >= 30*time.Second {
		t.Fatal("fixture crossed recovery interval before assertion")
	}
	if recovery.result != "qqt_memorywindow_v2_health_rate_limited" {
		t.Error("ordinary baseline/READY qualification change reset shared budget", recovery.result)
	}
	dS03RequireNoACK(t, recovery)
	// Switching back to v1 also cannot get a fresh budget after v2's commit.
	back := o.ready(t, dS03Window, strings.Repeat("8", 32))
	backRequest := dS03PublicWindowRequest(t, o, dS03Window, dS03WindowReport(back, 1, "window_unreadable", "0", strings.Repeat("0", 32)))
	backReply := dS03PublicMonitorPreservesAccounts(t, o, func() dS03WireReply {
		return dS03PublicWindowSendBytes(t, o, dS03Window, backRequest)
	})
	if backReply.result != "qqt_memorywindow_health_rate_limited" {
		t.Error("switch back to v1 reset the shared health interval", backReply.result)
	}
	dS03RequireNoACK(t, backReply)
	if got := dS03PublicWindowHealthViews(t, o); len(got) != 2 || got[1].HealthOrdinal != 2 {
		t.Fatal("recovery or protocol switch consumed/reset persisted ordinal", got)
	}
	assertSameGrant()
	t.Log("actual v1 signed ACK/ordinal1, six v2 early transitions without ACK, same-grant reconnect/two real fixture rounds, real31s v2 signed ACK/ordinal2, original-values recovery and v1 return observed; no private budget/clock/binding access")
}
