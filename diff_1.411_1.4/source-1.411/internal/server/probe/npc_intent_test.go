package probe

import (
	"encoding/binary"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func newNPCIntentFixture(t *testing.T) peerProbeFixture {
	t.Helper()
	f := newPeerProbeFixture(t, 3, roomstate.GameTypeAdventure)
	participants := make([]match.AdventureParticipant, 0, len(f.players))
	for _, player := range f.players {
		participants = append(participants, match.AdventureParticipant{PlayerID: player.routingPlayerID(), UIN: player.UIN, TeamID: 1})
	}
	battle, err := match.NewAdventureBattle(77, 1649, 1, participants)
	if err != nil {
		t.Fatal(err)
	}
	f.server.battleMu.Lock()
	if f.server.battles == nil {
		f.server.battles = make(map[uint32]*match.AdventureBattle)
	}
	f.server.battles[77] = battle
	f.server.battleMu.Unlock()
	f.server.config.EnableNPCIntent = true
	return f
}

func npcSnapshotPayload() []byte {
	b := make([]byte, 40)
	binary.BigEndian.PutUint32(b, 1000)
	binary.BigEndian.PutUint32(b[4:], 1)
	binary.BigEndian.PutUint16(b[8:], 1)
	r := b[12:]
	binary.BigEndian.PutUint16(r, 20001)
	r[2] = 3
	binary.BigEndian.PutUint32(r[4:], 1)
	binary.BigEndian.PutUint32(r[8:], 1)
	binary.BigEndian.PutUint32(r[12:], 100*1024)
	binary.BigEndian.PutUint32(r[16:], 100*1024)
	r[20] = 7
	r[21] = 2
	binary.BigEndian.PutUint32(r[24:], 160*1024)
	return b
}
func npcControl(t *testing.T, f peerProbeFixture, index int, p game.PeerTransportPacket, from *net.UDPConn) {
	t.Helper()
	wire, err := game.SealNPCIntent(p, f.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	if !f.server.handleLegacyUDPControl(f.listener, "npc", "npc-local", f.listener.LocalAddr().String(), from.LocalAddr().(*net.UDPAddr), wire) {
		t.Fatal("extension leaked into native decoder")
	}
}
func npcHello(t *testing.T, f peerProbeFixture, index int) game.PeerTransportPacket {
	return npcHelloAs(t, f, index, 1, 0)
}
func npcHelloAs(t *testing.T, f peerProbeFixture, index int, counter uint64, hostIndex int) game.PeerTransportPacket {
	t.Helper()
	p := game.PeerTransportPacket{Kind: game.NPCIntentHello, Identity: f.ids[index], UIN: f.players[index].UIN, PlayerID: f.players[index].routingPlayerID(), GameID: 77, Counter: counter, Payload: make([]byte, 8)}
	binary.BigEndian.PutUint64(p.Payload, uint64(index+101))
	npcControl(t, f, index, p, f.sockets[index])
	b, err := game.OpenNPCIntent(recoveryTestRead(t, f.sockets[index]), f.keys[index])
	if err != nil {
		t.Fatal(err)
	}
	if b.Kind != game.NPCIntentBind || b.PeerUIN != f.players[hostIndex].UIN || b.Generation == 0 || b.RoomID != 7 || b.GameID != 77 || binary.BigEndian.Uint64(b.Payload) != uint64(index+101) {
		t.Fatal("incorrect binding")
	}
	return b
}
func npcNoPacket(t *testing.T, c *net.UDPConn) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(15 * time.Millisecond))
	if _, _, err := c.ReadFromUDP(make([]byte, 1200)); err == nil {
		t.Fatal("rejected sideband was forwarded")
	} else if e, ok := err.(net.Error); !ok || !e.Timeout() {
		t.Fatal(err)
	}
}
func TestNPCIntentOnlyCurrentHostAndOptedInRecipients(t *testing.T) {
	f := newNPCIntentFixture(t)
	state, _ := f.server.worldState().Room(7)
	before := state.Snapshot()
	host := npcHello(t, f, 0)
	peer := npcHello(t, f, 1)
	if host.Generation != peer.Generation {
		t.Fatal("room epoch differs")
	}
	p := game.PeerTransportPacket{Kind: game.NPCIntentSnapshot, Identity: f.ids[0], UIN: f.players[0].UIN, PlayerID: 1, RoomID: 7, GameID: 77, Generation: host.Generation, Counter: 2, Payload: npcSnapshotPayload()}
	npcControl(t, f, 0, p, f.sockets[0])
	got, err := game.OpenNPCIntent(recoveryTestRead(t, f.sockets[1]), f.keys[1])
	if err != nil || got.PeerUIN != p.UIN || !reflect.DeepEqual(got.Payload, p.Payload) {
		t.Fatal("authenticated relay", err)
	}
	npcNoPacket(t, f.sockets[2])
	npcNoPacket(t, f.sockets[0])
	if !reflect.DeepEqual(before, state.Snapshot()) {
		t.Fatal("presentation sideband mutated room state")
	}
	npcControl(t, f, 0, p, f.sockets[0])
	npcNoPacket(t, f.sockets[1])
	p.Counter = 3
	p.Generation++
	npcControl(t, f, 0, p, f.sockets[0])
	npcNoPacket(t, f.sockets[1])
	p.Generation--
	p.GameID = 78
	npcControl(t, f, 0, p, f.sockets[0])
	npcNoPacket(t, f.sockets[1])
	p.GameID = 77
	p.Identity = f.ids[1]
	p.UIN = f.players[1].UIN
	p.PlayerID = 2
	npcControl(t, f, 1, p, f.sockets[1])
	npcNoPacket(t, f.sockets[0])
	f.server.config.EnableNPCIntent = false
	p.Identity = f.ids[0]
	p.UIN = f.players[0].UIN
	p.PlayerID = 1
	npcControl(t, f, 0, p, f.sockets[0])
	npcNoPacket(t, f.sockets[1])
}
func TestNPCIntentRevokesStalePeersAndDoesNotWaitForBusySession(t *testing.T) {
	for _, cause := range []string{"peer_leave", "peer_stage", "peer_socket", "peer_login", "host_leave", "busy_peer"} {
		t.Run(cause, func(t *testing.T) {
			f := newNPCIntentFixture(t)
			host := npcHello(t, f, 0)
			npcHello(t, f, 1)
			switch cause {
			case "peer_leave":
				state, _ := f.server.worldState().Room(7)
				if _, err := state.Leave(2, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "host_leave":
				state, _ := f.server.worldState().Room(7)
				if _, err := state.Leave(1, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "peer_stage":
				f.players[1].mu.Lock()
				f.players[1].CurrentStageGameID = 78
				f.players[1].mu.Unlock()
			case "peer_socket":
				f.server.roomPeerUDPMu.Lock()
				ep := f.server.roomPeerUDPPresence[f.players[1].UIN]
				address := *ep.Address
				address.Port++
				ep.Address = &address
				f.server.roomPeerUDPPresence[f.players[1].UIN] = ep
				f.server.roomPeerUDPMu.Unlock()
			case "peer_login":
				f.players[1].adventureSecurity.Store(nil)
			case "busy_peer":
				f.players[1].mu.Lock()
				defer f.players[1].mu.Unlock()
			}
			p := game.PeerTransportPacket{Kind: game.NPCIntentSnapshot, Identity: f.ids[0], UIN: f.players[0].UIN, PlayerID: 1, RoomID: 7, GameID: 77, Generation: host.Generation, Counter: 2, Payload: npcSnapshotPayload()}
			done := make(chan struct{})
			go func() { npcControl(t, f, 0, p, f.sockets[0]); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Fatal("optional protocol blocks behind session lock")
			}
			npcNoPacket(t, f.sockets[1])
		})
	}
}

func TestNPCIntentFollowsBattleArbitratorInsteadOfStaleRoomOwner(t *testing.T) {
	f := newNPCIntentFixture(t)
	old := npcHello(t, f, 0)
	npcHello(t, f, 1)
	npcHello(t, f, 2)
	battle, err := f.server.adventureBattle(77)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = battle.RemoveParticipant(1, match.AdventureDepartureLeftMatch); err != nil {
		t.Fatal(err)
	}
	state, _ := f.server.worldState().Room(7)
	if state.Snapshot().OwnerID != 1 || battle.ArbitratorPlayerID() != 2 {
		t.Fatal("fixture did not separate room owner from scene arbitrator")
	}
	p := game.PeerTransportPacket{Kind: game.NPCIntentSnapshot, Identity: f.ids[0], UIN: f.players[0].UIN, PlayerID: 1, RoomID: 7, GameID: 77, Generation: old.Generation, Counter: 2, Payload: npcSnapshotPayload()}
	npcControl(t, f, 0, p, f.sockets[0])
	npcNoPacket(t, f.sockets[1])
	npcNoPacket(t, f.sockets[2])
	host := npcHelloAs(t, f, 1, 2, 1)
	peer := npcHelloAs(t, f, 2, 2, 1)
	if host.Generation == old.Generation || peer.Generation != host.Generation {
		t.Fatal("handover reused the old source's epoch")
	}
	p.Identity, p.UIN, p.PlayerID, p.Counter = f.ids[1], f.players[1].UIN, 2, 3
	npcControl(t, f, 1, p, f.sockets[1]) // new source, stale epoch
	npcNoPacket(t, f.sockets[2])
	p.Generation, p.Counter = host.Generation, 4
	npcControl(t, f, 1, p, f.sockets[1])
	got, err := game.OpenNPCIntent(recoveryTestRead(t, f.sockets[2]), f.keys[2])
	if err != nil || got.PeerUIN != f.players[1].UIN || got.Generation != host.Generation {
		t.Fatal("new arbitrator did not resume after handover", err)
	}
	npcNoPacket(t, f.sockets[0]) // old capability is not silently rebound
}
