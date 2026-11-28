package probe

import (
	"io"
	"net"
	"testing"
	"time"
)

// Reuse only the frozen a01 test's ordinary auth/net.Pipe fixture helpers.
// The original a01 parent is compiled but not selected by this runner.
// No moderation/transport flag, lease, owner or membership map is fabricated.
type qqt2LeaseCommitGate struct {
	fixture                qqt2AtomicLeaseFixture
	a, b                   *connectionSession
	peerA, peerB           net.Conn
	resultA, resultB       chan error
	heldLive, heldA, heldB bool
	doneA, doneB           bool
	actionResult           chan int
	actionDone             bool
}

func qqt2LeaseCommitPipe(t *testing.T, server *Server, id, remote string) (*connectionSession, net.Conn) {
	t.Helper()
	connection, peer := net.Pipe()
	session := &connectionSession{}
	if !server.registerLiveSession(session, connection, id, "127.0.0.1:18000", remote) {
		connection.Close()
		peer.Close()
		t.Fatal("FIXTURE_INCOMPLETE: commit candidate registration rejected")
	}
	t.Cleanup(func() {
		server.unregisterLiveSession(connection)
		server.detachAdventureSecurity(session)
		connection.Close()
		peer.Close()
	})
	return session, peer
}

func qqt2LeaseHoldCommits(t *testing.T) *qqt2LeaseCommitGate {
	t.Helper()
	g := &qqt2LeaseCommitGate{fixture: qqt2AtomicLeaseSetup(t), resultA: make(chan error, 1), resultB: make(chan error, 1)}
	server, uin := g.fixture.server, g.fixture.uin
	g.a, g.peerA = qqt2LeaseCommitPipe(t, server, "A", "127.0.0.1:41001")
	g.b, g.peerB = qqt2LeaseCommitPipe(t, server, "B", "127.0.0.1:41002")
	server.authMu.Lock()
	baseline := g.fixture.security.attached
	server.authMu.Unlock()
	if baseline != 0 || g.a.adventureSecurity.Load() != nil || g.b.adventureSecurity.Load() != nil {
		t.Fatal("FIXTURE_INCOMPLETE: candidates attached before their binds")
	}
	// Registered last: unwind the real gates and join workers before the
	// registered connection/security cleanup functions can run.
	t.Cleanup(func() {
		if g.heldLive {
			server.liveMu.Unlock()
		}
		if g.heldA {
			g.a.mu.Unlock()
		}
		if g.heldB {
			g.b.mu.Unlock()
		}
		for name, result := range map[string]<-chan error{"A": g.resultA, "B": g.resultB} {
			if name == "A" && g.doneA || name == "B" && g.doneB {
				continue
			}
			select {
			case <-result:
			case <-time.After(3 * time.Second):
				t.Errorf("FIXTURE_INCOMPLETE: cleanup could not join bind %s", name)
			}
		}
		if g.actionResult != nil && !g.actionDone {
			select {
			case <-g.actionResult:
			case <-time.After(3 * time.Second):
				t.Error("FIXTURE_INCOMPLETE: cleanup could not join real close/revocation API")
			}
		}
	})
	server.liveMu.Lock()
	g.heldLive = true
	go func() { g.resultA <- server.bindSessionContinuation(g.a, uin) }()
	go func() { g.resultB <- server.bindSessionContinuation(g.b, uin) }()
	qqt2AtomicLeaseAwait(t, "both_initial_bound_uin", func() bool { return g.a.boundUIN.Load() == uin && g.b.boundUIN.Load() == uin })
	qqt2AtomicLeaseAwait(t, "hold_A_after_initial_bind", func() bool { g.heldA = g.a.mu.TryLock(); return g.heldA })
	qqt2AtomicLeaseAwait(t, "hold_B_after_initial_bind", func() bool { g.heldB = g.b.mu.TryLock(); return g.heldB })
	server.liveMu.Unlock()
	g.heldLive = false
	qqt2AtomicLeaseAwait(t, "both_nil_primary_security_attached", func() bool {
		server.authMu.Lock()
		defer server.authMu.Unlock()
		return g.fixture.security.attached == baseline+2 && g.a.adventureSecurity.Load() == g.fixture.security && g.b.adventureSecurity.Load() == g.fixture.security
	})
	if g.a.liveUIN.Load() != 0 || g.b.liveUIN.Load() != 0 {
		t.Fatal("FIXTURE_INCOMPLETE: bind published before the held commit gates")
	}
	return g
}

