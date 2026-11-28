package probe

import (
	"bytes"
	"io"
	"net"
	"sort"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// This fixture calls ordinary authentication/lease/owner methods with net.Pipe
// connections and an in-memory world. It never opens a player database, starts
// a listener, or calls probe.New/native/client code. The fixed key is synthetic.
type qqt2AtomicLeaseFixture struct {
	server   *Server
	uin      uint32
	security *adventureLoginSecurity
}

func qqt2AtomicLeaseConnection(t *testing.T, server *Server, id, remote string) *connectionSession {
	t.Helper()
	connection, peer := net.Pipe()
	session := &connectionSession{}
	if !server.registerLiveSession(session, connection, id, "127.0.0.1:18000", remote) {
		connection.Close()
		peer.Close()
		t.Fatal("FIXTURE_INCOMPLETE: ordinary connection registration rejected")
	}
	t.Cleanup(func() {
		server.unregisterLiveSession(connection)
		server.detachAdventureSecurity(session)
		connection.Close()
		peer.Close()
	})
	return session
}

func qqt2AtomicLeaseSetup(t *testing.T) qqt2AtomicLeaseFixture {
	t.Helper()
	server := &Server{
		liveSessions:        make(map[net.Conn]*connectionSession),
		authenticationState: newAuthenticationState(),
		logWriter:           io.Discard,
	}
	server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	t.Cleanup(server.closeAdventureSecurity)
	const uin uint32 = 1_000_091
	primary := qqt2AtomicLeaseConnection(t, server, "retired-lobby-owner", "127.0.0.1:41000")
	primary.Profile = game.DefaultPlayerProfile()
	primary.Profile.PlayerID = 71
	if err := server.grantSecureAccountAuth(primary, primary.remoteAddress, uin, bytes.Repeat([]byte{0x47}, 32)); err != nil {
		t.Fatalf("FIXTURE_INCOMPLETE: ordinary security grant: %v", err)
	}
	if !server.bindAdventureSecurity(primary, primary.remoteAddress, uin, nil) || !server.claimLiveUIN(primary, uin) {
		t.Fatal("FIXTURE_INCOMPLETE: original authenticated owner claim failed")
	}
	if err := server.worldState().EnterLobby(uin, primary.Profile); err != nil {
		t.Fatalf("FIXTURE_INCOMPLETE: ordinary lobby entry: %v", err)
	}
	primary.mu.Lock()
	server.rememberAuthenticatedSession(primary, primary.remoteAddress)
	primary.mu.Unlock()
	security := primary.adventureSecurity.Load()
	lease, ok := server.authenticatedSession(primary.remoteAddress, uin)
	if !ok || security == nil || lease.AdventureSecurity != security || lease.RoomID != 0 || lease.Profile.PlayerID != 71 {
		t.Fatal("FIXTURE_INCOMPLETE: real lobby lease or security identity missing")
	}
	// Real lobby departure detaches this security reference; unregister then
	// removes the old TCP from the owner scan. Do not fabricate liveUIN=0.
	primary.mu.Lock()
	server.handleConnectionDeparture(primary, primary.connectionID)
	primary.mu.Unlock()
	server.unregisterLiveSession(primary.connection)
	if got := qqt2AtomicLeaseOwners(server, uin); len(got) != 0 {
		t.Fatalf("FIXTURE_INCOMPLETE: old owner still registered: %v", got)
	}
	server.authMu.Lock()
	attached := security.attached
	server.authMu.Unlock()
	if attached != 0 || primary.adventureSecurity.Load() != nil {
		t.Fatal("FIXTURE_INCOMPLETE: original lobby security was not detached")
	}
	return qqt2AtomicLeaseFixture{server: server, uin: uin, security: security}
}

func qqt2AtomicLeaseOwners(server *Server, uin uint32) []string {
	server.liveMu.RLock()
	defer server.liveMu.RUnlock()
	var owners []string
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == uin {
			owners = append(owners, session.connectionID)
		}
	}
	sort.Strings(owners)
	return owners
}

func qqt2AtomicLeaseAwait(t *testing.T, name string, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		if condition() {
			t.Logf("LEASE_ATOMIC_GATE %s reached", name)
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("FIXTURE_INCOMPLETE: gate %s not reached", name)
		case <-tick.C:
		}
	}
}

func qqt2AtomicLeaseResult(t *testing.T, name string, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(3 * time.Second):
		t.Fatalf("FIXTURE_INCOMPLETE: %s bind did not finish", name)
		return nil
	}
}

func qqt2AtomicLeaseAssertLobby(t *testing.T, fixture qqt2AtomicLeaseFixture, session *connectionSession, owner bool) {
	t.Helper()
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.UIN != fixture.uin || session.boundUIN.Load() != fixture.uin || session.adventureSecurity.Load() != fixture.security || session.Profile.PlayerID == 0 {
		t.Fatal("ordinary lobby continuation lost its identity or key")
	}
	if (session.liveUIN.Load() == fixture.uin) != owner || session.continuation == owner {
		t.Fatalf("ordinary lobby owner/continuation mismatch: live=%d continuation=%v owner=%v", session.liveUIN.Load(), session.continuation, owner)
	}
	if session.RoomID != 0 || session.liveRoomID.Load() != 0 || session.CurrentGameID != 0 || session.CurrentStageGameID != 0 || session.CurrentMapID != 0 {
		t.Fatal("lobby continuation acquired game context")
	}
}

