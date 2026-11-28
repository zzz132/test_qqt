package probe

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"qqtang/internal/game/match"
	"qqtang/internal/protocol/game"
	"strings"
	"testing"
	"time"
)

func qqt1SplitEgressSocket(t *testing.T) *net.UDPConn {
	t.Helper()
	socket := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { socket.Close() })
	return socket
}

func TestQQT1SplitEgressAuthenticatedReturnPathRoutesBothWays(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.10:41001" // TCP egress differs from the real loopback UDP source.
	listener, source, recipient := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	key, identity := recoveryTestSecurity(t, actor)
	peerKey, peerIdentity := recoveryTestSecurity(t, peer)
	recoveryTestExchange(t, server, listener, source, actor, key, identity, 1)
	recoveryTestExchange(t, server, listener, recipient, peer, peerKey, peerIdentity, 1)
	for _, d := range []struct {
		from, to *connectionSession
		src, dst *net.UDPConn
	}{{actor, peer, source, recipient}, {peer, actor, recipient, source}} {
		payload := []byte{0xa1, 0xb2, 0xc3, byte(d.from.routingPlayerID())}
		packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: d.from.UIN, PlayerID: d.from.routingPlayerID(), PacketNumber: 12}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: d.to.UIN, PlayerID: d.to.routingPlayerID()}}, Data: payload}}
		wire, err := packet.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if !server.handleLegacyUDPControl(listener, "game-udp", "split-egress", listener.LocalAddr().String(), d.src.LocalAddr().(*net.UDPAddr), wire) {
			t.Fatal("not handled")
		}
		got, err := game.DecodeLegacyUDPControlPacket(recoveryTestRead(t, d.dst))
		if err != nil {
			t.Fatal(err)
		}
		if got.Multicast == nil || !bytes.Equal(got.Multicast.Data, payload) {
			t.Fatalf("native payload changed: %+v", got)
		}
	}
}

func TestQQT1SplitEgressProofRequiredBeforeCrossHostRegistration(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.20:41001"
	listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	key, identity := recoveryTestSecurity(t, actor)
	header := game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 9}
	if _, err := server.validateLegacyUDPSender(header, source.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Fatal("unproved IP accepted")
	}
	p := game.UDPRecoveryPacket{Kind: game.UDPRecoveryProbe, Identity: identity, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}
	badKey := bytes.Repeat([]byte{0xe7}, 32)
	bad, _ := game.SealUDPRecovery(p, badKey)
	server.handleLegacyUDPControl(listener, "game-udp", "bad-mac", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), bad)
	if len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("bad MAC registered")
	}
	good, _ := game.SealUDPRecovery(p, key)
	server.handleLegacyUDPControl(listener, "game-udp", "valid-probe", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), good)
	challenge, err := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
	if err != nil {
		t.Fatal(err)
	}
	if len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("probe alone registered")
	}
	if _, err = server.validateLegacyUDPSender(header, source.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Fatal("challenge alone authorized UDP")
	}
	challenge.Kind = game.UDPRecoveryConfirm
	confirm, _ := game.SealUDPRecovery(challenge, key)
	server.handleLegacyUDPControl(listener, "game-udp", "confirm", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), confirm)
	if _, err = game.OpenUDPRecovery(recoveryTestRead(t, source), key); err != nil {
		t.Fatal(err)
	}
	if _, err = server.validateLegacyUDPSender(header, source.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("proved IP rejected: %v", err)
	}
}

