package probe

import (
	"bytes"
	"io"
	"net"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

// These cases use the real TCP dispatcher and the existing synthetic waiting
// room fixture's loopback UDP recipient. No sample executable or live game is
// used. The original TCP read/departure loop is intentionally paused: liveUIN
// must remain non-zero, as it does while production departure is queued.
func qqt4CrashGuardAFastFixture(t *testing.T) (*qqt4WaitingFixture, []byte, *qqt4WaitingFixture) {
	t.Helper()
	f := qqt4NewWaitingFixture(t)
	t.Cleanup(func() {
		f.server.roomReadyTimeouts.close()
		f.server.roomActors.close()
	})
	valid := game.RoomFastEvent{Time: 1000, DataID: game.RoomPlayerPutBombEvent, Sequence: 5, Data: make([]byte, 9)}
	packet := qqt4TCPWaitingPacket(t, f, valid)
	if !game.LooksLikeRoomFastPacket(packet) {
		t.Fatal("fixture does not enter the real TCP room-fast branch")
	}
	if _, err := game.InspectRoomFastPacket(packet); err != nil {
		t.Fatal(err)
	}
	payload, err := valid.MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	if !qqt4CrashGuardADispatchFast(f.server, f.sender, packet) {
		t.Fatal("normal warm-up frame was rejected")
	}
	f.read(t, payload, true)
	// The recovery assertion must not require delivery to the revoked sender.
	// Add an independent live member before either test snapshots room state.
	healthy := qqt4CrashGuardAAddHealthyRecipient(t, f)
	return f, packet, healthy
}

func qqt4CrashGuardAAddHealthyRecipient(t *testing.T, f *qqt4WaitingFixture) *qqt4WaitingFixture {
	t.Helper()
	connection, client := net.Pipe()
	t.Cleanup(func() { connection.Close(); client.Close() })
	recipient := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { recipient.Close() })
	go io.Copy(io.Discard, client)
	profile := game.DefaultPlayerProfile()
	profile.PlayerID, profile.GameInfo.RoleID = 3, 9
	member := &connectionSession{UIN: 1_000_003, Profile: profile, connection: connection, remoteAddress: "127.0.0.1:41003"}
	if err := f.server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.worldState().JoinRoom(member.UIN, member.Profile, 7, member.Profile.GameInfo.RoleID, 3); err != nil {
		t.Fatal(err)
	}
	member.setRoomID(7)
	member.worldUIN = member.UIN
	member.setUIN(member.UIN)
	f.server.liveMu.Lock()
	f.server.liveSessions[connection] = member
	f.server.liveMu.Unlock()
	presence := game.LegacyUDPControlPacket{
		Header:   game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: member.UIN, PlayerID: member.routingPlayerID()},
		Presence: &game.LegacyUDPEndpoint{Port: uint16(recipient.LocalAddr().(*net.UDPAddr).Port)},
	}
	wire, err := presence.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !f.server.handleLegacyUDPControl(f.listener, "waiting-test", "healthy-recipient-presence", f.listener.LocalAddr().String(), recipient.LocalAddr().(*net.UDPAddr), wire) {
		t.Fatal("healthy recipient presence was not handled")
	}
	expectLegacyUDPPresenceObserved(t, recipient, f.listener, presence)
	return &qqt4WaitingFixture{server: f.server, sender: f.peer, peer: member, listener: f.listener, source: f.target, target: recipient}
}

func qqt4CrashGuardADispatchFast(server *Server, session *connectionSession, packet []byte) bool {
	return server.handleTCPMessage(session.connection, ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true}},
		session, "qqt4-crashguard-a-fast", "local", session.remoteAddress, packet)
}

func qqt4CrashGuardASequenceHigh(server *Server, uin uint32) uint32 {
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	if sequence := server.roomPeerUDPSequences[uin]; sequence != nil {
		return sequence.OutputHighWater
	}
	return 0
}

func qqt4CrashGuardAWait(t *testing.T, description string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if !time.Now().Before(deadline) {
			t.Fatalf("fixture did not reach %s within two seconds", description)
		}
		time.Sleep(time.Millisecond)
	}
}

func qqt4CrashGuardAWaitResult(t *testing.T, result <-chan bool) bool {
	t.Helper()
	select {
	case keep := <-result:
		return keep
	case <-time.After(2 * time.Second):
		t.Fatal("TCP room-fast dispatcher did not complete")
		return false
	}
}

