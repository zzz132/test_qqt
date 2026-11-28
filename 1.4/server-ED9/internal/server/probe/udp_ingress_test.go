package probe

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func waitUDPCondition(t *testing.T, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !predicate() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for UDP processing condition")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestUDPReceiveQueueBoundsBackpressureAndCopiesInOrder(t *testing.T) {
	for _, limits := range []struct{ packets, bytes int }{{2, 100}, {10, 6}} {
		t.Run(fmt.Sprintf("packets_%d_bytes_%d", limits.packets, limits.bytes), func(t *testing.T) {
			queue := newUDPReceiveQueue(limits.packets, limits.bytes)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			buffer := []byte("one")
			for _, value := range []string{"one", "two"} {
				copy(buffer, value)
				if !queue.push(ctx, udpReceivedPacket{data: buffer, length: len(buffer)}) {
					t.Fatal("initial enqueue failed")
				}
			}
			copy(buffer, "bad") // the socket read buffer must not alias queued data
			done := make(chan bool, 1)
			go func() { done <- queue.push(ctx, udpReceivedPacket{data: []byte("tri"), length: 3}) }()
			waitUDPCondition(t, func() bool {
				queue.mu.Lock()
				defer queue.mu.Unlock()
				return queue.report.Backpressure == 1
			})
			select {
			case <-done:
				t.Fatal("full queue did not apply backpressure")
			default:
			}
			first, ok := queue.pop()
			if !ok || string(first.data) != "one" {
				t.Fatalf("first packet mutated or reordered: %q", first.data)
			}
			select {
			case accepted := <-done:
				if !accepted {
					t.Fatal("space did not release producer")
				}
			case <-time.After(time.Second):
				t.Fatal("producer stuck after dequeue")
			}
			for _, expected := range []string{"two", "tri"} {
				packet, ok := queue.pop()
				if !ok || string(packet.data) != expected {
					t.Fatalf("got %q want %q", packet.data, expected)
				}
			}
			report, ok := queue.takeReport(time.Now().Add(11 * time.Second))
			if !ok || report.ReceivedDatagrams != 3 || report.ReceivedBytes != 9 || report.Backpressure != 1 ||
				report.PeakPackets != 2 || report.PeakBytes != 6 || report.QueuePackets != 0 || report.QueueBytes != 0 {
				t.Fatalf("wrong queue accounting: %+v", report)
			}
		})
	}
}

func TestUDPReceiveQueueCancelReleasesFullProducer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	queue := newUDPReceiveQueue(1, 16)
	queue.push(ctx, udpReceivedPacket{data: []byte("first")})
	done := make(chan bool, 1)
	go func() { done <- queue.push(ctx, udpReceivedPacket{data: []byte("second")}) }()
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Backpressure == 1
	})
	cancel()
	select {
	case accepted := <-done:
		if accepted {
			t.Fatal("shutdown enqueued a new packet")
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown leaked blocked producer")
	}
}

