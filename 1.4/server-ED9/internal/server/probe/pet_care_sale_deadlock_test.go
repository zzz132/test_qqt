package probe

import (
	"context"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// A sale keeps its account projection locked until its notifications are queued.
// Pet care must not retain the global connection-table lock while waiting for
// that account: notifications and every newly accepted login need that table.
func TestPetCareAccountContentionDoesNotBlockLoginOrSaleNotification(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "players.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const uin = 1000777
	if err := store.Save(ctx, uin, game.DefaultPlayerProfile()); err != nil {
		t.Fatal(err)
	}
	server := &Server{playerStore: store, logWriter: io.Discard}
	players, err := server.players()
	if err != nil {
		t.Fatal(err)
	}
	connection, peer := net.Pipe()
	defer peer.Close()
	defer connection.Close()
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	session := &connectionSession{}
	session.setUIN(uin)
	session.notePacket([]byte{1})
	if !server.registerLiveSession(session, connection, "sale", "local", "local") {
		t.Fatal("initial connection registration failed")
	}
	defer func() {
		server.stopTCP(connection)
		server.wg.Wait()
	}()
	projectionEntered := make(chan struct{})
	publish := make(chan struct{})
	cancelPublish := make(chan struct{})
	saleDone := make(chan error, 1)
	go func() {
		saleDone <- players.WithPetCardSaleProjection(ctx, uin, 1, func(game.PlayerProfile, game.ItemInfo) {
			close(projectionEntered)
			select {
			case <-publish:
				server.sendUINNotification(uin, "sale-regression", func([]byte) ([]byte, error) {
					return []byte{1}, nil
				})
			case <-cancelPublish:
			}
		})
	}()
	<-projectionEntered
	careDone := make(chan struct{})
	go func() { server.tickPetCare(); close(careDone) }()
	// Observe the actual account-lock wait, rather than hoping a sleep overlaps
	// the timer with the sale callback. This also reproduces the production stack.
	deadline := time.Now().Add(2 * time.Second)
	for {
		buffer := make([]byte, 1<<20)
		stack := string(buffer[:runtime.Stack(buffer, true)])
		waiting := false
		for _, goroutine := range strings.Split(stack, "\n\ngoroutine ") {
			if strings.Contains(goroutine, "application.(*PlayerService).TickPetCare") &&
				strings.Contains(goroutine, "probe.(*Server).tickPetCare") &&
				strings.Contains(goroutine, "lockPlayer") {
				waiting = true
				break
			}
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			close(cancelPublish)
			<-saleDone
			<-careDone
			t.Fatal("pet-care worker did not reach the contended account")
		}
		runtime.Gosched()
	}
	newConnection, newPeer := net.Pipe()
	defer newConnection.Close()
	defer newPeer.Close()
	registered := make(chan bool, 1)
	go func() {
		registered <- server.registerLiveSession(&connectionSession{}, newConnection, "new-login", "local", "local")
	}()
	select {
	case ok := <-registered:
		if !ok {
			close(cancelPublish)
			<-saleDone
			<-careDone
			t.Fatal("new login was rejected")
		}
	case <-time.After(500 * time.Millisecond):
		// Let the baseline unwind without retaining a deadlock in the test runner.
		close(cancelPublish)
		<-saleDone
		<-careDone
		<-registered
		t.Fatal("pet care blocked a new login behind the sale's account lock")
	}
	close(publish)
	select {
	case err := <-saleDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sale notification could not finish")
	}
	select {
	case <-careDone:
	case <-time.After(2 * time.Second):
		t.Fatal("pet care did not resume after the sale projection")
	}
}
