package probe

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func recoveryTestSecurity(t *testing.T, sender *connectionSession) ([]byte, [16]byte) {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + int(sender.routingPlayerID()))
	}
	identity := [16]byte{byte(sender.routingPlayerID()), 7, 9}
	replay, err := game.NewSecureNextMapSession(key, identity)
	if err != nil {
		t.Fatal(err)
	}
	sender.adventureSecurity.Store(&adventureLoginSecurity{replay: replay, identity: identity})
	return key, identity
}
func recoveryTestRead(t *testing.T, socket *net.UDPConn) []byte {
	t.Helper()
	socket.SetReadDeadline(time.Now().Add(time.Second))
	b := make([]byte, 2048)
	n, _, e := socket.ReadFromUDP(b)
	if e != nil {
		t.Fatal(e)
	}
	return b[:n]
}
func recoveryTestExchange(t *testing.T, server *Server, listener, source *net.UDPConn, sender *connectionSession, key []byte, identity [16]byte, counter uint64, transport ...byte) []byte {
	t.Helper()
	p := game.UDPRecoveryPacket{Kind: game.UDPRecoveryProbe, Identity: identity, UIN: sender.liveUIN.Load(), PlayerID: sender.routingPlayerID(), Counter: counter, Nonce: [16]byte{7: 1}}
	if len(transport) != 0 {
		p.Nonce[7] = transport[0]
	}
	b, _ := game.SealUDPRecovery(p, key)
	server.handleLegacyUDPControl(listener, "game-udp", "recovery", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), b)
	ch, e := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
	if e != nil {
		t.Fatal(e)
	}
	ch.Kind = game.UDPRecoveryConfirm
	confirm, _ := game.SealUDPRecovery(ch, key)
	server.handleLegacyUDPControl(listener, "game-udp", "recovery", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), confirm)
	ack, e := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
	if e != nil || ack.Kind != game.UDPRecoveryAck {
		t.Fatalf("no recovery acknowledgement: %v", e)
	}
	return confirm
}
func TestUDPRecoveryNATMigrationKeepsSequenceAndRoutesBothDirections(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	listener, oldSocket, newSocket, peerSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); oldSocket.Close(); newSocket.Close(); peerSocket.Close() })
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestSecurity(t, peer)
	for i, s := range []*connectionSession{actor, peer} {
		sock := []*net.UDPConn{oldSocket, peerSocket}[i]
		p := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: s.UIN, PlayerID: s.routingPlayerID(), PacketNumber: 10}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
		b, _ := p.Encode()
		server.handleLegacyUDPControl(listener, "game-udp", "initial", listener.LocalAddr().String(), sock.LocalAddr().(*net.UDPAddr), b)
		recoveryTestRead(t, sock)
	}
	server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 11, 77)
	before := *server.roomPeerUDPSequences[actor.UIN]
	confirm := recoveryTestExchange(t, server, listener, newSocket, actor, key, identity, 1)
	if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[actor.UIN]) {
		t.Fatal("NAT recovery reset gameplay sequence")
	}
	if server.roomPeerUDPPresence[actor.UIN].Address.String() != newSocket.LocalAddr().String() {
		t.Fatal("new endpoint not installed")
	}
	// Old signed confirmations and plain Type-1 cannot roll the endpoint back.
	server.handleLegacyUDPControl(listener, "game-udp", "replay", listener.LocalAddr().String(), oldSocket.LocalAddr().(*net.UDPAddr), confirm)
	presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 99999}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}
	b, _ := presence.Encode()
	server.handleLegacyUDPControl(listener, "game-udp", "old-presence", listener.LocalAddr().String(), oldSocket.LocalAddr().(*net.UDPAddr), b)
	if server.roomPeerUDPPresence[actor.UIN].Address.String() != newSocket.LocalAddr().String() {
		t.Fatal("unauthenticated rollback accepted")
	}
	server.handleLegacyUDPControl(listener, "game-udp", "duplicate-presence", listener.LocalAddr().String(), newSocket.LocalAddr().(*net.UDPAddr), b)
	recoveryTestRead(t, newSocket)
	if !reflect.DeepEqual(before, *server.roomPeerUDPSequences[actor.UIN]) {
		t.Fatal("duplicate registration reset generation")
	}
	for _, direction := range []struct {
		from, to *connectionSession
		src, dst *net.UDPConn
	}{{actor, peer, newSocket, peerSocket}, {peer, actor, peerSocket, newSocket}} {
		packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: direction.from.UIN, PlayerID: direction.from.routingPlayerID(), PacketNumber: 12}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: direction.to.UIN, PlayerID: direction.to.routingPlayerID()}}, Data: []byte{1, 2, 3}}}
		_, _, targets, _, err := server.resolveLegacyUDPMulticastTargets(packet, direction.src.LocalAddr().(*net.UDPAddr))
		if err != nil || len(targets) != 1 || targets[0].Address.String() != direction.dst.LocalAddr().String() {
			t.Fatalf("route not recovered: %+v %v", targets, err)
		}
		if direction.from == actor {
			if _, _, _, _, e := server.resolveLegacyUDPMulticastTargets(packet, oldSocket.LocalAddr().(*net.UDPAddr)); e == nil {
				t.Fatal("old endpoint still sends")
			}
		}
	}
	// A stage transition changes its native namespace exactly once through the
	// existing gameplay path, while the authenticated endpoint remains usable.
	after, e := server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 1, 78)
	if e != nil || after.Normalized <= before.OutputHighWater {
		t.Fatalf("stage transition lost sequence: %+v %v", after, e)
	}
}
func TestUDPRecoverySameIPCannotImpersonateAnotherLogin(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	listener, socket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); socket.Close() })
	key, identity := recoveryTestSecurity(t, actor)
	peerKey, _ := recoveryTestSecurity(t, peer)
	p := game.UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}
	b, _ := game.SealUDPRecovery(p, peerKey)
	server.handleLegacyUDPControl(listener, "game-udp", "forged", listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), b)
	if len(server.roomPeerUDPPresence) != 0 {
		t.Fatal("same-IP spoof established presence")
	}
	// A valid exchange still works after the forged packet (counter not poisoned).
	recoveryTestExchange(t, server, listener, socket, actor, key, identity, 1)
	if server.roomPeerUDPPresence[actor.UIN].Session != actor {
		t.Fatal("wrong owner")
	}
	actor.adventureSecurity.Load().replay.Close()
	p.Counter = 2
	b, _ = game.SealUDPRecovery(p, key)
	server.handleLegacyUDPControl(listener, "game-udp", "revoked", listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), b)
	socket.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
	buf := make([]byte, 100)
	if n, _, e := socket.ReadFromUDP(buf); e == nil {
		t.Fatalf("revoked key got response: %x", buf[:n])
	}
	if bytes.Equal(key, peerKey) {
		t.Fatal("test keys not independent")
	}
}