func TestQQT1SplitEgressNativeRefreshAndMode0PreserveProof(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.30:41001"
	listener, source, rendezvous := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestExchange(t, server, listener, source, actor, key, identity, 1)
	presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 9}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
	raw, _ := presence.Encode()
	server.handleLegacyUDPControl(listener, "game-udp", "native-refresh", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), raw)
	recoveryTestRead(t, source)
	if _, err := server.validateLegacyUDPSender(presence.Header, source.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("native Type1 erased proof: %v", err)
	}
	request, err := game.DecodeLegacyUDPControlPacket(encodeRoomPeerUDPTest(t, actor, peer, 12345))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.validateRoomPeerUDPSender(request, rendezvous.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("same proved UDP egress mode0 rejected: %v", err)
	}
	// Plain Type1 at a new port cannot replace the authenticated mode1 binding.
	server.handleLegacyUDPControl(listener, "game-udp", "plain-rebind", listener.LocalAddr().String(), rendezvous.LocalAddr().(*net.UDPAddr), raw)
	if server.roomPeerUDPPresence[actor.UIN].Address.String() != source.LocalAddr().String() {
		t.Fatal("plain rebind replaced proof")
	}
	request.Header = game.LegacyUDPControlHeader{Type: 2, UIN: actor.UIN, PlayerID: actor.routingPlayerID()}
	request.RoomPeer = nil
	request.Multicast = &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: peer.UIN, PlayerID: peer.routingPlayerID()}}, Data: []byte{1}}
	if _, _, _, _, err = server.resolveLegacyUDPMulticastTargets(request, rendezvous.LocalAddr().(*net.UDPAddr)); err == nil || !strings.Contains(err.Error(), "no current Type-1 presence") {
		t.Fatalf("wrong mode1 port did not fail its exact binding check: %v", err)
	}
	foreign := &net.UDPAddr{IP: net.ParseIP("198.51.100.2"), Port: source.LocalAddr().(*net.UDPAddr).Port}
	if _, err = server.validateLegacyUDPSender(presence.Header, foreign); err == nil {
		t.Fatal("unproved third IP accepted")
	}
}

func TestQQT1SplitEgressRetiredIdentityCannotKeepAddressProof(t *testing.T) {
	for _, kind := range []string{"new-key", "kicked", "closed", "cleared", "revoked", "unregistered"} {
		t.Run(kind, func(t *testing.T) {
			server, actor, _ := newRoomPeerUDPTestServer(t)
			actor.remoteAddress = "192.0.2.40:41001"
			listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
			key, identity := recoveryTestSecurity(t, actor)
			recoveryTestExchange(t, server, listener, source, actor, key, identity, 1)
			switch kind {
			case "new-key":
				actor.adventureSecurity.Store(&adventureLoginSecurity{identity: [16]byte{8}})
			case "kicked":
				actor.moderationKicked.Store(true)
			case "closed":
				actor.transportClosed.Store(true)
			case "cleared":
				server.clearRoomPeerUDPIdentity(actor.UIN)
			case "revoked":
				actor.adventureSecurity.Load().replay.Close()
			case "unregistered":
				delete(server.liveSessions, actor.connection)
			}
			h := game.LegacyUDPControlHeader{UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Type: 1}
			if _, err := server.validateLegacyUDPSender(h, source.LocalAddr().(*net.UDPAddr)); err == nil {
				t.Fatal("retired proof authorized cross-host traffic")
			}
		})
	}
}

