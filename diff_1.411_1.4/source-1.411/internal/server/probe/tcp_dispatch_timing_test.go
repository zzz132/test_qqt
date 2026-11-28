package probe

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func dispatchTimingFromOutput(t *testing.T, output []byte) *tcpDispatchTimingReport {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(output))
	for {
		var event logEvent
		if err := decoder.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if event.TCPDispatchTiming != nil {
			return event.TCPDispatchTiming
		}
	}
	t.Fatal("TCP dispatch timing was not recorded")
	return nil
}

func TestTCPDispatchTimingFirstResultNeedsNoSecondDecode(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	session := &connectionSession{}
	sample := tcpDispatchTimingSample{readCompleted: time.Now(), started: time.Now()}
	sample.noteResult("qqt_player_list_3")
	sample.finish(server, session, "synthetic", nil)
	if got := dispatchTimingFromOutput(t, output.Bytes()); got.Operation != "player_list" {
		t.Fatalf("operation = %s", got.Operation)
	}
	output.Reset()
	sample.finish(server, session, "synthetic", nil)
	if output.Len() != 0 {
		t.Fatal("a repeated fast result produced another record")
	}
	// An auxiliary socket never needs to collect the three lobby first bits.
	unknown := tcpDispatchTimingSample{readCompleted: time.Now(), started: time.Now()}
	unknown.finish(server, &connectionSession{}, "auxiliary", nil)
	if output.Len() != 0 {
		t.Fatal("a fast unrelated result produced a record")
	}
}

func TestTCPDispatchTimingSeparatesSessionWaitFromHandler(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	server.config.MaxPacketSize = 4096
	session := &connectionSession{done: make(chan struct{})}
	packet := testLocalRoutedPacketWithPayload(t, 0x7FFE, 2, 0xFFFF, 1, 1, nil)
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	// The aged application Read timestamp models an earlier coalesced frame.
	readAt := time.Now().Add(-350 * time.Millisecond)
	session.mu.Lock()
	started := make(chan struct{})
	done := make(chan bool, 1)
	go func() {
		close(started)
		done <- server.handleTCPMessageReceived(serverSide, ListenerConfig{}, session, "synthetic", "local", "remote", packet, readAt)
	}()
	<-started
	time.Sleep(30 * time.Millisecond)
	session.mu.Unlock()
	select {
	case keep := <-done:
		if !keep {
			t.Fatal("diagnostics changed unhandled packet behavior")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher did not finish after releasing the session mutex")
	}
	got := dispatchTimingFromOutput(t, output.Bytes())
	if got.ReadToHandleMS < 350 || got.SessionWaitMS < 20 || got.HandlerMS >= got.SessionWaitMS || got.SessionHeldMS < got.HandlerMS {
		t.Fatalf("session wait was attributed to the handler: %+v", got)
	}
}

func TestTCPDispatchTimingSeparatesActorWaitFromSessionWait(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	t.Cleanup(server.roomActors.close)
	server.config.MaxPacketSize = 4096
	session := &connectionSession{done: make(chan struct{})}
	session.liveRoomID.Store(7)
	packet := testLocalRoutedPacketWithPayload(t, game.PlayerListCommand, 2, 0xFFFF, 1, 1, nil)
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	started, release := make(chan struct{}), make(chan struct{})
	blockerDone := make(chan error, 1)
	go func() {
		blockerDone <- runRoomActor(server, 7, "synthetic-blocker", func() error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started
	done := make(chan bool, 1)
	go func() {
		done <- server.handleTCPMessageReceived(serverSide, ListenerConfig{}, session, "synthetic", "local", "remote", packet, time.Now().Add(-350*time.Millisecond))
	}()
	shard := &server.roomActors.shards[7%roomActorShardCount]
	deadline := time.Now().Add(time.Second)
	for len(shard.commands) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(shard.commands) == 0 {
		close(release)
		t.Fatal("TCP command did not reach the actor queue")
	}
	if !session.mu.TryLock() {
		close(release)
		t.Fatal("dispatcher acquired the session mutex while waiting for the actor")
	}
	session.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	close(release)
	if err := <-blockerDone; err != nil {
		t.Fatal(err)
	}
	select {
	case keep := <-done:
		if !keep {
			t.Fatal("diagnostics changed unhandled packet behavior")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatcher did not finish after releasing the actor")
	}
	got := dispatchTimingFromOutput(t, output.Bytes())
	if got.ExecutorQueueAndSetupMS < 20 || got.SessionWaitMS >= got.ExecutorQueueAndSetupMS || got.HandlerMS >= got.ExecutorQueueAndSetupMS {
		t.Fatalf("actor wait was attributed to the session or handler: %+v", got)
	}
}

func TestTCPDispatchTimingIdentifiesSlowRoomFastOnly(t *testing.T) {
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	t.Cleanup(server.roomActors.close)
	var output bytes.Buffer
	server.logWriter = &output
	packet := roundtripRoomFastFrame(t, owner.UIN, peer.Profile.PlayerID, 1, false, 0, 100, 100)
	dispatch := func(readAt time.Time) {
		if !server.handleTCPMessageReceived(owner.connection, ListenerConfig{}, owner, "timed", "", "", packet, readAt) {
			t.Fatal("unexpected disconnect")
		}
	}
	dispatch(time.Now())
	if bytes.Contains(output.Bytes(), []byte("tcp_dispatch_timing")) {
		t.Fatal("fast room input generated a timing record")
	}
	dispatch(time.Now().Add(-time.Second))
	decoder := json.NewDecoder(&output)
	for {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatalf("missing slow room input timing: %v", err)
		}
		if timing := event.TCPDispatchTiming; timing != nil {
			if timing.Operation != "room_fast" || event.RoomID != "7" || event.MessageID != "0x0065" || timing.ReadToHandleMS < 1000 {
				t.Fatalf("wrong room input timing: %+v %+v", event, timing)
			}
			return
		}
	}
}