func TestUDPRecoveryChallengeSurvivesAuthenticatedTCPContinuation(t *testing.T) {
	server, previous, _ := newRoomPeerUDPTestServer(t)
	listener, source := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); source.Close() })
	key, identity := recoveryTestSecurity(t, previous)
	security := previous.adventureSecurity.Load()
	security.attached = 1
	server.adventureSecurity = map[accountAuthGrant]*adventureLoginSecurity{{RemoteHost: "127.0.0.1", UIN: previous.UIN}: security}
	p := game.UDPRecoveryPacket{Kind: 1, Identity: identity, UIN: previous.UIN, PlayerID: previous.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}

	b, _ := game.SealUDPRecovery(p, key)
	server.handleLegacyUDPControl(listener, "game-udp", "probe-before-handoff", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), b)
	ch, err := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
	if err != nil {
		t.Fatal(err)
	}
	tcp, client := net.Pipe()
	t.Cleanup(func() { tcp.Close(); client.Close() })
	go io.Copy(io.Discard, client)
	replacement := &connectionSession{}
	if !server.registerLiveSession(replacement, tcp, "replacement", "127.0.0.1:18000", "127.0.0.1:42002") {
		t.Fatal("replacement registration failed")
	}
	if err := server.bindSessionContinuation(replacement, previous.UIN); err != nil {
		t.Fatal(err)
	}
	if !server.promoteSessionContinuation(previous, "previous") {
		t.Fatal("promotion failed")
	}
	ch.Kind = game.UDPRecoveryConfirm
	b, _ = game.SealUDPRecovery(ch, key)
	server.handleLegacyUDPControl(listener, "game-udp", "confirm-after-handoff", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), b)
	ack, err := game.OpenUDPRecovery(recoveryTestRead(t, source), key)
	if err != nil || ack.Kind != 4 {
		t.Fatal("continuation lost pending authenticated exchange")
	}
	if server.roomPeerUDPPresence[ch.UIN].Session != replacement || replacement.adventureSecurity.Load() != security {
		t.Fatal("recovery rebound retired TCP session")
	}
}

func TestUDPRecoverySocketReplacementRebasesOnlyAuthenticatedNewEpoch(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	listener, oldSocket, newSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); oldSocket.Close(); newSocket.Close() })
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestExchange(t, server, listener, oldSocket, actor, key, identity, 1)
	first, err := server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 900, 77)
	if err != nil {
		t.Fatal(err)
	}
	before := *server.roomPeerUDPSequences[actor.UIN]
	// Exercise the production throttle as well as an actual new socket epoch.
	time.Sleep(1010 * time.Millisecond)
	recoveryTestExchange(t, server, listener, newSocket, actor, key, identity, 2, 2)
	after := server.roomPeerUDPSequences[actor.UIN]
	if after.Generation != before.Generation+1 || after.OutputHighWater != before.OutputHighWater || after.NativeInitialized {
		t.Fatalf("socket restart mapping=%+v", after)
	}
	reset, err := server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 1, 77)
	if err != nil || reset.Normalized <= first.Normalized {
		t.Fatalf("reset native sequence not consumable: %+v %v", reset, err)
	}
}