type gatedUDPLogWriter struct {
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (writer *gatedUDPLogWriter) Write(data []byte) (int, error) {
	writer.once.Do(func() { close(writer.entered); <-writer.release })
	return len(data), nil
}

func TestUDPReceiverReadsBurstWhileHandlerLogIsBlocked(t *testing.T) {
	writer := &gatedUDPLogWriter{entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(writer.release) }) }
	server := &Server{config: Config{MaxPacketSize: 2048, LogLevel: "debug"}, logWriter: writer}
	queue := newUDPReceiveQueue(512, 1<<20)
	listener, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	_ = listener.SetReadBuffer(1 << 20)
	_ = client.SetReadBuffer(1 << 20)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.serveUDPQueued(ctx, listener, ListenerConfig{Name: "stall-test", Response: ResponseConfig{EchoAfterReceive: true}}, queue)
	}()
	t.Cleanup(func() { release(); cancel(); listener.Close(); client.Close(); <-done })
	send := func(index int) []byte {
		t.Helper()
		data := []byte(fmt.Sprintf("%04d-%s", index, bytes.Repeat([]byte{'x'}, 120)))
		if _, err := client.WriteToUDP(data, listener.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		return data
	}
	packets := [][]byte{send(0)}
	select {
	case <-writer.entered:
	case <-time.After(time.Second):
		t.Fatal("handler did not reach blocked logger")
	}
	for i := 1; i <= 256; i++ {
		packets = append(packets, send(i))
	}
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.count == 256
	})
	release()
	for index, expected := range packets {
		if got := recoveryTestRead(t, client); !bytes.Equal(got, expected) {
			t.Fatalf("packet %d lost/corrupted/reordered: %q", index, got)
		}
	}
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Processed == uint64(len(packets))
	})
	report, ok := queue.takeReport(time.Now().Add(11 * time.Second))
	if !ok || report.Processed != 257 || report.ReceivedDatagrams != 257 || report.PeakPackets < 256 || report.MaxHandlerMS <= 0 || report.MaxQueueWaitMS <= 0 {
		t.Fatalf("missing stall diagnostics: %+v", report)
	}
	t.Logf("received and echoed all %d ordered datagrams while first handler was blocked; peak buffered %d", report.Processed, report.PeakPackets)
}

func TestUDPIngressPresenceThenNativeRetransmissions(t *testing.T) {
	for _, synchronous := range []bool{false, true} {
		t.Run(fmt.Sprintf("rollback_%t", synchronous), func(t *testing.T) {
			server, actor, peer := newRoomPeerUDPTestServer(t)
			server.config.MaxPacketSize = 4096
			server.config.DisableUDPReceiveQueue = synchronous
			actor.CurrentGameID, actor.CurrentStageGameID = 77, 77
			peer.CurrentGameID, peer.CurrentStageGameID = 77, 77
			listener, actorSocket, peerSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
			_ = peerSocket.SetReadBuffer(1 << 20)
			ctx, cancel := context.WithCancel(t.Context())
			server.wg.Add(1)
			go server.serveUDP(ctx, listener, ListenerConfig{Name: "join-order"})
			t.Cleanup(func() { cancel(); listener.Close(); actorSocket.Close(); peerSocket.Close(); server.wg.Wait() })
			for i, session := range []*connectionSession{peer, actor} {
				socket := []*net.UDPConn{peerSocket, actorSocket}[i]
				presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType,
					PlayerID: session.routingPlayerID(), UIN: session.UIN}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
				data, err := presence.Encode()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := socket.WriteToUDP(data, listener.LocalAddr().(*net.UDPAddr)); err != nil {
					t.Fatal(err)
				}
				// Peer is registered first. The actor sends its first scene batch
				// immediately after Type-1, before consuming its registration reply.
				if i == 0 {
					expectLegacyUDPPresenceObserved(t, socket, listener, presence)
				}
			}
			movement, err := (game.PlayerMove{PlayerID: actor.routingPlayerID(), Entries: []game.PlayerMoveEntry{{
				PlayerID: actor.routingPlayerID(), Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100,
					CurrentPosX: 120, CurrentPosY: 180, EndPosX: 150, EndPosY: 180, WalkAndDirection: 0x10, Speed: 5},
			}, {
				// NPCs share this native movement schema, with an NPC object ID
				// inside the authenticated host's package. Do not filter them.
				PlayerID: 20001, Move: game.PlayerMoveSequence{Sequence: 4, TimeStamp: 100,
					CurrentPosX: 240, CurrentPosY: 240, EndPosX: 280, EndPosY: 240, WalkAndDirection: 0x10, Speed: 3},
			}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, AckFirstIndex: 3, AckLastIndex: 9, AckMask: 0xa5,
				Entries: []game.GameplayBatchEntry{{Index: 1, Package: game.GameplayDataPackage{PlayerID: actor.routingPlayerID(), GameID: 77,
					Time: 100, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{Time: 100,
						DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: movement}},
				}}}})
			if err != nil {
				t.Fatal(err)
			}
			var expected [][]byte
			for _, sequence := range []uint32{7, 7, 9, 8, 10} {
				packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType,
					PlayerID: actor.routingPlayerID(), UIN: actor.UIN, PacketNumber: sequence}, Multicast: &game.LegacyUDPMulticastPayload{
					Targets: []game.LegacyUDPMulticastTarget{{PlayerID: peer.routingPlayerID(), UIN: peer.UIN}}, Data: body}}
				data, err := packet.Encode()
				if err != nil {
					t.Fatal(err)
				}
				expected = append(expected, data)
				if _, err := actorSocket.WriteToUDP(data, listener.LocalAddr().(*net.UDPAddr)); err != nil {
					t.Fatal(err)
				}
			}
			for index, packet := range expected {
				got := recoveryTestRead(t, peerSocket)
				if !bytes.Equal(got, packet) {
					t.Fatalf("event/ACK/retry %d modified or reordered", index)
				}
			}
		})
	}
}

