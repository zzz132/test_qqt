package probe

import (
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/contests"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// These tests exercise the real New/Start path with a temporary SQLite store
// and loopback TCP/UDP endpoints. They guard one narrow property: a startup
// that fails (bind or cancellation) must leave contests owned by another live
// instance running, while a successful startup still interrupts leftovers.

func startupGuardConfig(root string, listeners ...ListenerConfig) Config {
	return Config{
		DatabasePath:  filepath.Join(root, "players.sqlite"),
		CaptureRoot:   filepath.Join(root, "capture"),
		MaxPacketSize: 64,
		IdleTimeoutMS: 1000,
		Listeners:     listeners,
	}
}

func startupGuardSeedContest(t *testing.T, server *Server, uin uint32, id string, startedAt time.Time) contests.Result {
	t.Helper()
	if err := server.playerStore.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	tier := byte(9)
	run := contests.Result{
		ID: id, UIN: uin, Nickname: "startup guard fixture", Kind: contests.LowTier,
		MapID: 1616, Status: "running", StartedAt: startedAt,
		CombatTier: &tier, CombatHP: 1400, CombatRole: 2, RuleVersion: contests.CurrentRuleVersion,
		Metadata: []byte(`{"schema":1,"fixture":"contest-startup-guard"}`),
	}
	if _, err := server.playerStore.StartContest(t.Context(), run); err != nil {
		t.Fatalf("start contest: %v", err)
	}
	return run
}

func startupGuardStatus(t *testing.T, server *Server, id string) contests.Result {
	t.Helper()
	result, err := server.playerStore.ContestResult(t.Context(), id)
	if err != nil {
		t.Fatalf("contest result %s: %v", id, err)
	}
	return result
}

func startupGuardAttempts(t *testing.T, server *Server, uin uint32, startedAt time.Time) int {
	t.Helper()
	attempts, err := server.playerStore.ContestAttemptsForKind(t.Context(), uin, contests.LowTier, startedAt)
	if err != nil {
		t.Fatalf("contest attempts: %v", err)
	}
	return attempts
}

// startupGuardAssertServing proves the original instance still answers on its
// TCP endpoint after the competing instance fails.
func startupGuardAssertServing(t *testing.T, address string) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatalf("live instance stopped accepting: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := conn.Write([]byte{1}); err != nil {
		t.Fatalf("write to live instance: %v", err)
	}
	var got [2]byte
	if _, err := io.ReadFull(conn, got[:]); err != nil || got != [2]byte{0xaa, 0x55} {
		t.Fatalf("live instance response %x: %v", got, err)
	}
}

// startupGuardClose ensures a failed start released its resources and does not
// leave Close waiting on a serve goroutine.
func startupGuardClose(t *testing.T, server *Server) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = server.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked after failed start")
	}
}

func startupGuardAddresses(t *testing.T, server *Server) (tcpAddress, udpAddress string) {
	t.Helper()
	for _, address := range server.Addresses() {
		switch address.Network {
		case "tcp":
			tcpAddress = address.Address
		case "udp":
			udpAddress = address.Address
		}
	}
	if tcpAddress == "" || udpAddress == "" {
		t.Fatalf("expected tcp and udp endpoints, got %v", server.Addresses())
	}
	return tcpAddress, udpAddress
}

