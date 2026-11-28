package probe

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/activities"
	"qqtang/internal/protocol/game"
)

func incidentShopLockFixture(t *testing.T, sameAccount bool) (*Server, *connectionSession, *connectionSession) {
	t.Helper()
	pc, pp := net.Pipe()
	ac, ap := net.Pipe()
	t.Cleanup(func() { pc.Close(); pp.Close(); ac.Close(); ap.Close() })
	p := &connectionSession{UIN: 1000001, connection: pc, connectionID: "incident-primary", remoteAddress: "127.0.0.1:41000", Profile: game.DefaultPlayerProfile()}
	p.liveUIN.Store(p.UIN)
	p.boundUIN.Store(p.UIN)
	a := &connectionSession{connection: ac, connectionID: "incident-shop", remoteAddress: "127.0.0.1:41001"}
	if !sameAccount {
		a.UIN = 1000002
		a.boundUIN.Store(a.UIN)
		a.auxiliary = true
	}
	s := &Server{liveSessions: map[net.Conn]*connectionSession{pc: p, ac: a}, logWriter: io.Discard}
	return s, p, a
}

func TestIncidentDepartureDoesNotWaitForOtherAccountsShopMutex(t *testing.T) {
	s, p, a := incidentShopLockFixture(t, false)
	a.mu.Lock()
	done := make(chan bool, 1)
	go func() { done <- s.promoteSessionContinuation(p, p.connectionID) }()
	blocked := false
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		blocked = true
	}
	a.mu.Unlock()
	if blocked {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("fixture failed to drain")
		}
		t.Error("departure of account 1000001 blocked on unrelated account 1000002's auxiliary shop mutex")
	}
}

