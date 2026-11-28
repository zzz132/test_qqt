package probe

// Ordinary transport regression only. These tests use the existing synthetic
// room/login fixtures, real loopback UDP sockets and the actual Type-1/QUR/relay
// boundaries. They do not run native gameplay, a scene, login, or player storage.

import (
	"bytes"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

type webNetworkPresenceArrival struct {
	listener *net.UDPConn
	remote   *net.UDPAddr
	packet   game.LegacyUDPControlPacket
	raw      []byte
}

func webNetworkPresenceBytes(t *testing.T, player *connectionSession, source *net.UDPConn, number uint32) []byte {
	t.Helper()
	raw, err := (game.LegacyUDPControlPacket{
		Header:   game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: player.UIN, PlayerID: player.routingPlayerID(), PacketNumber: number},
		Presence: &game.LegacyUDPEndpoint{Port: uint16(source.LocalAddr().(*net.UDPAddr).Port)},
	}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Receipt and processing are deliberately separable so one real datagram can
// remain delayed while a second listener completes its authenticated exchange.
func webNetworkCapturePresence(t *testing.T, listener, source *net.UDPConn, raw []byte) webNetworkPresenceArrival {
	t.Helper()
	if _, err := source.WriteToUDP(raw, listener.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, remote, err := listener.ReadFromUDP(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buffer[:n], raw) {
		t.Fatal("loopback ingress changed Type-1 bytes")
	}
	packet, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
	if err != nil {
		t.Fatal(err)
	}
	if packet.Header.Type != game.LegacyUDPPresenceType {
		t.Fatal("unexpected presence fixture type")
	}
	return webNetworkPresenceArrival{listener, remote, packet, append([]byte(nil), buffer[:n]...)}
}

func webNetworkProcessPresence(server *Server, arrival webNetworkPresenceArrival, label string) {
	server.handleLegacyUDPPresence(arrival.listener, "web-network", label, arrival.listener.LocalAddr().String(), arrival.remote, arrival.packet, arrival.raw)
}

func webNetworkExpectPresence(t *testing.T, source, listener *net.UDPConn) {
	t.Helper()
	if err := source.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, from, err := source.ReadFromUDP(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if from.String() != listener.LocalAddr().String() {
		t.Errorf("presence source=%s want listener=%s", from, listener.LocalAddr())
	}
	packet, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
	if err != nil || packet.Presence == nil {
		t.Fatalf("invalid native Type-1 response: %v", err)
	}
	observed, err := observedLegacyUDPEndpoint(source.LocalAddr().(*net.UDPAddr))
	if err != nil || *packet.Presence != observed {
		t.Fatalf("incorrect observed native endpoint: %+v want %+v err=%v", packet.Presence, observed, err)
	}
}

func webNetworkExpectSilence(t *testing.T, socket *net.UDPConn, label string) {
	t.Helper()
	if err := socket.SetReadDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	n, from, err := socket.ReadFromUDP(make([]byte, 2048))
	if err == nil {
		t.Errorf("%s unexpectedly received %d bytes from %s", label, n, from)
		return
	}
	if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatal(err)
	}
}

func webNetworkSnapshotPresence(server *Server) map[uint32]roomPeerUDPEndpoint {
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	result := make(map[uint32]roomPeerUDPEndpoint, len(server.roomPeerUDPPresence))
	for uin, p := range server.roomPeerUDPPresence {
		p.Address = cloneUDPAddr(p.Address)
		result[uin] = p
	}
	return result
}

func webNetworkCheckOtherBindings(t *testing.T, server *Server, before map[uint32]roomPeerUDPEndpoint, changed uint32) {
	t.Helper()
	after := webNetworkSnapshotPresence(server)
	for uin, p := range before {
		if uin != changed && !reflect.DeepEqual(p, after[uin]) {
			t.Errorf("secondary migration changed healthy UIN %d binding", uin)
		}
	}
}

// The opaque bytes are a transport sentinel, not a fabricated gameplay event.
// Route compaction must leave this entire payload, outer sequence and all
// repeated/reordered datagrams untouched; native ACK interpretation is separate.
func webNetworkRelayPacket(t *testing.T, players []*connectionSession, sender int, number uint32) []byte {
	t.Helper()
	p := game.LegacyUDPControlPacket{
		Header:    game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: players[sender].UIN, PlayerID: players[sender].routingPlayerID(), PacketNumber: number},
		Multicast: &game.LegacyUDPMulticastPayload{Data: []byte{0x01, 0x4d, 0x12, 0x34, 0x13, 0x57, 0xa5, 0x00, 0x01, 0x00, 0x05, 0x99, 0x00, 0xff, 0x80, 0x01}},
	}
	for i, other := range players {
		if i != sender {
			p.Multicast.Targets = append(p.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: other.routingPlayerID(), UIN: other.UIN})
		}
	}
	raw, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func webNetworkRelayAndRead(t *testing.T, server *Server, players []*connectionSession, sockets, listeners []*net.UDPConn, sender int, sequence uint32, closedRecipient int) {
	t.Helper()
	raw := webNetworkRelayPacket(t, players, sender, sequence)
	// Actual sender->listener receipt precedes the original target resolver and
	// sender-independent recipient socket writes. No production ingress loop runs.
	ingress := listeners[sender]
	if _, err := sockets[sender].WriteToUDP(raw, ingress.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	if err := ingress.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	received := make([]byte, 2048)
	n, remote, err := ingress.ReadFromUDP(received)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, received[:n]) {
		t.Fatal("loopback ingress changed multicast bytes")
	}
	packet, err := game.DecodeLegacyUDPControlPacket(received[:n])
	if err != nil {
		t.Fatal(err)
	}
	room, owner, targets, virtual, err := server.resolveLegacyUDPMulticastTargets(packet, remote)
	if err != nil || owner != players[sender] || len(targets) != len(players)-1 || virtual != 0 {
		t.Fatalf("target resolution: owner=%p targets=%d virtual=%d err=%v", owner, len(targets), virtual, err)
	}
	delivered := server.relayLegacyUDPMulticastPayload(ingress, "web-network-relay", ingress.LocalAddr().String(), owner.UIN, room, received[:n], targets, "current")
	want := len(players) - 1
	if closedRecipient >= 0 && closedRecipient != sender {
		want--
	}
	if len(delivered) != want {
		t.Errorf("successful UDP writes=%d want=%d", len(delivered), want)
	}
	for i, socket := range sockets {
		if i == sender {
			continue
		}
		if i == closedRecipient {
			if _, present := delivered[players[i].routingPlayerID()]; present {
				t.Error("closed recipient falsely counted as delivery")
			}
			webNetworkExpectSilence(t, socket, "closed recipient listener")
			continue
		}
		if err := socket.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		wire := make([]byte, 2048)
		n, source, err := socket.ReadFromUDP(wire)
		if err != nil {
			t.Fatal(err)
		}
		if source.String() != listeners[i].LocalAddr().String() {
			t.Errorf("wrong relay source: sender=%d recipient=%d source=%s authenticated_listener=%s", sender+1, i+1, source, listeners[i].LocalAddr())
		}
		assertRoomPeerRelayCopy(t, wire[:n], raw, players[i].routingPlayerID(), server.config.DisableRoomPeerRouteCompaction)
	}
}

func TestWebNetworkLegacyPresenceListenerBinding(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		for _, fullRoutes := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dp_full_routes_%t", count, fullRoutes), func(t *testing.T) {
				f := compressionTestFixture(t, count)
				f.server.config.DisableRoomPeerRouteCompaction = fullRoutes
				alternate := listenRoomPeerUDPTest(t)
				t.Cleanup(func() { alternate.Close() })
				listenerA, listenerB := f.listener, alternate
				secondary := f.players[1]
				before := webNetworkSnapshotPresence(f.server)
				raw := webNetworkPresenceBytes(t, secondary, f.sockets[1], 33)
				// This datagram really crossed loopback to A before migration.
				// Its processing is held until B's independent QUR commit.
				delayedA := webNetworkCapturePresence(t, listenerA, f.sockets[1], raw)
				prematureB := webNetworkCapturePresence(t, listenerB, f.sockets[1], raw)
				webNetworkProcessPresence(f.server, prematureB, "B-before-authentication")
				if got := webNetworkSnapshotPresence(f.server)[secondary.UIN].Connection; got != listenerA {
					t.Error("unproved B Type-1 changed listener before authenticated return path")
				}
				webNetworkExpectSilence(t, f.sockets[1], "unproved B Type-1")
				recoveryTestExchange(t, f.server, listenerB, f.sockets[1], secondary, f.keys[1], f.ids[1], 1)
				if got := webNetworkSnapshotPresence(f.server)[secondary.UIN].Connection; got != listenerB {
					t.Fatal("QUR did not commit alternate recipient listener")
				}
				webNetworkProcessPresence(f.server, delayedA, "delayed-A-after-authentication")
				if got := webNetworkSnapshotPresence(f.server)[secondary.UIN].Connection; got != listenerB {
					t.Error("late legacy Type-1 rolled authenticated listener B back to A")
				}
				webNetworkExpectSilence(t, f.sockets[1], "delayed old-listener A Type-1")
				webNetworkCheckOtherBindings(t, f.server, before, secondary.UIN)
				listeners := make([]*net.UDPConn, count)
				for i := range listeners {
					listeners[i] = listenerA
				}
				listeners[1] = listenerB
				// Read actual output from each peer before a fresh B Type-1 could
				// accidentally conceal the rollback by overwriting the bad entry.
				for sender := range f.players {
					webNetworkRelayAndRead(t, f.server, f.players, f.sockets, listeners, sender, 101, -1)
				}
				correctB := webNetworkCapturePresence(t, listenerB, f.sockets[1], raw)
				webNetworkProcessPresence(f.server, correctB, "B-after-authentication")
				webNetworkExpectPresence(t, f.sockets[1], listenerB)
				// A remains valid for the unchanged legacy peer and its retry.
				hostRaw := webNetworkPresenceBytes(t, f.players[0], f.sockets[0], 34)
				for repeat := 0; repeat < 2; repeat++ {
					a := webNetworkCapturePresence(t, listenerA, f.sockets[0], hostRaw)
					webNetworkProcessPresence(f.server, a, "unchanged-A-retry")
					webNetworkExpectPresence(t, f.sockets[0], listenerA)
				}
				for _, sequence := range []uint32{104, 102, 104, 109} {
					webNetworkRelayAndRead(t, f.server, f.players, f.sockets, listeners, 0, sequence, -1)
				}
				t.Logf("real UDP binding/bytes checked: players=%d full_routes=%t account=%d player=%d room=7 A=%s B=%s client=%s", count, fullRoutes, secondary.UIN, secondary.routingPlayerID(), listenerA.LocalAddr(), listenerB.LocalAddr(), f.sockets[1].LocalAddr())
			})
		}
	}
}

