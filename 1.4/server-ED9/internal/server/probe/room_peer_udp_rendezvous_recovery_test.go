package probe

import (
	"bytes"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func rendezvousUDPTestSocket(t *testing.T, ip string) *net.UDPConn {
	t.Helper()
	s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(ip)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// Send actual UDP into the listener and dispatch only its observed address.
// The production listener is not started and no external account data is used.
func rendezvousUDPTestDispatch(t *testing.T, server *Server, listener, source *net.UDPConn, wire []byte) {
	t.Helper()
	if _, err := source.WriteToUDP(wire, listener.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatal(err)
	}
	listener.SetReadDeadline(time.Now().Add(time.Second))
	var buffer [2048]byte
	n, observed, err := listener.ReadFromUDP(buffer[:])
	if err != nil {
		t.Fatal(err)
	}
	if !server.handleLegacyUDPControl(listener, "rendezvous-test", "qr-v1", listener.LocalAddr().String(), observed, buffer[:n]) {
		t.Fatal("control was not dispatched")
	}
}

func rendezvousUDPTestProbe(t *testing.T, server *Server, listener, source *net.UDPConn, actor, target *connectionSession, key []byte, identity [16]byte) []byte {
	t.Helper()
	p := game.UDPRendezvousRecoveryPacket{UDPRecoveryPacket: game.UDPRecoveryPacket{Kind: game.UDPRecoveryProbe, Identity: identity,
		UIN: actor.liveUIN.Load(), PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}, TargetUIN: target.liveUIN.Load(), TargetPlayerID: target.routingPlayerID()}
	wire, err := game.SealUDPRendezvousRecovery(p, key)
	if err != nil {
		t.Fatal(err)
	}
	rendezvousUDPTestDispatch(t, server, listener, source, wire)
	challenge, err := game.OpenUDPRendezvousRecovery(recoveryTestRead(t, source), key)
	if err != nil || challenge.Kind != game.UDPRecoveryChallenge {
		t.Fatalf("challenge missing: %v", err)
	}
	challenge.Kind = game.UDPRecoveryConfirm
	confirm, err := game.SealUDPRendezvousRecovery(challenge, key)
	if err != nil {
		t.Fatal(err)
	}
	return confirm
}

func rendezvousUDPTestExchange(t *testing.T, server *Server, listener, source *net.UDPConn, actor, target *connectionSession, key []byte, identity [16]byte) {
	t.Helper()
	confirm := rendezvousUDPTestProbe(t, server, listener, source, actor, target, key, identity)
	rendezvousUDPTestDispatch(t, server, listener, source, confirm)
	ack, err := game.OpenUDPRendezvousRecovery(recoveryTestRead(t, source), key)
	if err != nil || ack.Kind != game.UDPRecoveryAck {
		t.Fatalf("ACK missing: %v", err)
	}
}

func TestUDPRendezvousThirdEgressRealUDPBidirectionalAndMode1Unchanged(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress, peer.remoteAddress = "192.0.2.10:40001", "192.0.2.20:40002"
	listener := rendezvousUDPTestSocket(t, "127.0.0.1")
	actorMode1, peerMode1 := rendezvousUDPTestSocket(t, "127.0.0.2"), rendezvousUDPTestSocket(t, "127.0.0.2")
	actorMode0, peerMode0 := rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.1")
	key, identity := recoveryTestSecurity(t, actor)
	peerKey, peerIdentity := recoveryTestSecurity(t, peer)
	recoveryTestExchange(t, server, listener, actorMode1, actor, key, identity, 1)
	recoveryTestExchange(t, server, listener, peerMode1, peer, peerKey, peerIdentity, 1)
	presenceA, presenceB := server.roomPeerUDPPresence[actor.UIN], server.roomPeerUDPPresence[peer.UIN]
	sequenceA, sequenceB := *server.roomPeerUDPSequences[actor.UIN], *server.roomPeerUDPSequences[peer.UIN]
	request, _ := game.DecodeLegacyUDPControlPacket(encodeRoomPeerUDPTest(t, actor, peer, 19000))
	if _, err := server.validateRoomPeerUDPSenderOnConnection(request, actorMode0.LocalAddr().(*net.UDPAddr), listener); err == nil {
		t.Fatal("third egress trusted before its own proof")
	}
	rendezvousUDPTestExchange(t, server, listener, actorMode0, actor, peer, key, identity)
	rendezvousUDPTestExchange(t, server, listener, peerMode0, peer, actor, peerKey, peerIdentity)
	for _, direction := range []struct {
		from, to       *connectionSession
		source, target *net.UDPConn
	}{{actor, peer, actorMode0, peerMode0}, {peer, actor, peerMode0, actorMode0}} {
		wire := encodeRoomPeerUDPTest(t, direction.from, direction.to, 19000)
		rendezvousUDPTestDispatch(t, server, listener, direction.source, wire)
		got, err := game.DecodeLegacyUDPControlPacket(recoveryTestRead(t, direction.target))
		observed := direction.source.LocalAddr().(*net.UDPAddr)
		if err != nil || got.RoomPeer == nil || got.RoomPeer.Endpoint.Port != uint16(observed.Port) || got.Header.UIN != direction.from.UIN || got.RoomPeer.TargetUIN != direction.to.UIN {
			t.Fatalf("Type3 pair routing failed: %+v %v", got, err)
		}
		for _, kind := range []byte{game.LegacyUDPPeerHandshakeRequest, game.LegacyUDPPeerHandshakeResponse} {
			handshake := game.LegacyUDPPeerHandshake{Flags: kind, UIN: direction.from.UIN, Endpoint: game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: 19000}}
			compact, err := handshake.Encode()
			if err != nil {
				t.Fatal(err)
			}
			rendezvousUDPTestDispatch(t, server, listener, direction.source, compact)
			if got := recoveryTestRead(t, direction.target); !bytes.Equal(got, compact) {
				t.Fatal("compact payload changed")
			}
		}
	}
	if !reflect.DeepEqual(presenceA, server.roomPeerUDPPresence[actor.UIN]) || !reflect.DeepEqual(presenceB, server.roomPeerUDPPresence[peer.UIN]) ||
		!reflect.DeepEqual(sequenceA, *server.roomPeerUDPSequences[actor.UIN]) || !reflect.DeepEqual(sequenceB, *server.roomPeerUDPSequences[peer.UIN]) {
		t.Fatal("mode0 proof mutated gameplay presence/sequence")
	}
	// Proved pair does not authorize another source port or listener instance.
	otherSource, otherListener := rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.1")
	for _, bad := range []struct{ source, listener *net.UDPConn }{{otherSource, listener}, {actorMode0, otherListener}} {
		if _, err := server.validateRoomPeerUDPSenderOnConnection(request, bad.source.LocalAddr().(*net.UDPAddr), bad.listener); err == nil {
			t.Fatal("pair proof widened its return path")
		}
	}
	// A mode-0 proof is not a credential for Type1/Type2 gameplay registration.
	header := game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: actor.UIN, PlayerID: actor.routingPlayerID()}
	if _, err := server.validateLegacyUDPSender(header, actorMode0.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Fatal("mode-0 proof leaked into gameplay source authorization")
	}
	multicast := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: actor.UIN, PlayerID: actor.routingPlayerID()},
		Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: peer.UIN, PlayerID: peer.routingPlayerID()}}, Data: []byte{1, 2, 3}}}
	if _, _, _, _, err := server.resolveLegacyUDPMulticastTargets(multicast, actorMode0.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Fatal("mode-0 pair socket displaced gameplay presence")
	}
}

