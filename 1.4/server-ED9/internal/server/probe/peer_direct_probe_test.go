package probe

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type peerProbeFixture struct {
	server   *Server
	listener *net.UDPConn
	players  []*connectionSession
	sockets  []*net.UDPConn
	keys     [][]byte
	ids      [][16]byte
}

func newPeerProbeFixture(t *testing.T, count int, mode roomstate.GameType) peerProbeFixture {
	t.Helper()
	server, host, peer := newRoomPeerUDPTestServerForMode(t, mode)
	server.config.EnableRoomPeerDirectProbe = true
	fixture := peerProbeFixture{server: server, listener: listenRoomPeerUDPTest(t), players: []*connectionSession{host, peer}}
	t.Cleanup(func() { fixture.listener.Close() })
	for index := 2; index < count; index++ {
		connection, client := net.Pipe()
		t.Cleanup(func() { connection.Close(); client.Close() })
		go io.Copy(io.Discard, client)
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = uint16(index + 1)
		player := &connectionSession{UIN: uint32(1000001 + index), Profile: profile, connection: connection, remoteAddress: fmt.Sprintf("127.0.0.1:%d", 41001+index)}
		if err := server.worldState().EnterLobby(player.UIN, profile); err != nil {
			t.Fatal(err)
		}
		if _, err := server.worldState().JoinRoom(player.UIN, profile, 7, 8, 1); err != nil {
			t.Fatal(err)
		}
		player.setRoomID(7)
		player.setUIN(player.UIN)
		player.worldUIN = player.UIN
		server.liveSessions[connection] = player
		fixture.players = append(fixture.players, player)
	}
	state, _ := server.worldState().Room(7)
	if _, err := state.StartMatch(77); err != nil {
		t.Fatal(err)
	}
	for _, player := range fixture.players {
		player.CurrentGameID, player.CurrentStageGameID = 77, 77
		key, identity := recoveryTestSecurity(t, player)
		fixture.keys, fixture.ids = append(fixture.keys, key), append(fixture.ids, identity)
		socket := listenRoomPeerUDPTest(t)
		t.Cleanup(func() { socket.Close() })
		fixture.sockets = append(fixture.sockets, socket)
		wire, err := (game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 1, UIN: player.UIN, PlayerID: player.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: 12345}}).Encode()
		if err != nil {
			t.Fatal(err)
		}
		server.handleLegacyUDPControl(fixture.listener, "probe", "presence", fixture.listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), wire)
		recoveryTestRead(t, socket)
	}
	return fixture
}

func (fixture peerProbeFixture) control(t *testing.T, index int, packet game.PeerTransportPacket, from *net.UDPConn) {
	t.Helper()
	wire, err := game.SealPeerTransport(packet, fixture.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	fixture.server.handleLegacyUDPControl(fixture.listener, "probe", "direct-control", fixture.listener.LocalAddr().String(), from.LocalAddr().(*net.UDPAddr), wire)
}

func (fixture peerProbeFixture) hello(t *testing.T, index int, counter uint64) game.PeerTransportPacket {
	t.Helper()
	packet := game.PeerTransportPacket{Kind: game.PeerHello, Identity: fixture.ids[index], UIN: fixture.players[index].UIN, PlayerID: fixture.players[index].routingPlayerID(), Counter: counter, Payload: []byte{game.PeerProbeOnly}}
	fixture.control(t, index, packet, fixture.sockets[index])
	return packet
}

func (fixture peerProbeFixture) proof(t *testing.T, index, peer int, counter uint64, generation uint64, key [32]byte, local, remote [16]byte) {
	t.Helper()
	ack := game.PeerTransportPacket{Kind: game.PeerProbeAck, Identity: fixture.ids[peer], UIN: fixture.players[peer].UIN, PeerUIN: fixture.players[index].UIN,
		PlayerID: fixture.players[peer].routingPlayerID(), RoomID: 7, GameID: 77, Generation: generation, Counter: 1, Payload: append(append([]byte(nil), local[:]...), remote[:]...)}
	ackWire, err := game.SealPeerTransport(ack, key[:])
	if err != nil {
		t.Fatal(err)
	}
	proof := game.PeerTransportPacket{Kind: game.PeerProof, Identity: fixture.ids[index], UIN: fixture.players[index].UIN, PeerUIN: fixture.players[peer].UIN,
		PlayerID: fixture.players[index].routingPlayerID(), RoomID: 7, GameID: 77, Generation: generation, Counter: counter, Payload: ackWire}
	fixture.control(t, index, proof, fixture.sockets[index])
}

func TestPeerDirectProbeDoesNotOfferCompetitiveEightPlayerLinks(t *testing.T) {
	fixture := newPeerProbeFixture(t, 8, roomstate.GameTypeCompetitiveNoItem)
	fixture.hello(t, 0, 1)
	fixture.hello(t, 1, 1)
	for _, socket := range fixture.sockets[:2] {
		if err := socket.SetReadDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, _, err := socket.ReadFromUDP(make([]byte, 2048)); err == nil {
			t.Fatal("adventure-only direct probe offered a link in competitive")
		} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
			t.Fatal(err)
		}
	}
}