func (g *qqt2LeaseCommitGate) action(t *testing.T, name string, invoke func() int) int {
	t.Helper()
	// No liveMu is held here. GM takes its normal RLock then revokes auth;
	// stopTCP takes its normal Lock then closes this owned net.Pipe endpoint.
	// Neither API needs the candidate's held session.mu to finish.
	g.actionResult = make(chan int, 1)
	go func() { g.actionResult <- invoke() }()
	select {
	case result := <-g.actionResult:
		g.actionDone = true
		t.Logf("LEASE_COMMIT_API %s completed result=%d while both session gates held", name, result)
		return result
	case <-time.After(3 * time.Second):
		t.Fatalf("FIXTURE_INCOMPLETE: real %s API could not finish with session gates held", name)
		return 0
	}
}

func (g *qqt2LeaseCommitGate) releaseA(t *testing.T) error {
	t.Helper()
	g.a.mu.Unlock()
	g.heldA = false
	err := qqt2AtomicLeaseResult(t, "A", g.resultA)
	g.doneA = true
	return err
}

func (g *qqt2LeaseCommitGate) releaseB(t *testing.T) error {
	t.Helper()
	g.b.mu.Unlock()
	g.heldB = false
	err := qqt2AtomicLeaseResult(t, "B", g.resultB)
	g.doneB = true
	return err
}

func qqt2LeaseCommitEOF(t *testing.T, name string, peer net.Conn) {
	t.Helper()
	// net.Pipe rejects deadline updates once the opposite end is closed;
	// that is expected here, but EOF still must be observed by the read.
	if err := peer.SetReadDeadline(time.Now().Add(time.Second)); err != nil && err != io.ErrClosedPipe {
		t.Fatalf("FIXTURE_INCOMPLETE: %s peer deadline: %v", name, err)
	}
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("FIXTURE_INCOMPLETE: real API did not close %s pipe: n=%d err=%v", name, n, err)
	}
	t.Logf("LEASE_COMMIT_CLOSE %s peer observed EOF", name)
}

func qqt2LeaseCommitRolledBack(session *connectionSession) bool {
	session.mu.Lock()
	defer session.mu.Unlock()
	return session.UIN == 0 && session.boundUIN.Load() == 0 && session.liveUIN.Load() == 0 && !session.continuation && session.livePlayerID.Load() == 0 && session.liveRoomID.Load() == 0 && session.RoomID == 0 && session.CurrentGameID == 0 && session.CurrentStageGameID == 0 && session.CurrentMapID == 0
}