func TestWebNetworkLegacyPresenceFirstLossAndDuplicates(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprintf("%dp", count), func(t *testing.T) {
			f := compressionTestFixture(t, count)
			secondary := f.players[1]
			// Remove only this synthetic transport's registration, then discard
			// its first actually received Type-1 before calling any handler.
			f.server.clearRoomPeerUDPIdentity(secondary.UIN)
			raw := webNetworkPresenceBytes(t, secondary, f.sockets[1], 10)
			_ = webNetworkCapturePresence(t, f.listener, f.sockets[1], raw)
			if _, present := webNetworkSnapshotPresence(f.server)[secondary.UIN]; present {
				t.Fatal("discarded first Type-1 registered a recipient")
			}
			webNetworkExpectSilence(t, f.sockets[1], "discarded first Type-1")
			var firstGeneration uint64
			for repeat := 0; repeat < 2; repeat++ {
				arrival := webNetworkCapturePresence(t, f.listener, f.sockets[1], raw)
				webNetworkProcessPresence(f.server, arrival, "first-Type1-retry")
				webNetworkExpectPresence(t, f.sockets[1], f.listener)
				f.server.roomPeerUDPMu.Lock()
				generation := f.server.roomPeerUDPSequences[secondary.UIN].Generation
				f.server.roomPeerUDPMu.Unlock()
				if repeat == 0 {
					firstGeneration = generation
				} else if generation != firstGeneration {
					t.Error("duplicate native Type-1 restarted the native sequence generation")
				}
			}
			listeners := make([]*net.UDPConn, count)
			for i := range listeners {
				listeners[i] = f.listener
			}
			for sender := range f.players {
				webNetworkRelayAndRead(t, f.server, f.players, f.sockets, listeners, sender, 11, -1)
			}
		})
	}
}

