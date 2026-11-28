package probe

import (
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// One shared relay with 400 registered peers, not 50 independent servers.
// Outbound delivery uses real loopback UDP; ingress is dispatched in-process.
// This validates routing/accounting under load, not Internet capacity or NAT.
func TestRoomPeerBandwidth400RegisteredPeers(t *testing.T) {
	server := &Server{liveSessions: make(map[net.Conn]*connectionSession), logWriter: io.Discard}
	listener := listenRoomPeerUDPTest(t)
	t.Cleanup(func() { listener.Close() })
	const rooms, players, rounds = 50, 8, 4
	type room struct {
		clients  [players]*net.UDPConn
		sessions [players]*connectionSession
		packets  [players]game.LegacyUDPControlPacket
	}
	groups := make([]room, rooms)
	for ri := range groups {
		r := &groups[ri]
		roomID := uint16(ri + 21)
		for pi := range players {
			connection, client := net.Pipe()
			t.Cleanup(func() { connection.Close(); client.Close() })
			go io.Copy(io.Discard, client)
			profile := game.DefaultPlayerProfile()
			profile.PlayerID = uint16(pi + 1)
			session := &connectionSession{UIN: uint32(2_000_000 + ri*players + pi), Profile: profile,
				connection: connection, remoteAddress: "127.0.0.1:41000"}
			if pi == 0 {
				if err := server.createSessionRoom(session, roomID, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := server.worldState().EnterLobby(session.UIN, profile); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().JoinRoom(session.UIN, profile, roomID, profile.GameInfo.RoleID, 1); err != nil {
					t.Fatal(err)
				}
			}
			session.setRoomID(roomID)
			session.setUIN(session.UIN)
			session.worldUIN = session.UIN
			session.CurrentGameID, session.CurrentStageGameID = 77, 77
			server.liveSessions[connection] = session
			r.sessions[pi] = session
			socket := listenRoomPeerUDPTest(t)
			t.Cleanup(func() { socket.Close() })
			r.clients[pi] = socket
			presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType,
				UIN: session.UIN, PlayerID: profile.PlayerID}, Presence: &game.LegacyUDPEndpoint{Port: uint16(socket.LocalAddr().(*net.UDPAddr).Port)}}
			data, err := presence.Encode()
			if err != nil {
				t.Fatal(err)
			}
			server.handleLegacyUDPControl(listener, "load", "presence", listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), data)
			expectLegacyUDPPresenceObserved(t, socket, listener, presence)
		}
		for sender, session := range r.sessions {
			movement, err := (game.PlayerMove{PlayerID: session.routingPlayerID(), Entries: []game.PlayerMoveEntry{{
				PlayerID: session.routingPlayerID(), Move: game.PlayerMoveSequence{Sequence: 1, TimeStamp: 100,
					CurrentPosX: 120, CurrentPosY: 180, EndPosX: 150, EndPosY: 180, WalkAndDirection: 0x10, Speed: 5},
			}}}).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			body, err := game.EncodeQQTPPPGameplayBatch(game.GameplayBatch{GameID: 77, Entries: []game.GameplayBatchEntry{{
				Index: 1, Package: game.GameplayDataPackage{PlayerID: session.routingPlayerID(), GameID: 77,
					Time: 100, MessageIndexes: []uint32{1}, Messages: []game.BattleMessageData{{Time: 100,
						DataID: uint32(game.PlayerMoveSchema), Sequence: 1, GameTime: 100, Data: movement}}},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType,
				UIN: session.UIN, PlayerID: session.routingPlayerID()}, Multicast: &game.LegacyUDPMulticastPayload{Data: body}}
			for other, peer := range r.sessions {
				if other != sender {
					packet.Multicast.Targets = append(packet.Multicast.Targets, game.LegacyUDPMulticastTarget{PlayerID: peer.routingPlayerID(), UIN: peer.UIN})
				}
			}
			r.packets[sender] = packet
		}
	}
	t.Run("concurrent_rooms", func(t *testing.T) {
		for ri := range groups {
			t.Run(fmt.Sprint(ri), func(t *testing.T) {
				t.Parallel()
				r := &groups[ri]
				for round := range rounds {
					for sender, socket := range r.clients {
						packet := r.packets[sender]
						packet.Header.PacketNumber = uint32(100 + round)
						data, err := packet.Encode()
						if err != nil {
							t.Fatal(err)
						}
						server.handleLegacyUDPControl(listener, "load", "movement", listener.LocalAddr().String(), socket.LocalAddr().(*net.UDPAddr), data)
						for recipient, peer := range r.clients {
							if recipient != sender {
								assertRoomPeerRelayCopy(t, recoveryTestRead(t, peer), data, r.sessions[recipient].routingPlayerID(), false)
							}
						}
					}
				}
			})
		}
	})
	report, ok := server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
	const copies = rooms * players * rounds * (players - 1)
	if !ok || report.SourceDatagrams != rooms*players*rounds || report.Datagrams != copies ||
		report.CompactedDatagrams != copies || report.RouteBytesSaved != copies*36 || report.WriteErrors != 0 {
		t.Fatalf("lost or miscounted relay copy with 400 registered peers: %+v", report)
	}
	t.Logf("400 registered peers, %d real UDP deliveries, %d redundant route bytes saved", report.Datagrams, report.RouteBytesSaved)
}