func qqt4CrashGuardAUDPQuiet(t *testing.T, recipient *net.UDPConn) {
	t.Helper()
	if err := recipient.SetReadDeadline(time.Now().Add(80 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	defer recipient.SetReadDeadline(time.Time{})
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	_, _, err := recipient.ReadFromUDP(buffer)
	if err == nil {
		t.Fatal("revoked TCP producer reached the real UDP recipient")
	}
	if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatalf("recipient failed for a reason other than the bounded quiet interval: %v", err)
	}
}

func qqt4CrashGuardARevoke(server *Server, session *connectionSession, reason string) {
	if reason == "transport_close" {
		server.stopTCP(session.connection)
		return
	}
	// This is the first production takeover action, before it closes the old
	// socket or waits for its room departure. No durable account ban is made.
	session.moderationKicked.Store(true)
}

func qqt4CrashGuardAHealthyPeerStillWorks(t *testing.T, healthy *qqt4WaitingFixture) {
	t.Helper()
	if healthy.sender == healthy.peer || healthy.sender.moderationKicked.Load() || healthy.sender.transportClosed.Load() ||
		healthy.peer.moderationKicked.Load() || healthy.peer.transportClosed.Load() ||
		healthy.sender.liveUIN.Load() != healthy.sender.UIN || healthy.peer.liveUIN.Load() != healthy.peer.UIN {
		t.Fatal("recovery assertion requires two distinct active TCP members")
	}
	body := make([]byte, 9)
	body[0] = 1 // the healthy peer owns room seat 2, wire seat 1
	event := game.RoomFastEvent{Time: 1001, DataID: game.RoomPlayerPutBombEvent, Sequence: 6, Data: body}
	packet := qqt4TCPWaitingPacket(t, healthy, event)
	before := qqt4CrashGuardASequenceHigh(healthy.server, healthy.sender.UIN)
	if !qqt4CrashGuardADispatchFast(healthy.server, healthy.sender, packet) {
		t.Fatal("healthy room member was blocked after the other producer was revoked")
	}
	payload, err := event.MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	healthy.read(t, payload, true)
	if high := qqt4CrashGuardASequenceHigh(healthy.server, healthy.sender.UIN); high != before+1 {
		t.Fatalf("healthy sender sequence = %d, want %d", high, before+1)
	}
}

func TestQQT4CrashGuardAFastQueuedRevocationRejectsBeforeRelay(t *testing.T) {
	for _, reason := range []string{"transport_close", "takeover_revoke"} {
		t.Run(reason, func(t *testing.T) {
			f, packet, healthy := qqt4CrashGuardAFastFixture(t)
			room, _ := f.server.worldState().Room(7)
			before := room.Snapshot()
			high := qqt4CrashGuardASequenceHigh(f.server, f.sender.UIN)
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			defer unblock()
			gateDone := make(chan error, 1)
			go func() {
				gateDone <- runRoomActor(f.server, 7, "qqt4-crashguard-a-admission-gate", func() error {
					close(entered)
					<-release
					return nil
				})
			}()
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("room actor admission gate did not start")
			}
			result := make(chan bool, 1)
			go func() { result <- qqt4CrashGuardADispatchFast(f.server, f.sender, packet) }()
			// The gate owns the consumer. Observe actual mailbox admission before
			// revocation; a scheduling sleep alone would not establish this order.
			shard := &f.server.roomActors.shards[7%roomActorShardCount]
			qqt4CrashGuardAWait(t, "TCP frame queued behind the actor gate", func() bool { return len(shard.commands) != 0 })
			qqt4CrashGuardARevoke(f.server, f.sender, reason)
			if f.sender.liveUIN.Load() != f.sender.UIN || f.sender.liveUIN.Load() == 0 {
				t.Fatal("fixture erased the stale live identity instead of testing revocation")
			}
			unblock()
			if qqt4CrashGuardAWaitResult(t, result) {
				t.Error("revoked producer was kept active by TCP room-fast dispatch")
			}
			select {
			case err := <-gateDone:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("room actor gate did not drain")
			}
			qqt4CrashGuardAUDPQuiet(t, f.target)
			if got := qqt4CrashGuardASequenceHigh(f.server, f.sender.UIN); got != high {
				t.Fatalf("revoked frame consumed output sequence: got %d want %d", got, high)
			}
			if !reflect.DeepEqual(room.Snapshot(), before) {
				t.Fatal("revoked producer changed room membership, phase or owner")
			}
			qqt4CrashGuardAHealthyPeerStillWorks(t, healthy)
		})
	}
}

func TestQQT4CrashGuardAFastRevocationWhileWaitingForSendLock(t *testing.T) {
	for _, reason := range []string{"transport_close", "takeover_revoke"} {
		t.Run(reason, func(t *testing.T) {
			f, packet, healthy := qqt4CrashGuardAFastFixture(t)
			room, _ := f.server.worldState().Room(7)
			before := room.Snapshot()
			high := qqt4CrashGuardASequenceHigh(f.server, f.sender.UIN)
			mutex := f.server.roomPeerUDPSenderMutex(f.sender.UIN)
			mutex.Lock()
			var unlockOnce sync.Once
			unlock := func() { unlockOnce.Do(mutex.Unlock) }
			defer unlock()
			result := make(chan bool, 1)
			go func() { result <- qqt4CrashGuardADispatchFast(f.server, f.sender, packet) }()
			// The held production mutex prevents progress beyond this function.
			// Observing the blocked production frame establishes that the entry
			// guard already passed. No timing guess or test-only bypass is used.
			trace := make([]byte, 1<<20)
			qqt4CrashGuardAWait(t, "production sendRoomFastUDPPayloads waiting for its mutex", func() bool {
				n := runtime.Stack(trace, true)
				return bytes.Contains(trace[:n], []byte("(*Server).sendRoomFastUDPPayloads("))
			})
			qqt4CrashGuardARevoke(f.server, f.sender, reason)
			unlock()
			// The ordinary send-error path may finish this admitted command; the
			// next read/entry observes revocation. No output may be committed here.
			qqt4CrashGuardAWaitResult(t, result)
			qqt4CrashGuardAUDPQuiet(t, f.target)
			if got := qqt4CrashGuardASequenceHigh(f.server, f.sender.UIN); got != high {
				t.Fatalf("revocation during lock wait consumed output sequence: got %d want %d", got, high)
			}
			if !reflect.DeepEqual(room.Snapshot(), before) {
				t.Fatal("revocation during send wait changed room state")
			}
			qqt4CrashGuardAHealthyPeerStillWorks(t, healthy)
		})
	}
}