func TestIncidentShopBindAndPrimaryDepartureHaveNoLockCycle(t *testing.T) {
	s, p, a := incidentShopLockFixture(t, true)
	p.mu.Lock()
	a.mu.Lock()
	bound := make(chan error, 1)
	go func() { err := s.bindAuxiliaryShopConnection(a, p.UIN); a.mu.Unlock(); bound <- err }()
	deadline := time.Now().Add(time.Second)
	for a.boundUIN.Load() != p.UIN && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if a.boundUIN.Load() != p.UIN {
		p.mu.Unlock()
		t.Fatal("fixture failed to enter ordinary shop binding")
	}
	promoted := make(chan bool, 1)
	go func() { promoted <- s.promoteSessionContinuation(p, p.connectionID) }()
	blocked := false
	select {
	case <-promoted:
	case <-time.After(200 * time.Millisecond):
		blocked = true
	}
	p.mu.Unlock()
	select {
	case err := <-bound:
		if err != nil {
			t.Fatalf("fixture binding error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("fixture binding failed to drain")
	}
	if blocked {
		select {
		case <-promoted:
		case <-time.After(time.Second):
			t.Fatal("fixture departure failed to drain")
		}
		t.Error("lock cycle: shop dispatcher holds shop.mu and waits primary.mu; primary departure holds primary.mu and waits shop.mu")
	}
}

func TestIncidentDepartureDoesNotWaitForOtherAccountsContinuation(t *testing.T) {
	s, p, a := incidentShopLockFixture(t, false)
	a.auxiliary = false
	a.continuation = true
	a.continuationUIN.Store(a.UIN)
	a.mu.Lock()
	done := make(chan bool, 1)
	go func() { done <- s.promoteSessionContinuation(p, p.connectionID) }()
	select {
	case promoted := <-done:
		a.mu.Unlock()
		if promoted {
			t.Fatal("promoted another account")
		}
	case <-time.After(time.Second):
		a.mu.Unlock()
		<-done
		t.Fatal("departure waited for another account's lobby continuation")
	}
}

func TestIncidentLobbyShopRequestPreservesOwnerAndContinuation(t *testing.T) {
	for _, owner := range []bool{false, true} {
		t.Run(strconv.FormatBool(owner), func(t *testing.T) {
			s, p, a := incidentShopLockFixture(t, true)
			if err := s.bindSessionContinuation(a, p.UIN); err != nil {
				t.Fatal(err)
			}
			target := a
			if owner {
				target = p
			}
			p.mu.Lock()
			done := make(chan error, 1)
			go func() {
				if !owner {
					a.mu.Lock()
					defer a.mu.Unlock()
				}
				done <- s.bindAuxiliaryShopConnection(target, p.UIN)
			}()
			select {
			case err := <-done:
				p.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				p.mu.Unlock()
				<-done
				t.Fatal("shop request reentered the lobby owner's mutex")
			}
			if target.auxiliary {
				t.Fatal("lobby socket converted to auxiliary")
			}
			if err := s.bindAuxiliaryShopConnection(target, p.UIN+1); err == nil {
				t.Fatal("cross-account rebind accepted")
			}
			if !s.promoteSessionContinuation(p, p.connectionID) {
				t.Fatal("legitimate continuation no longer promotes")
			}
			if a.continuationUIN.Load() != 0 || a.liveUIN.Load() != p.UIN {
				t.Fatal("stale continuation identity after promotion")
			}
		})
	}
}

func TestIncidentShopTenDrawCommitAndReplayWithoutDeparture(t *testing.T) {
	s, p, peer := committedCurrencyFixture(t)
	peer.SetReadDeadline(time.Time{})
	go func() { io.Copy(io.Discard, peer) }()
	p.remoteAddress = "127.0.0.1:41000"
	players, err := s.players()
	if err != nil {
		t.Fatal(err)
	}
	profile, err := players.UpdateProfile(t.Context(), p.UIN, func(v *game.PlayerProfile) error { v.GameInfo.Money = 1000000; return nil })
	if err != nil {
		t.Fatal(err)
	}
	p.replaceProfile(profile)
	cfg, err := players.GetActivityConfig(t.Context(), activities.LuckyStarID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cfg.StartsAt = now.Add(-time.Hour)
	cfg.EarnEndsAt = now.Add(time.Hour)
	cfg.ClaimEndsAt = cfg.EarnEndsAt
	cfg.CleanupAt = cfg.ClaimEndsAt
	cfg, err = players.SaveActivityConfig(t.Context(), cfg, "incident-local-control")
	if err != nil {
		t.Fatal(err)
	}
	ac, ap := net.Pipe()
	t.Cleanup(func() { ac.Close(); ap.Close() })
	go func() { io.Copy(io.Discard, ap) }()
	a := &connectionSession{}
	if !s.registerLiveSession(a, ac, "incident-native-shop", "127.0.0.1:18000", "127.0.0.1:41001") {
		t.Fatal("shop fixture registration failed")
	}
	a.notePacket(p.packetTemplate())
	a.mu.Lock()
	err = s.bindAuxiliaryShopConnection(a, p.UIN)
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if !a.auxiliary || a.liveUIN.Load() != 0 {
		t.Fatal("fixture did not bind a genuine auxiliary shop socket")
	}
	args := []string{"activities", strings.Repeat("b", 32), "act", cfg.ID, "draw", "10", strconv.FormatUint(cfg.Revision, 10), "ui2"}
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 2; i++ {
			a.mu.Lock()
			result := s.handleActivitiesCommand(a, a.packetTemplate(), args)
			a.mu.Unlock()
			if result.postResponse == nil {
				done <- io.ErrUnexpectedEOF
				return
			}
			result.postResponse()
			s.refreshActivityInventory(p.UIN, activityConfigItems(cfg))
			if _, e := players.Load(context.Background(), p.UIN); e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("shop ten-draw or replay retained a lock")
	}
	receipts, err := players.ListActivityTransactions(t.Context(), p.UIN, cfg.ID, 100)
	if err != nil || len(receipts) != 1 {
		t.Fatalf("receipts=%d err=%v", len(receipts), err)
	}
	if len(receipts[0].Result.Draws) != 10 {
		t.Fatalf("ten-draw committed %d awards", len(receipts[0].Result.Draws))
	}
	t.Log("real auxiliary shop connection: ten awards committed; replay kept one receipt; inventory refresh and account reload completed")
}