func TestUDPRendezvousServerRejectsStaleOwnerRoomRoleAndReturnPath(t *testing.T) {
	for _, change := range []string{"target-room", "same-room-rejoin", "sender-role", "target-role", "sender-login", "target-login", "target-closed", "target-revoked", "sender-cleared", "target-cleared", "listener", "address", "bad-mac", "target-tamper"} {
		t.Run(change, func(t *testing.T) {
			server, actor, peer := newRoomPeerUDPTestServer(t)
			actor.remoteAddress = "192.0.2.10:40001"
			listener, source := rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.1")
			key, identity := recoveryTestSecurity(t, actor)
			recoveryTestSecurity(t, peer)
			confirm := rendezvousUDPTestProbe(t, server, listener, source, actor, peer, key, identity)
			if len(server.roomPeerUDPEndpoints) != 0 {
				t.Fatal("probe installed pair proof")
			}
			switch change {
			case "target-room":
				peer.setRoomID(0)
			case "same-room-rejoin":
				room := peer.RoomID
				peer.setRoomID(0)
				peer.setRoomID(room)
			case "sender-role":
				actor.livePlayerID.Add(1)
			case "target-role":
				peer.livePlayerID.Add(1)
			case "sender-login":
				recoveryTestSecurity(t, actor)
			case "target-login":
				recoveryTestSecurity(t, peer)
			case "target-closed":
				peer.transportClosed.Store(true)
			case "target-revoked":
				peer.adventureSecurity.Load().replay.Close()
			case "sender-cleared":
				server.clearRoomPeerUDPIdentity(actor.UIN)
			case "target-cleared":
				server.clearRoomPeerUDPIdentity(peer.UIN)
			case "listener":
				listener = rendezvousUDPTestSocket(t, "127.0.0.1")
			case "address":
				source = rendezvousUDPTestSocket(t, "127.0.0.1")
			case "bad-mac":
				confirm[len(confirm)-1] ^= 1
			case "target-tamper":
				confirm[7] ^= 1
			}
			rendezvousUDPTestDispatch(t, server, listener, source, confirm)
			if len(server.roomPeerUDPEndpoints) != 0 || len(server.roomPeerUDPPresence) != 0 {
				t.Fatal("stale confirmation installed routing")
			}
			source.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			var buffer [128]byte
			if n, _, err := source.ReadFromUDP(buffer[:]); err == nil {
				t.Fatalf("rejected confirmation returned %d bytes", n)
			}
		})
	}
}