func TestWebNetworkSecondaryEndpointAndClosedOutlet(t *testing.T) {
	for _, count := range []int{2, 3, 4, 8} {
		t.Run(fmt.Sprintf("%dp", count), func(t *testing.T) {
			f := compressionTestFixture(t, count)
			alternate := listenRoomPeerUDPTest(t)
			replacement := listenRoomPeerUDPTest(t)
			t.Cleanup(func() { alternate.Close(); replacement.Close() })
			secondary := f.players[1]
			before := webNetworkSnapshotPresence(f.server)
			previousSocket := f.sockets[1]
			premature := webNetworkCapturePresence(t, alternate, replacement, webNetworkPresenceBytes(t, secondary, replacement, 22))
			webNetworkProcessPresence(f.server, premature, "new-endpoint-before-authentication")
			if got := webNetworkSnapshotPresence(f.server)[secondary.UIN]; got.Connection != f.listener || got.Address.String() != previousSocket.LocalAddr().String() {
				t.Error("unauthenticated endpoint/listener changed a live binding")
			}
			webNetworkExpectSilence(t, replacement, "unproved replacement endpoint")
			recoveryTestExchange(t, f.server, alternate, replacement, secondary, f.keys[1], f.ids[1], 1)
			f.sockets[1] = replacement
			webNetworkCheckOtherBindings(t, f.server, before, secondary.UIN)
			stale := webNetworkCapturePresence(t, f.listener, previousSocket, webNetworkPresenceBytes(t, secondary, previousSocket, 22))
			webNetworkProcessPresence(f.server, stale, "stale-client-endpoint")
			webNetworkExpectSilence(t, previousSocket, "old client endpoint")
			binding := webNetworkSnapshotPresence(f.server)[secondary.UIN]
			if binding.Connection != alternate || binding.Address.String() != replacement.LocalAddr().String() {
				t.Fatal("authenticated endpoint was rolled back")
			}
			listeners := make([]*net.UDPConn, count)
			for i := range listeners {
				listeners[i] = f.listener
			}
			listeners[1] = alternate
			for sender := range f.players {
				webNetworkRelayAndRead(t, f.server, f.players, f.sockets, listeners, sender, 30, -1)
			}
			if err := alternate.Close(); err != nil {
				t.Fatal(err)
			}
			webNetworkRelayAndRead(t, f.server, f.players, f.sockets, listeners, 0, 31, 1)
			report, ok := f.server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
			if !ok || report.WriteErrors != 1 {
				t.Errorf("single closed recipient must count one isolated write error: %+v", report)
			}
		})
	}
}