func TestFailedStartupKeepsRunningContestAndReclaimsBoundListeners(t *testing.T) {
	root := t.TempDir()
	echo := []byte{0xaa, 0x55}
	original, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "guard-tcp", Network: "tcp", Address: "127.0.0.1:0", response: echo},
		ListenerConfig{Name: "guard-udp", Network: "udp", Address: "127.0.0.1:0"}))
	if err != nil {
		t.Fatalf("New original: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = original.Close(); _ = original.Wait() })
	if err = original.Start(ctx); err != nil {
		t.Fatalf("Start original: %v", err)
	}
	tcpAddress, udpAddress := startupGuardAddresses(t, original)
	const uin uint32 = 1100998
	run := startupGuardSeedContest(t, original, uin, fmt.Sprintf("%032x", 99101), time.Now().Add(-21*time.Minute))
	attemptsBefore := startupGuardAttempts(t, original, uin, run.StartedAt)
	if attemptsBefore != 1 {
		t.Fatalf("expected one consumed start-day attempt, got %d", attemptsBefore)
	}
	startupGuardAssertServing(t, tcpAddress)

	// Constructing the competing instance alone must not interrupt anything.
	second, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "second-tcp", Network: "tcp", Address: tcpAddress}))
	if err != nil {
		t.Fatalf("New second: %v", err)
	}
	if got := startupGuardStatus(t, original, run.ID); got.Status != "running" {
		t.Fatalf("New(before Start) changed contest status to %s", got.Status)
	}
	if err = second.Start(context.Background()); err == nil {
		t.Fatal("second instance bound the port already served by the original")
	}
	if got := startupGuardStatus(t, original, run.ID); got.Status != "running" {
		t.Fatalf("failed TCP start changed contest status to %s", got.Status)
	}
	if got := startupGuardAttempts(t, original, uin, run.StartedAt); got != attemptsBefore {
		t.Fatalf("failed start changed attempt count: %d want %d", got, attemptsBefore)
	}
	startupGuardAssertServing(t, tcpAddress)
	startupGuardClose(t, second)

	// A live UDP endpoint must fail the competing bind without interrupting.
	udpSecond, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "second-udp", Network: "udp", Address: udpAddress}))
	if err != nil {
		t.Fatalf("New udp second: %v", err)
	}
	if err = udpSecond.Start(context.Background()); err == nil {
		t.Fatal("second instance bound the UDP endpoint already served by the original")
	}
	if got := startupGuardStatus(t, original, run.ID); got.Status != "running" {
		t.Fatalf("failed UDP start changed contest status to %s", got.Status)
	}
	startupGuardAssertServing(t, tcpAddress)
	startupGuardClose(t, udpSecond)

	// A later listener failing must release the listener bound earlier in the
	// same failed start.
	late, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "late-bound", Network: "tcp", Address: "127.0.0.1:0", response: echo},
		ListenerConfig{Name: "late-conflict", Network: "tcp", Address: tcpAddress}))
	if err != nil {
		t.Fatalf("New late: %v", err)
	}
	if err = late.Start(context.Background()); err == nil {
		t.Fatal("late second listener unexpectedly bound the live port")
	}
	if got := startupGuardStatus(t, original, run.ID); got.Status != "running" {
		t.Fatalf("late bind failure changed contest status to %s", got.Status)
	}
	addresses := late.Addresses()
	if len(addresses) != 1 {
		t.Fatalf("expected only the first late listener to be recorded, got %v", addresses)
	}
	reclaimed, err := net.Listen("tcp", addresses[0].Address)
	if err != nil {
		t.Fatalf("late-bound listener leaked after failed start: %v", err)
	}
	_ = reclaimed.Close()
	startupGuardAssertServing(t, tcpAddress)
	startupGuardClose(t, late)
}

func TestCanceledStartDoesNotInterruptRunningContest(t *testing.T) {
	root := t.TempDir()
	server, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "canceled", Network: "tcp", Address: "127.0.0.1:0"}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	const uin uint32 = 1100997
	run := startupGuardSeedContest(t, server, uin, fmt.Sprintf("%032x", 99102), time.Now().Add(-21*time.Minute))
	attemptsBefore := startupGuardAttempts(t, server, uin, run.StartedAt)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err = server.Start(canceled); err == nil {
		t.Fatal("canceled Start returned nil")
	}
	if got := startupGuardStatus(t, server, run.ID); got.Status != "running" {
		t.Fatalf("canceled Start changed contest status to %s", got.Status)
	}
	if got := startupGuardAttempts(t, server, uin, run.StartedAt); got != attemptsBefore {
		t.Fatalf("canceled Start changed attempt count: %d want %d", got, attemptsBefore)
	}
	startupGuardClose(t, server)
}