func TestQQT2AuthenticatedLeaseCommitRevocation(t *testing.T) {
	t.Run("gm_after_security_before_commit", func(t *testing.T) {
		g := qqt2LeaseHoldCommits(t)
		server, uin := g.fixture.server, g.fixture.uin
		// This is the real production callback installed through
		// gm.WithBanEnforcement. The fixture invokes enforcement only; no GM
		// HTTP endpoint or persistent account penalty is created or exercised.
		kicked := g.action(t, "gmAccountBanned", func() int { return server.gmAccountBanned(uin) })
		if kicked != 2 || !g.a.moderationKicked.Load() || !g.b.moderationKicked.Load() {
			t.Fatalf("FIXTURE_INCOMPLETE: actual account enforcement did not mark both pending connections: kicked=%d", kicked)
		}
		server.authMu.Lock()
		revoked := len(server.adventureSecurity) == 0 && len(server.authenticatedSessions) == 0 && len(server.pendingAuth) == 0 && len(server.navigationAuth) == 0
		server.authMu.Unlock()
		if !revoked {
			t.Fatal("FIXTURE_INCOMPLETE: real GM callback did not revoke the security registry and lease")
		}
		qqt2LeaseCommitEOF(t, "A", g.peerA)
		qqt2LeaseCommitEOF(t, "B", g.peerB)
		errA, errB := g.releaseA(t), g.releaseB(t)
		owners := qqt2AtomicLeaseOwners(server, uin)
		t.Logf("LEASE_COMMIT_RESULT gm errA=%v errB=%v owners=%v kicked=%d", errA, errB, owners, kicked)
		if errA == nil || errB == nil || len(owners) != 0 || !qqt2LeaseCommitRolledBack(g.a) || !qqt2LeaseCommitRolledBack(g.b) {
			t.Errorf("LEASE_COMMIT_REVOKED_OWNER: GM revocation completed before commit but a revoked candidate published or retained identity; errA=%v errB=%v owners=%v", errA, errB, owners)
		}
	})

	t.Run("stop_tcp_after_security_before_commit", func(t *testing.T) {
		g := qqt2LeaseHoldCommits(t)
		server, uin := g.fixture.server, g.fixture.uin
		g.action(t, "stopTCP_A", func() int { server.stopTCP(g.a.connection); return 0 })
		if !g.a.transportClosed.Load() || g.a.moderationKicked.Load() || g.b.transportClosed.Load() || g.b.moderationKicked.Load() {
			t.Fatal("FIXTURE_INCOMPLETE: actual stopTCP did not isolate the intended transport")
		}
		qqt2LeaseCommitEOF(t, "A", g.peerA)
		errA, errB := g.releaseA(t), g.releaseB(t)
		owners := qqt2AtomicLeaseOwners(server, uin)
		t.Logf("LEASE_COMMIT_RESULT stopTCP errA=%v errB=%v owners=%v", errA, errB, owners)
		if errA == nil || errB != nil || len(owners) != 1 || owners[0] != "B" || !qqt2LeaseCommitRolledBack(g.a) {
			t.Errorf("LEASE_COMMIT_CLOSED_OWNER: stopTCP completed before commit but the closed candidate owned or blocked the live candidate; errA=%v errB=%v owners=%v", errA, errB, owners)
		} else {
			qqt2AtomicLeaseAssertLobby(t, g.fixture, g.b, true)
		}
	})

	// Preserve the same three normal assertions from the frozen a01 parent.
	t.Run("sequential_same_host_continuation", func(t *testing.T) {
		fixture := qqt2AtomicLeaseSetup(t)
		a := qqt2AtomicLeaseConnection(t, fixture.server, "A", "127.0.0.1:41001")
		b := qqt2AtomicLeaseConnection(t, fixture.server, "B", "127.0.0.1:41002")
		if err := fixture.server.bindSessionContinuation(a, fixture.uin); err != nil {
			t.Fatal(err)
		}
		if err := fixture.server.bindSessionContinuation(b, fixture.uin); err != nil {
			t.Fatal(err)
		}
		qqt2AtomicLeaseAssertLobby(t, fixture, a, true)
		qqt2AtomicLeaseAssertLobby(t, fixture, b, false)
		if owners := qqt2AtomicLeaseOwners(fixture.server, fixture.uin); len(owners) != 1 || owners[0] != "A" || a.routingPlayerID() != b.routingPlayerID() {
			t.Fatalf("normal continuation manufactured another owner or changed actor: owners=%v", owners)
		}
	})

	t.Run("different_host_rejected", func(t *testing.T) {
		fixture := qqt2AtomicLeaseSetup(t)
		b := qqt2AtomicLeaseConnection(t, fixture.server, "wrong-host", "127.0.0.2:41002")
		err := fixture.server.bindSessionContinuation(b, fixture.uin)
		if err == nil || b.UIN != 0 || b.boundUIN.Load() != 0 || b.liveUIN.Load() != 0 || b.adventureSecurity.Load() != nil || len(qqt2AtomicLeaseOwners(fixture.server, fixture.uin)) != 0 {
			t.Fatalf("different-host lease was not rejected cleanly: err=%v", err)
		}
	})

	t.Run("login_claim_existing_owner_rejected", func(t *testing.T) {
		fixture := qqt2AtomicLeaseSetup(t)
		a := qqt2AtomicLeaseConnection(t, fixture.server, "A", "127.0.0.1:41001")
		b := qqt2AtomicLeaseConnection(t, fixture.server, "B", "127.0.0.1:41002")
		if err := fixture.server.bindSessionContinuation(a, fixture.uin); err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		accepted := fixture.server.claimLiveUINFromLease(b, b.remoteAddress, fixture.uin)
		b.mu.Unlock()
		owners := qqt2AtomicLeaseOwners(fixture.server, fixture.uin)
		if accepted || len(owners) != 1 || owners[0] != "A" || b.liveUIN.Load() != 0 {
			t.Fatalf("existing owner login guard changed: accepted=%v owners=%v", accepted, owners)
		}
		qqt2AtomicLeaseAssertLobby(t, fixture, a, true)
	})
}
