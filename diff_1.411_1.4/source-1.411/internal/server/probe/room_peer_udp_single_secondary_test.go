package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestUDPRecoveryOnlyOneSecondaryChangesPort(t *testing.T) {
	for _, migratingIndex := range []int{1, 2} {
		t.Run(fmt.Sprintf("secondary_%d", migratingIndex), func(t *testing.T) {
			server, host, first := newRoomPeerUDPTestServer(t)
			connection, client := net.Pipe()
			t.Cleanup(func() { connection.Close(); client.Close() })
			go io.Copy(io.Discard, client)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID, profile.GameInfo.RoleID = 3, 9
			second := &connectionSession{UIN: 1_000_003, Profile: profile, connection: connection, remoteAddress: "127.0.0.1:41003"}
			if err := server.worldState().EnterLobby(second.UIN, profile); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().JoinRoom(second.UIN, profile, 7, profile.GameInfo.RoleID, 3); err != nil {
				t.Fatal(err)
			}
			second.setRoomID(7)
			second.setUIN(second.UIN)
			second.worldUIN = second.UIN
			second.liveRoomID.Store(7)
			server.liveSessions[connection] = second
			players := []*connectionSession{host, first, second}
			listener, replacement := listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
			t.Cleanup(func() { listener.Close(); replacement.Close() })
			sockets := []*net.UDPConn{listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)}
			for _, socket := range sockets {
				t.Cleanup(func() { socket.Close() })
			}
			var migratingKey []byte
			var migratingIdentity [16]byte
			for i, player := range players {
				key, identity := recoveryTestSecurity(t, player)
				if i == migratingIndex {
					migratingKey, migratingIdentity = key, identity
				}
				presence := game.LegacyUDPControlPacket{
					Header:   game.LegacyUDPControlHeader{Type: 1, UIN: player.UIN, PlayerID: player.routingPlayerID(), PacketNumber: 10},
					Presence: &game.LegacyUDPEndpoint{Port: 12345},
				}
				data, err := presence.Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "initial", listener.LocalAddr().String(), sockets[i].LocalAddr().(*net.UDPAddr), data)
				recoveryTestRead(t, sockets[i])
			}
			packet := func(index int, sequence uint32) game.LegacyUDPControlPacket {
				p := game.LegacyUDPControlPacket{
					Header:    game.LegacyUDPControlHeader{Type: 2, UIN: players[index].UIN, PlayerID: players[index].routingPlayerID(), PacketNumber: sequence},
					Multicast: &game.LegacyUDPMulticastPayload{Data: []byte{1, 2, 3, 4}},
				}
				for i, player := range players {
					if i != index {
						p.Multicast.Targets = append(p.Multicast.Targets, game.LegacyUDPMulticastTarget{UIN: player.UIN, PlayerID: player.routingPlayerID()})
					}
				}
				return p
			}
			send := func(index int, source *net.UDPConn, sequence uint32) []byte {
				t.Helper()
				data, err := packet(index, sequence).Encode()
				if err != nil {
					t.Fatal(err)
				}
				server.handleLegacyUDPControl(listener, "game-udp", "gameplay", listener.LocalAddr().String(), source.LocalAddr().(*net.UDPAddr), data)
				return data
			}
			expect := func(socket *net.UDPConn, want []byte) {
				t.Helper()
				for i, client := range sockets {
					if client == socket {
						assertRoomPeerRelayCopy(t, recoveryTestRead(t, socket), want, players[i].routingPlayerID(), false)
						return
					}
				}
				t.Fatal("unknown test socket")
			}
			// Before recovery, only the migrated secondary loses inbound updates;
			// the same host multicast still reaches the other secondary normally.
			native := send(0, sockets[0], 11)
			expect(sockets[1], native)
			expect(sockets[2], native)
			if _, _, _, _, err := server.resolveLegacyUDPMulticastTargets(packet(migratingIndex, 11), replacement.LocalAddr().(*net.UDPAddr)); err == nil {
				t.Fatal("new source was accepted before authenticated recovery")
			}
			beforeSequence, err := json.Marshal(server.roomPeerUDPSequences)
			if err != nil {
				t.Fatal(err)
			}
			beforeEndpoints := make(map[uint32]roomPeerUDPEndpoint)
			for uin, endpoint := range server.roomPeerUDPPresence {
				beforeEndpoints[uin] = endpoint
			}
			migrating := players[migratingIndex]
			confirm := recoveryTestExchange(t, server, listener, replacement, migrating, migratingKey, migratingIdentity, 1)
			afterSequence, err := json.Marshal(server.roomPeerUDPSequences)
			if err != nil || !bytes.Equal(beforeSequence, afterSequence) {
				t.Fatal("one secondary's NAT recovery changed gameplay sequences")
			}
			for _, player := range players {
				if player != migrating && !reflect.DeepEqual(beforeEndpoints[player.UIN], server.roomPeerUDPPresence[player.UIN]) {
					t.Fatalf("one secondary's recovery changed healthy UIN %d", player.UIN)
				}
			}
			oldSocket := sockets[migratingIndex]
			sockets[migratingIndex] = replacement
			// Actual loopback UDP delivery in all three directions, not just table
			// inspection: host, recovered secondary and unaffected secondary.
			for i, socket := range sockets {
				data := send(i, socket, 12)
				for j, target := range sockets {
					if i != j {
						expect(target, data)
					}
				}
			}
			server.handleLegacyUDPControl(listener, "game-udp", "replayed-confirm", listener.LocalAddr().String(), oldSocket.LocalAddr().(*net.UDPAddr), confirm)
			if _, _, _, _, err := server.resolveLegacyUDPMulticastTargets(packet(migratingIndex, 13), oldSocket.LocalAddr().(*net.UDPAddr)); err == nil {
				t.Fatal("old source regained ownership")
			}
			if server.roomPeerUDPPresence[migrating.UIN].Address.String() != replacement.LocalAddr().String() {
				t.Fatal("replayed confirmation rolled back recovered endpoint")
			}
			oldSocket.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			if _, _, err := oldSocket.ReadFromUDP(make([]byte, 2048)); err == nil {
				t.Fatal("gameplay was still sent to the stale secondary port")
			}
		})
	}
}