func TestSuccessfulStartInterruptsLegacyContestAndAllowsNextRun(t *testing.T) {
	root := t.TempDir()
	echo := []byte{0xaa, 0x55}
	server, err := New(startupGuardConfig(root,
		ListenerConfig{Name: "restart", Network: "tcp", Address: "127.0.0.1:0", response: echo}))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const uin uint32 = 1100996
	run := startupGuardSeedContest(t, server, uin, fmt.Sprintf("%032x", 99103), time.Now().Add(-21*time.Minute))
	attemptsBefore := startupGuardAttempts(t, server, uin, run.StartedAt)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = server.Close(); _ = server.Wait() })
	if err = server.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	interrupted := startupGuardStatus(t, server, run.ID)
	if interrupted.Status != "interrupted" {
		t.Fatalf("successful Start left contest status %s", interrupted.Status)
	}
	if got := startupGuardAttempts(t, server, uin, run.StartedAt); got != attemptsBefore {
		t.Fatalf("successful Start changed attempt count: %d want %d", got, attemptsBefore)
	}
	startupGuardAssertServing(t, server.Addresses()[0].Address)

	tier := byte(9)
	next := contests.Result{
		ID: fmt.Sprintf("%032x", 99104), UIN: uin, Nickname: "startup guard fixture", Kind: contests.LowTier,
		MapID: 1616, Status: "running", StartedAt: time.Now(),
		CombatTier: &tier, CombatHP: 1400, CombatRole: 2, RuleVersion: contests.CurrentRuleVersion,
		Metadata: []byte(`{"schema":1,"fixture":"contest-startup-guard-next"}`),
	}
	if _, err = server.playerStore.StartContest(t.Context(), next); err != nil {
		t.Fatalf("new contest after successful startup: %v", err)
	}
	if got := startupGuardStatus(t, server, next.ID); got.Status != "running" {
		t.Fatalf("new contest status %s", got.Status)
	}
	finished, err := server.playerStore.FinishContest(t.Context(), next.ID,
		persistence.ContestFinish{Status: "cleared", ElapsedMS: 1500}, next.StartedAt.Add(1500*time.Millisecond))
	if err != nil || finished.Status != "cleared" || finished.ElapsedMS != 1500 {
		t.Fatalf("new contest could not finish after recovery: %+v %v", finished, err)
	}
}

func TestContestStartupCleanupFailureClosesUnservedListeners(t *testing.T) {
	config := startupGuardConfig(t.TempDir(), ListenerConfig{Name: "cleanup-failure", Network: "tcp", Address: "127.0.0.1:0"})
	server, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	run := startupGuardSeedContest(t, server, 1100995, fmt.Sprintf("%032x", 99105), time.Now().Add(-21*time.Minute))
	if err = server.playerStore.Close(); err != nil {
		t.Fatal(err)
	}
	if err = server.Start(context.Background()); err == nil || !strings.Contains(err.Error(), "interrupt contests") {
		t.Fatalf("closed-store cleanup did not fail startup at the recovery boundary: %v", err)
	}
	addresses := server.Addresses()
	if len(addresses) != 1 {
		t.Fatalf("expected a bound but unserved listener, got %v", addresses)
	}
	reclaimed, err := net.Listen("tcp", addresses[0].Address)
	if err != nil {
		t.Fatalf("listener was not reclaimed after cleanup error: %v", err)
	}
	_ = reclaimed.Close()
	store, err := persistence.OpenPlayerStore(config.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	result, err := store.ContestResult(t.Context(), run.ID)
	if err != nil || result.Status != "running" {
		t.Fatalf("failed cleanup changed durable status: %+v %v", result, err)
	}
	startupGuardClose(t, server)
	done := make(chan struct{})
	go func() { _ = server.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait blocked on a listener that was never served")
	}
}