func TestUDPIngressCancelIdleListenerWithoutExternalClose(t *testing.T) {
	server := &Server{config: Config{MaxPacketSize: 4096}, logWriter: io.Discard}
	listener := listenRoomPeerUDPTest(t)
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	server.wg.Add(1)
	go func() { server.serveUDP(ctx, listener, ListenerConfig{Name: "cancel"}); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle listener did not cancel promptly")
	}
}

func TestUDPIngressServerCloseReleasesFullQueue(t *testing.T) {
	writer := &gatedUDPLogWriter{entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(writer.release) }) }
	server := &Server{config: Config{MaxPacketSize: 128, LogLevel: "debug"}, logWriter: writer}
	server.done = make(chan struct{})
	queue := newUDPReceiveQueue(1, 128)
	listener, client := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.serveUDPQueued(ctx, listener, ListenerConfig{Name: "full-shutdown"}, queue)
	}()
	t.Cleanup(func() { release(); cancel(); listener.Close(); client.Close(); <-done })
	for index := range 3 {
		if _, err := client.WriteToUDP([]byte(fmt.Sprint(index)), listener.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-writer.entered:
	case <-time.After(time.Second):
		t.Fatal("logger did not block")
	}
	waitUDPCondition(t, func() bool {
		queue.mu.Lock()
		defer queue.mu.Unlock()
		return queue.report.Backpressure != 0
	})
	close(server.done) // Server.Close, independently of the outer context
	release()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("full queue prevented server shutdown")
	}
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.report.Processed != 1 {
		t.Fatal("shutdown forwarded queued packets")
	}
}

func TestUDPIngressReportsAreBoundedAndRejectAuditKeepsTenSecondWindow(t *testing.T) {
	queue := newUDPReceiveQueue(16, 128)
	for range 12 {
		queue.push(t.Context(), udpReceivedPacket{data: []byte{1}, length: 1})
	}
	if _, ok := queue.takeReport(time.Now()); ok {
		t.Fatal("premature ingress report")
	}
	report, ok := queue.takeReport(time.Now().Add(10 * time.Second))
	if !ok || report.ReceivedDatagrams != 12 || report.QueuePackets != 12 {
		t.Fatalf("report=%+v", report)
	}
	if _, ok := queue.takeReport(time.Now().Add(11 * time.Second)); ok {
		t.Fatal("more than one report per interval")
	}
	var logs bytes.Buffer
	server := &Server{logWriter: &logs}
	sample := logEvent{Event: "datagram_rejected", Level: "warn"}
	server.recordRoomPeerUDPRejection(roomPeerUDPRejectOversizedDatagram, sample)
	server.recordRoomPeerUDPRejection(roomPeerUDPRejectOversizedDatagram, sample)
	last := time.Now()
	server.reportUDPHealth("test", &last)
	if bytes.Contains(logs.Bytes(), []byte("datagram_rejected_summary")) {
		t.Fatal("rejection sample window shrank to one second")
	}
	last = time.Now().Add(-11 * time.Second)
	server.reportUDPHealth("test", &last)
	if !bytes.Contains(logs.Bytes(), []byte("datagram_rejected_summary")) {
		t.Fatal("missing aggregate rejection report")
	}
}