func TestUDPRecoveryRelayNativeReceiverFixture(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	listener, oldSocket, newSocket, peerSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); oldSocket.Close(); newSocket.Close(); peerSocket.Close() })
	key, identity := recoveryTestSecurity(t, actor)
	peerKey, peerIdentity := recoveryTestSecurity(t, peer)
	// Model the production failure: Type-1 retained the old mapped port, while
	// later traffic and its authenticated return path originate at the new port.
	initial, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 10}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	server.handleLegacyUDPControl(listener, "game-udp", "old-binding", listener.LocalAddr().String(), oldSocket.LocalAddr().(*net.UDPAddr), initial)
	recoveryTestRead(t, oldSocket)
	recoveryTestExchange(t, server, listener, newSocket, actor, key, identity, 1)
	recoveryTestExchange(t, server, listener, peerSocket, peer, peerKey, peerIdentity, 1)
	// The server endpoint table has recovered. Exercise real relay writes in both
	// directions and export their unchanged payload to the original x86 receiver.
	var fixtures []map[string]any
	for _, gameID := range []uint32{77, 78, 256} {
		actor.CurrentGameID, peer.CurrentGameID = gameID, gameID
		for index, d := range []struct {
			from, to *connectionSession
			src, dst *net.UDPConn
		}{{actor, peer, newSocket, peerSocket}, {peer, actor, peerSocket, newSocket}} {
			move, err := (game.PlayerMove{PlayerID: d.from.routingPlayerID(), Entries: []game.PlayerMoveEntry{{PlayerID: d.from.routingPlayerID(), Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100, CurrentPosX: 120, CurrentPosY: 180, EndPosX: 150, EndPosY: 180, WalkAndDirection: 0x10, Speed: 5}}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			compact := game.GameplayDataPackage{PlayerID: d.from.routingPlayerID(), Time: 100, GameID: gameID, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{Time: 100, DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: move}}}
			body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: gameID, AckFirstIndex: 1, AckLastIndex: 7, AckMask: 0x93, Entries: []game.GameplayBatchEntry{{Index: 1, Package: compact}}})
			if err != nil {
				t.Fatal(err)
			}
			packet, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: d.from.UIN, PlayerID: d.from.routingPlayerID(), PacketNumber: 1}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: d.to.UIN, PlayerID: d.to.routingPlayerID()}}, Data: body}}).Encode()
			if err != nil {
				t.Fatal(err)
			}
			server.handleLegacyUDPControl(listener, "game-udp", "recovered-movement", listener.LocalAddr().String(), d.src.LocalAddr().(*net.UDPAddr), packet)
			received := recoveryTestRead(t, d.dst)
			decoded, err := game.DecodeLegacyUDPControlPacket(received)
			if err != nil || !bytes.Equal(decoded.Multicast.Data, body) {
				t.Fatal("relay changed native gameplay/ACK payload")
			}
			encoded, err := compact.MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			fixtures = append(fixtures, map[string]any{"name": fmt.Sprintf("recovered_game_%d_direction_%d", gameID, index), "game_id": gameID, "datagram": hex.EncodeToString(received), "compact": hex.EncodeToString(encoded), "recipient": d.to.routingPlayerID()})
		}
	}
	if directory := os.Getenv("QQT_NATIVE_PEER_FIXTURES"); directory != "" {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
		b, err := json.MarshalIndent(fixtures, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(directory, "recovery-fixtures.json"), b, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUDPRecoveryFirstConfirmationAfterSocketRestartPreservesHighWater(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	listener, oldSocket, newSocket := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close(); oldSocket.Close(); newSocket.Close() })
	key, identity := recoveryTestSecurity(t, actor)
	initial, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: actor.UIN, PlayerID: actor.routingPlayerID(), PacketNumber: 10}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}).Encode()
	if err != nil {
		t.Fatal(err)
	}
	server.handleLegacyUDPControl(listener, "game-udp", "legacy-first-socket", listener.LocalAddr().String(), oldSocket.LocalAddr().(*net.UDPAddr), initial)
	recoveryTestRead(t, oldSocket)
	before, err := server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 900, 77)
	if err != nil {
		t.Fatal(err)
	}
	// No first-socket recovery completed: its challenge may have been lost.
	// The first successful exchange already announces the second native socket.
	recoveryTestExchange(t, server, listener, newSocket, actor, key, identity, 2, 2)
	after, err := server.normalizeRoomPeerUDPPacketNumberForGame(actor.UIN, 1, 77)
	if err != nil || after.Normalized <= before.Normalized || after.Generation != before.Generation+1 {
		t.Fatalf("first confirmation failed to rebase restarted socket: before=%+v after=%+v err=%v", before, after, err)
	}
}