func TestPeerDirectProbeNeedsBothAuthenticatedConfirmationsAndKeepsOldRelay(t *testing.T) {
	for _, count := range []int{3, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			mode := roomstate.GameTypeAdventure
			if count > int(roomstate.AdventureMaxSeats) {
				mode = roomstate.GameTypeCompetitiveNoItem
			}
			fixture := newPeerProbeFixture(t, count, mode)
			fixture.hello(t, 0, 1)
			fixture.hello(t, 1, 1)
			hostPacket, hostOffer, err := game.DecryptDirectPeerOffer(recoveryTestRead(t, fixture.sockets[0]), fixture.keys[0])
			if err != nil {
				t.Fatal(err)
			}
			peerPacket, peerOffer, err := game.DecryptDirectPeerOffer(recoveryTestRead(t, fixture.sockets[1]), fixture.keys[1])
			if err != nil || hostPacket.Generation != peerPacket.Generation || hostOffer.Key != peerOffer.Key || hostOffer.LocalNonce != peerOffer.RemoteNonce || hostOffer.Identity != fixture.ids[1] {
				t.Fatal("bad pair offer", err)
			}
			link := fixture.server.peerDirectProbes.links[peerDirectPairKey{fixture.players[0].UIN, fixture.players[1].UIN}]
			fixture.proof(t, 0, 1, 2, hostPacket.Generation, hostOffer.Key, hostOffer.LocalNonce, hostOffer.RemoteNonce)
			if link.ready || !link.proved[0] || link.proved[1] {
				t.Fatal("one-way proof enabled candidate")
			}
			fixture.proof(t, 1, 0, 2, peerPacket.Generation, peerOffer.Key, peerOffer.LocalNonce, peerOffer.RemoteNonce)
			if !link.ready {
				t.Fatal("bilateral proof was not ready")
			}
			for index := range 2 {
				ready, err := game.OpenPeerTransport(recoveryTestRead(t, fixture.sockets[index]), fixture.keys[index])
				if err != nil || ready.Kind != game.PeerReady || !bytes.Equal(ready.Payload, []byte{game.PeerProbeOnly}) {
					t.Fatal("ready bypassed relay or not authenticated", ready, err)
				}
			}
			// One new peer plus old clients in the same room; READY does not
			// remove any native copy. Full original ACK/ciphertext reaches all.
			movement, err := (game.PlayerMove{PlayerID: 1, Entries: []game.PlayerMoveEntry{{PlayerID: 1}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{Index: 1,
				Package: game.GameplayDataPackage{PlayerID: 1, GameID: 77, Time: 100, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{DataID: uint32(game.PlayerMoveSchema), Sequence: 1, Time: 100, GameTime: 100, Data: movement}}}}}})
			if err != nil {
				t.Fatal(err)
			}
			packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: 2, UIN: fixture.players[0].UIN, PlayerID: 1, PacketNumber: 100}, Multicast: &game.LegacyUDPMulticastPayload{Data: body}}
			for _, player := range fixture.players[1:] {
				packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{UIN: player.UIN, PlayerID: player.routingPlayerID()})
			}
			wire, err := packet.Encode()
			if err != nil {
				t.Fatal(err)
			}
			fixture.server.handleLegacyUDPControl(fixture.listener, "probe", "native", fixture.listener.LocalAddr().String(), fixture.sockets[0].LocalAddr().(*net.UDPAddr), wire)
			for index := 1; index < count; index++ {
				assertRoomPeerRelayCopy(t, recoveryTestRead(t, fixture.sockets[index]), wire, uint16(index+1), false)
			}
		})
	}
}

func TestPeerDirectProbeRejectsCounterForgeryStaleMatchAndWrongPort(t *testing.T) {
	fixture := newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
	packet := fixture.hello(t, 0, 10)
	before := fixture.server.peerDirectProbes.caps[packet.UIN]
	wrongPort := listenRoomPeerUDPTest(t)
	defer wrongPort.Close()
	packet.Counter = 11
	fixture.control(t, 0, packet, wrongPort)
	if fixture.server.peerDirectProbes.caps[packet.UIN] != before || before.counter != 10 {
		t.Fatal("unauthenticated endpoint change installed")
	}
	packet.GameID = 76
	fixture.control(t, 0, packet, fixture.sockets[0])
	if before.counter != 10 {
		t.Fatal("old game counter poisoned current one")
	}
	before.touched = time.Now().Add(-time.Second)
	packet.GameID, packet.Counter = 77, 10
	fixture.control(t, 0, packet, fixture.sockets[0])
	if before.counter != 10 || len(fixture.server.peerDirectProbes.links) != 0 {
		t.Fatal("counter replay accepted")
	}
	fixture.players[0].adventureSecurity.Load().replay.Close()
	packet.Counter = 12
	fixture.control(t, 0, packet, fixture.sockets[0])
	if before.counter != 10 {
		t.Fatal("revoked login accepted")
	}
}