func TestUDPRendezvousSignedPairCannotDowngradeToLegacySource(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "127.0.0.2:40001"
	listener, proved := rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.1")
	legacy := rendezvousUDPTestSocket(t, "127.0.0.2")
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestSecurity(t, peer)
	rendezvousUDPTestExchange(t, server, listener, proved, actor, peer, key, identity)
	pair := roomPeerUDPKey{RoomID: actor.RoomID, UIN: actor.UIN, TargetUIN: peer.UIN}
	before := server.roomPeerUDPEndpoints[pair]
	// A plain Type3 from the old TCP-compatible IP must not retire a newer,
	// authenticated third-egress socket for this same owner/room/pair.
	rendezvousUDPTestDispatch(t, server, listener, legacy, encodeRoomPeerUDPTest(t, actor, peer, 19000))
	if !reflect.DeepEqual(before, server.roomPeerUDPEndpoints[pair]) {
		t.Fatal("legacy Type3 downgraded a current signed pair proof")
	}
}

func TestUDPRendezvousRoomChangeClearsFullOutgoingStateOnly(t *testing.T) {
	server, actor, peer := newRoomPeerUDPTestServer(t)
	actor.remoteAddress = "192.0.2.10:40001"
	listener, mode0, mode1 := rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.1"), rendezvousUDPTestSocket(t, "127.0.0.2")
	key, identity := recoveryTestSecurity(t, actor)
	recoveryTestSecurity(t, peer)
	recoveryTestExchange(t, server, listener, mode1, actor, key, identity, 1)
	presence := server.roomPeerUDPPresence[actor.UIN]
	sequence := *server.roomPeerUDPSequences[actor.UIN]
	// Populate the bounded protocol cache with authenticated prior-room peers.
	// These synthetic entries do not bypass the production membership resolver.
	for i := 0; i < game.UDPRendezvousRecoveryLimit; i++ {
		p := game.UDPRendezvousRecoveryPacket{UDPRecoveryPacket: game.UDPRecoveryPacket{Kind: game.UDPRecoveryProbe, Identity: identity, UIN: actor.UIN,
			PlayerID: actor.routingPlayerID(), Counter: 1, Nonce: [16]byte{7: 1}}, TargetUIN: 3000000 + uint32(i), TargetPlayerID: 100 + uint16(i)}
		wire, err := game.SealUDPRendezvousRecovery(p, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = actor.adventureSecurity.Load().replay.RecoverUDPRendezvous(wire, "old-path", "retired-room", time.Now(), nil); err != nil {
			t.Fatal(err)
		}
	}
	room := actor.RoomID
	actor.setRoomID(0)
	actor.setRoomID(room)
	// No 15-second wait: the current room can immediately prove a new peer.
	rendezvousUDPTestExchange(t, server, listener, mode0, actor, peer, key, identity)
	if !reflect.DeepEqual(presence, server.roomPeerUDPPresence[actor.UIN]) || !reflect.DeepEqual(sequence, *server.roomPeerUDPSequences[actor.UIN]) {
		t.Fatal("room proof cleanup touched gameplay presence or sequences")
	}
}