func TestQQT1SplitEgressTCPContinuationPreservesProof(t *testing.T) {
	r := qqt2NewMatrixRoom(t, 3)
	previous := r.players[0]
	previous.remoteAddress = "192.0.2.83:41000"
	key, identity := recoveryTestSecurity(t, previous)
	security := previous.adventureSecurity.Load()
	security.attached = 1
	r.server.adventureSecurity = map[accountAuthGrant]*adventureLoginSecurity{{RemoteHost: "192.0.2.83", UIN: previous.UIN}: security}
	recoveryTestExchange(t, r.server, r.listener, r.sockets[0], previous, key, identity, 1)
	first, _, _ := r.packet(t, 0, 1, 77)
	qqt1RelayMatrix(t, r, 0, first, 101)
	tcp, client := net.Pipe()
	t.Cleanup(func() { tcp.Close(); client.Close() })
	go io.Copy(io.Discard, client)
	replacement := &connectionSession{}
	if !r.server.registerLiveSession(replacement, tcp, "split-continuation", "127.0.0.1:18000", "192.0.2.83:42000") {
		t.Fatal("register continuation")
	}
	if err := r.server.bindSessionContinuation(replacement, previous.UIN); err != nil {
		t.Fatal(err)
	}
	if !r.server.promoteSessionContinuation(previous, "split-continuation") {
		t.Fatal("promote continuation")
	}
	r.server.unregisterLiveSession(previous.connection)
	r.players[0] = replacement
	presence := r.server.roomPeerUDPPresence[replacement.UIN]
	if presence.Session != replacement || presence.RecoverySecurity != security || replacement.adventureSecurity.Load() != security {
		t.Fatal("continuation lost proven owner/security")
	}
	next, _, _ := r.packet(t, 0, 4, 77)
	qqt1RelayMatrix(t, r, 0, next, 104)
	for sender := 1; sender < 3; sender++ {
		wire, _, _ := r.packet(t, sender, 1, 77)
		qqt1RelayMatrix(t, r, sender, wire, 101)
	}
}

func TestQQT1SplitEgressMode0AndCompactHandshakeActualUDP(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.84:41000"
	listener, mode1, mode0, peerMode0 := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestExchange(t, server, listener, mode1, actor, key, identity, 1)
	for _, d := range []struct {
		from, to *connectionSession
		socket   *net.UDPConn
	}{{peer, actor, peerMode0}, {actor, peer, mode0}} {
		wire := encodeRoomPeerUDPTest(t, d.from, d.to, 12345)
		if !server.handleLegacyUDPControl(listener, "matrix", "mode0", listener.LocalAddr().String(), d.socket.LocalAddr().(*net.UDPAddr), wire) {
			t.Fatal("unhandled mode0")
		}
	}
	routed, err := game.DecodeLegacyUDPControlPacket(recoveryTestRead(t, peerMode0))
	if err != nil || routed.RoomPeer == nil || routed.RoomPeer.TargetUIN != peer.UIN || routed.RoomPeer.Endpoint.Port != uint16(mode0.LocalAddr().(*net.UDPAddr).Port) {
		t.Fatalf("mode0 not routed with observed source: %+v %v", routed, err)
	}
	handshake := game.LegacyUDPPeerHandshake{Flags: game.LegacyUDPPeerHandshakeRequest, UIN: actor.UIN, Endpoint: game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: 12345}}
	wire, err := handshake.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !server.handleLegacyUDPControl(listener, "matrix", "compact-handshake", listener.LocalAddr().String(), mode0.LocalAddr().(*net.UDPAddr), wire) {
		t.Fatal("unhandled handshake")
	}
	if got := recoveryTestRead(t, peerMode0); !bytes.Equal(got, wire) {
		t.Fatal("compact handshake bytes changed")
	}
}