func TestPeerDirectProbeCompetitiveDisabledAndNoGameplayExtensionAccepted(t *testing.T) {
	fixture := newPeerProbeFixture(t, 3, roomstate.GameTypeCompetitiveNoItem)
	fixture.hello(t, 0, 1)
	if len(fixture.server.peerDirectProbes.caps) != 0 {
		t.Fatal("competitive/paused observer scope enabled")
	}
	fixture = newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
	fixture.server.config.EnableRoomPeerDirectProbe = false
	fixture.hello(t, 0, 1)
	if len(fixture.server.peerDirectProbes.caps) != 0 {
		t.Fatal("default/off option accepted extension")
	}
	fixture.server.config.EnableRoomPeerDirectProbe = true
	for _, kind := range []byte{game.PeerAudit, game.PeerAuditAck, game.PeerData, game.PeerRelayData, game.PeerCommit, game.PeerRecovery} {
		fixture.control(t, 0, game.PeerTransportPacket{Kind: kind, Identity: fixture.ids[0], UIN: fixture.players[0].UIN, PlayerID: 1, PeerUIN: fixture.players[1].UIN, RoomID: 7, GameID: 77, Generation: 1, Counter: 2, Payload: []byte{1}}, fixture.sockets[0])
	}
	if len(fixture.server.peerDirectProbes.caps) != 0 {
		t.Fatal("reserved gameplay extension enabled")
	}
}

func TestPeerDirectProbePeerInvalidationDoesNotReviveOldProof(t *testing.T) {
	for _, cause := range []string{"peer_stage", "peer_endpoint", "peer_departure", "host_departure"} {
		t.Run(cause, func(t *testing.T) {
			fixture := newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
			fixture.hello(t, 0, 1)
			fixture.hello(t, 1, 1)
			packet, offer, err := game.DecryptDirectPeerOffer(recoveryTestRead(t, fixture.sockets[0]), fixture.keys[0])
			if err != nil {
				t.Fatal(err)
			}
			peerPacket, peerOffer, err := game.DecryptDirectPeerOffer(recoveryTestRead(t, fixture.sockets[1]), fixture.keys[1])
			if err != nil {
				t.Fatal(err)
			}
			key := peerDirectPairKey{fixture.players[0].UIN, fixture.players[1].UIN}
			old := fixture.server.peerDirectProbes.links[key]
			if cause == "host_departure" {
				fixture.proof(t, 0, 1, 2, packet.Generation, offer.Key, offer.LocalNonce, offer.RemoteNonce)
			} else {
				fixture.proof(t, 1, 0, 2, peerPacket.Generation, peerOffer.Key, peerOffer.LocalNonce, peerOffer.RemoteNonce)
			}
			// A third healthy peer shares the same host but has its own lease.
			fixture.server.peerDirectProbes.caps[fixture.players[0].UIN].lastSent = time.Now().Add(-time.Second)
			fixture.hello(t, 2, 1)
			thirdKey := peerDirectPairKey{fixture.players[0].UIN, fixture.players[2].UIN}
			healthy := fixture.server.peerDirectProbes.links[thirdKey]
			if healthy == nil {
				t.Fatal("missing independent peer")
			}
			switch cause {
			case "peer_stage":
				fixture.players[1].mu.Lock()
				fixture.players[1].CurrentStageGameID = 78
				fixture.players[1].mu.Unlock()
			case "peer_endpoint":
				fixture.server.roomPeerUDPMu.Lock()
				value := fixture.server.roomPeerUDPPresence[fixture.players[1].UIN]
				address := *value.Address
				address.Port++
				value.Address = &address
				fixture.server.roomPeerUDPPresence[fixture.players[1].UIN] = value
				fixture.server.roomPeerUDPMu.Unlock()
			case "peer_departure", "host_departure":
				state, _ := fixture.server.worldState().Room(7)
				player := uint16(2)
				if cause == "host_departure" {
					player = 1
				}
				if _, err := state.Leave(player, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			}
			if cause == "host_departure" {
				fixture.proof(t, 1, 0, 2, peerPacket.Generation, peerOffer.Key, peerOffer.LocalNonce, peerOffer.RemoteNonce)
			} else {
				fixture.proof(t, 0, 1, 2, packet.Generation, offer.Key, offer.LocalNonce, offer.RemoteNonce)
			}
			if old.ready {
				t.Fatal("old proof revived invalidated candidate")
			}
			if cause != "host_departure" && fixture.server.peerDirectProbes.links[thirdKey] != healthy {
				t.Fatal("healthy peer lease replaced")
			}
		})
	}
}

func TestPeerDirectProbeConcurrentStageProjectionUsesSessionLock(t *testing.T) {
	fixture := newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
	stop := make(chan struct{})
	var worker sync.WaitGroup
	worker.Add(1)
	go func() {
		defer worker.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			fixture.players[0].mu.Lock()
			if fixture.players[0].CurrentStageGameID == 77 {
				fixture.players[0].CurrentStageGameID = 78
			} else {
				fixture.players[0].CurrentStageGameID = 77
			}
			fixture.players[0].mu.Unlock()
		}
	}()
	defer func() { close(stop); worker.Wait() }()
	for counter := uint64(1); counter <= 50; counter++ {
		fixture.hello(t, 0, counter)
	}
}