func TestQQT2AuthenticatedLeaseAtomicOwner(t *testing.T) {
	t.Run("concurrent_nil_primary", func(t *testing.T) {
		fixture := qqt2AtomicLeaseSetup(t)
		server, uin := fixture.server, fixture.uin
		a := qqt2AtomicLeaseConnection(t, server, "A", "127.0.0.1:41001")
		b := qqt2AtomicLeaseConnection(t, server, "B", "127.0.0.1:41002")
		server.authMu.Lock()
		baseline := fixture.security.attached
		server.authMu.Unlock()
		if baseline != 0 || a.adventureSecurity.Load() != nil || b.adventureSecurity.Load() != nil {
			t.Fatal("FIXTURE_INCOMPLETE: candidates were already attached")
		}
		resultA, resultB := make(chan error, 1), make(chan error, 1)
		heldLive, heldA, heldB, doneA, doneB := false, false, false, false, false
		// Every fatal gate failure first releases the real locks, then joins
		// both bind calls. A timeout is not classified as the expected red.
		defer func() {
			if heldLive {
				server.liveMu.Unlock()
			}
			if heldA {
				a.mu.Unlock()
			}
			if heldB {
				b.mu.Unlock()
			}
			for name, result := range map[string]<-chan error{"A": resultA, "B": resultB} {
				if name == "A" && doneA || name == "B" && doneB {
					continue
				}
				select {
				case <-result:
				case <-time.After(3 * time.Second):
					t.Errorf("FIXTURE_INCOMPLETE: cleanup could not join %s", name)
				}
			}
		}()
		server.liveMu.Lock()
		heldLive = true
		go func() { resultA <- server.bindSessionContinuation(a, uin) }()
		go func() { resultB <- server.bindSessionContinuation(b, uin) }()
		qqt2AtomicLeaseAwait(t, "both_initial_bound_uin", func() bool {
			return a.boundUIN.Load() == uin && b.boundUIN.Load() == uin
		})
		qqt2AtomicLeaseAwait(t, "hold_A_after_initial_bind", func() bool { heldA = a.mu.TryLock(); return heldA })
		qqt2AtomicLeaseAwait(t, "hold_B_after_initial_bind", func() bool { heldB = b.mu.TryLock(); return heldB })
		server.liveMu.Unlock()
		heldLive = false
		qqt2AtomicLeaseAwait(t, "both_nil_primary_security_attached", func() bool {
			server.authMu.Lock()
			defer server.authMu.Unlock()
			return fixture.security.attached == baseline+2 && a.adventureSecurity.Load() == fixture.security && b.adventureSecurity.Load() == fixture.security
		})
		if a.liveUIN.Load() != 0 || b.liveUIN.Load() != 0 {
			t.Fatal("FIXTURE_INCOMPLETE: owner published before the controlled release")
		}
		a.mu.Unlock()
		heldA = false
		errA := qqt2AtomicLeaseResult(t, "A", resultA)
		doneA = true
		if errA != nil || len(qqt2AtomicLeaseOwners(server, uin)) != 1 || a.liveUIN.Load() != uin {
			t.Fatalf("FIXTURE_INCOMPLETE: first legitimate bind failed: %v", errA)
		}
		select {
		case err := <-resultB:
			doneB = true
			t.Fatalf("FIXTURE_INCOMPLETE: B finished while its session gate was held: %v", err)
		default:
		}
		b.mu.Unlock()
		heldB = false
		errB := qqt2AtomicLeaseResult(t, "B", resultB)
		doneB = true
		owners := qqt2AtomicLeaseOwners(server, uin)
		t.Logf("LEASE_ATOMIC_RESULT first_error=%v second_error=%v owners=%v A_live=%d B_live=%d", errA, errB, owners, a.liveUIN.Load(), b.liveUIN.Load())
		if errB == nil || len(owners) != 1 || owners[0] != "A" || b.liveUIN.Load() != 0 {
			t.Errorf("LEASE_ATOMIC_DUPLICATE_OWNER: a second nil-primary bind must recheck ownership at commit; second_error=%v owners=%v", errB, owners)
		} else {
			b.mu.Lock()
			rolledBack := b.UIN == 0 && b.boundUIN.Load() == 0 && !b.continuation && b.livePlayerID.Load() == 0 && b.liveRoomID.Load() == 0 && b.RoomID == 0 && b.CurrentGameID == 0 && b.CurrentStageGameID == 0 && b.CurrentMapID == 0
			b.mu.Unlock()
			if !rolledBack {
				t.Error("failed second bind retained owner, actor, or scene projection")
			}
		}
		qqt2AtomicLeaseAssertLobby(t, fixture, a, true)
	})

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