// Use a real registered adventure in PhaseInMatch, real native wire encoders,
// production relay dispatch and actual loopback recipients. No rendering or
// native receiver/ACK state is simulated here.
func TestQQT1SplitEgressInMatchStageAndRestartMatrix(t *testing.T) {
	for _, count := range []int{2, 3, 4} {
		t.Run(fmt.Sprintf("%dp", count), func(t *testing.T) {
			r := qqt2NewMatrixRoom(t, count)
			keys := make([][]byte, count)
			identities := make([][16]byte, count)
			for i, p := range r.players {
				keys[i], identities[i] = recoveryTestSecurity(t, p)
				if i%2 == 1 {
					p.remoteAddress = fmt.Sprintf("192.0.2.%d:41000", i+10)
					r.server.clearRoomPeerUDPIdentity(p.UIN)
					if _, err := r.server.validateLegacyUDPSender(game.LegacyUDPControlHeader{UIN: p.UIN, PlayerID: p.routingPlayerID()}, r.sockets[i].LocalAddr().(*net.UDPAddr)); err == nil {
						t.Fatal("unproved split-egress actor authorized")
					}
					recoveryTestExchange(t, r.server, r.listener, r.sockets[i], p, keys[i], identities[i], 1)
				}
			}
			copies := 0
			high := make([]uint32, count)
			for round, stage := range []uint32{77, 333, 589} {
				if round > 0 {
					r.server.projectRoomAdventureStageFromLockedSession(nil, 7, 77, stage, 1602+uint32(round), nil)
				}
				for sender := range r.players {
					packet, _, _ := r.packet(t, sender, 1, stage)
					expected := uint32(101)
					if round > 0 {
						expected = high[sender] + 1
					}
					first := qqt1RelayMatrix(t, r, sender, packet, expected)
					copies += len(first)
					repeated := qqt1RelayMatrix(t, r, sender, packet, expected)
					copies += len(repeated)
					for target, wire := range first {
						if !bytes.Equal(wire, repeated[target]) {
							t.Fatal("legal native retransmission bytes/sequence changed")
						}
					}
					next, _, _ := r.packet(t, sender, 4, stage)
					high[sender] = expected + 3
					copies += len(qqt1RelayMatrix(t, r, sender, next, high[sender]))
				}
			}
			// A fresh match reuses authenticated TCP and recreates the gameplay UDP
			// socket. Neither an unsigned Type1 nor the old source may steal its binding.
			state, _ := r.server.worldState().Room(7)
			if _, err := state.BeginSettlement(77); err != nil {
				t.Fatal(err)
			}
			if _, err := state.CompleteMatch(77); err != nil {
				t.Fatal(err)
			}
			if _, err := state.StartMatch(901); err != nil {
				t.Fatal(err)
			}
			participants := make([]match.AdventureParticipant, 0, count)
			for _, p := range r.players {
				participants = append(participants, match.AdventureParticipant{PlayerID: p.routingPlayerID(), TeamID: 1})
				p.mu.Lock()
				p.CurrentGameID = 901
				p.CurrentStageGameID = 901
				p.CurrentMapID = 1601
				p.mu.Unlock()
			}
			battle, err := match.NewAdventureBattle(901, 1601, r.players[0].routingPlayerID(), participants)
			if err != nil {
				t.Fatal(err)
			}
			delete(r.server.battles, 77)
			r.server.battles[901] = battle
			// Respect the existing authenticated one-second probe response limit.
			time.Sleep(1010 * time.Millisecond)
			for i, p := range r.players {
				oldSocket := r.sockets[i]
				replacement := qqt1SplitEgressSocket(t)
				before := *r.server.roomPeerUDPSequences[p.UIN]
				packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: p.UIN, PlayerID: p.routingPlayerID(), PacketNumber: 1}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
				raw, _ := packet.Encode()
				r.server.handleLegacyUDPControl(r.listener, "matrix", "unsigned-socket-replacement", r.listener.LocalAddr().String(), replacement.LocalAddr().(*net.UDPAddr), raw)
				if r.server.roomPeerUDPPresence[p.UIN].Address.String() != oldSocket.LocalAddr().String() {
					t.Fatal("unsigned new port took over")
				}
				counter := uint64(1)
				if i%2 == 1 {
					counter = 2
				}
				recoveryTestExchange(t, r.server, r.listener, replacement, p, keys[i], identities[i], counter, 2)
				r.sockets[i] = replacement
				after := r.server.roomPeerUDPSequences[p.UIN]
				if after.OutputHighWater != before.OutputHighWater || after.Generation != before.Generation+1 || after.NativeInitialized {
					t.Fatalf("socket recovery reset high-water or retained native anchor: before=%+v after=%+v", before, after)
				}
				current, _, _ := r.packet(t, i, 1, 901)
				if _, _, _, _, err = r.server.resolveLegacyUDPMulticastTargets(mustQQT1Control(t, current), oldSocket.LocalAddr().(*net.UDPAddr)); err == nil {
					t.Fatal("old port remained authorized")
				}
			}
			for sender := range r.players {
				packet, _, _ := r.packet(t, sender, 1, 901)
				high[sender]++
				copies += len(qqt1RelayMatrix(t, r, sender, packet, high[sender]))
				packet, _, _ = r.packet(t, sender, 4, 901)
				high[sender] += 3
				copies += len(qqt1RelayMatrix(t, r, sender, packet, high[sender]))
			}
			want := count * (count - 1) * 11
			if copies != want {
				t.Fatalf("delivered copies=%d want=%d", copies, want)
			}
			t.Logf("actual InMatch deliveries=%d; 3 stages + new match; half split egress; every source/target checked", copies)
		})
	}
}

func qqt1RelayMatrix(t *testing.T, r *qqt2MatrixRoom, sender int, wire []byte, expectedSequence uint32) map[int][]byte {
	t.Helper()
	if !r.server.handleLegacyUDPControl(r.listener, "matrix", "mixed-egress", r.listener.LocalAddr().String(), r.sockets[sender].LocalAddr().(*net.UDPAddr), wire) {
		t.Fatal("unhandled datagram")
	}
	expected := mustQQT1Control(t, wire)
	expected.Header.PacketNumber = expectedSequence
	normalized, err := expected.Encode()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[int][]byte)
	for recipient, socket := range r.sockets {
		if recipient == sender {
			continue
		}
		got := recoveryTestRead(t, socket)
		assertRoomPeerRelayCopy(t, got, normalized, r.players[recipient].routingPlayerID(), r.server.config.DisableRoomPeerRouteCompaction)
		out[recipient] = got
	}
	return out
}

func mustQQT1Control(t *testing.T, data []byte) game.LegacyUDPControlPacket {
	t.Helper()
	p, err := game.DecodeLegacyUDPControlPacket(data)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestQQT1SplitEgressAmbiguousLiveOwnershipRejected(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.70:41000"
	key, identity := recoveryTestSecurity(t, actor)
	conn, client := net.Pipe()
	t.Cleanup(func() { conn.Close(); client.Close() })
	go io.Copy(io.Discard, client)
	duplicate := &connectionSession{Profile: actor.Profile, connection: conn, remoteAddress: actor.remoteAddress}
	duplicate.setUIN(actor.UIN)
	duplicate.adventureSecurity.Store(actor.adventureSecurity.Load())
	server.liveSessions[conn] = duplicate
	listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	packet := game.UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}
	wire, _ := game.SealUDPRecovery(packet, key)
	server.handleLegacyUDPControl(listener, "matrix", "ambiguous", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
	source.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	buffer := make([]byte, 128)
	if _, _, err := source.ReadFromUDP(buffer); err == nil {
		t.Fatal("ambiguous owner received challenge")
	}
	if len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("ambiguous owner registered")
	}
}

func TestQQT1SplitEgressRecoveryRejectsWrongPlayerAndUnknownAccount(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.50:41001"
	listener, source := qqt1SplitEgressSocket(t), qqt1SplitEgressSocket(t)
	key, identity := recoveryTestSecurity(t, actor)
	for _, kind := range []string{"wrong-player", "unknown-account", "wrong-identity"} {
		p := game.UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}
		switch kind {
		case "wrong-player":
			p.PlayerID++
		case "unknown-account":
			p.UIN++
		case "wrong-identity":
			p.Identity[0]++
		}
		wire, _ := game.SealUDPRecovery(p, key)
		server.handleLegacyUDPControl(listener, "game-udp", kind, listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), wire)
		source.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		buf := make([]byte, 128)
		if n, _, err := source.ReadFromUDP(buf); err == nil {
			t.Fatalf("%s got response of %d bytes", kind, n)
		}
	}
	if len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("unowned proof established a binding")
	}
}
