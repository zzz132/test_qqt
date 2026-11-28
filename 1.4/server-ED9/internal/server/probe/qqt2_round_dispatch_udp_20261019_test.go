package probe

// Ordinary integration regression, not a native-client or public-NAT soak.
// Two pre-authenticated in-memory sessions retain their net.Pipes, loopback
// sockets and room across sixteen real Go Ready/Start/settlement dispatches.
// Unlike the older two-round ACK fixture, this test never assigns a session's
// CurrentGameID/CurrentStageGameID or writes the sequence/presence maps.
// Successful server-side net.Pipe writes are recorded and decoded below; the
// client ends are drained by the common fixture, not by a game executable.

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

type roundDispatchWrittenConn struct {
	net.Conn
	mu     sync.Mutex
	stream []byte
	writes int
}

func (connection *roundDispatchWrittenConn) Write(data []byte) (int, error) {
	n, err := connection.Conn.Write(data)
	if n > 0 && n <= len(data) {
		connection.mu.Lock()
		connection.stream = append(connection.stream, data[:n]...)
		connection.writes++
		connection.mu.Unlock()
	}
	return n, err
}

func (connection *roundDispatchWrittenConn) snapshot() ([]byte, int) {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	return append([]byte(nil), connection.stream...), connection.writes
}

func TestQQT2SixteenRoundTCPDispatchQueuedUDP(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		name := "retained_presence"
		if refresh {
			name = "same_socket_type1_refresh"
		}
		t.Run(name, func(t *testing.T) {
			forward, reverse, written := newRoundDispatchUDPFixture(t)
			server, owner, peer := forward.server, forward.actor, forward.peer
			forward.register(owner, forward.actorUDP)
			forward.register(peer, forward.peerUDP)
			room, err := server.sessionRoom(owner)
			if err != nil {
				t.Fatal("FIXTURE_ERROR: room lookup:", err)
			}
			settings := room.Snapshot().Settings
			settings.Map, settings.CompetitiveMode = roomstate.FixedMapSelection(1210), 6
			if _, err = room.UpdateMatchSettings(owner.routingPlayerID(), settings); err != nil {
				t.Fatal("FIXTURE_ERROR: select pinned Hero map:", err)
			}
			config := ListenerConfig{Name: "round-dispatch", Response: ResponseConfig{
				QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true,
			}}
			var previous [2][]byte
			seen := make(map[uint32]bool)
			for round := 1; round <= 16; round++ {
				if refresh {
					forward.register(owner, forward.actorUDP)
					forward.register(peer, forward.peerUDP)
				}
				readyBody := binary.BigEndian.AppendUint32(nil, peer.UIN)
				readyBody = binary.BigEndian.AppendUint32(readyBody, uint32(round))
				ready := testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, peer.UIN, readyBody)
				roundDispatchTCP(t, server, peer, config, ready)
				startBody := binary.BigEndian.AppendUint32(nil, owner.UIN)
				startBody = binary.BigEndian.AppendUint32(startBody, uint32(round))
				start := testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 7, owner.UIN, startBody)
				roundDispatchTCP(t, server, owner, config, start)
				gameID := room.Snapshot().ActiveGameID
				if gameID == 0 || seen[gameID] || room.Snapshot().Phase != roomstate.PhaseInMatch {
					t.Fatalf("BUSINESS_FAIL: round=%d did not create a distinct live game: %+v", round, room.Snapshot())
				}
				seen[gameID] = true
				for _, session := range []*connectionSession{owner, peer} {
					session.mu.Lock()
					current, stage, mapID := session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID
					session.mu.Unlock()
					if current != gameID || stage != gameID || mapID != 1210 {
						t.Fatalf("BUSINESS_FAIL: round=%d session=%d projection current=%d stage=%d map=%d want game=%d", round, session.UIN, current, stage, mapID, gameID)
					}
				}
				for _, connection := range written {
					roundDispatchWaitTCP(t, connection, gameID, round, round-1)
				}
				battle, err := server.competitiveBattle(gameID)
				if err != nil || !battle.UsesSculptureObjective() {
					t.Fatal("FIXTURE_ERROR: actual start did not select pinned Hero rule:", err)
				}
				for direction, f := range []*deliveryACKIngressFixture{forward, reverse} {
					before := f.sequence()
					ack := deliveryACKEncrypt(t, []byte{0, byte(gameID), 0x12, 0x34, 0x13, 0x57, 0xa5})
					label := fmt.Sprintf("round_%02d_direction_%d", round, direction)
					f.expectRelay(label+"_first_ack", f.exchange(label+"_first_ack", f.packet(1, ack)), f.packet(before.OutputHighWater+1, ack))
					afterACK := f.sequence()
					wantACK := before
					wantACK.OutputHighWater++
					if !reflect.DeepEqual(wantACK, afterACK) {
						t.Fatalf("BUSINESS_FAIL: first ACK changed data identity round=%d direction=%d before=%+v after=%+v", round, direction, before, afterACK)
					}
					if previous[direction] != nil {
						old := f.exchange(label+"_old_full_game", f.packet(2, previous[direction]))
						if !old.rejected || old.kind != roomPeerUDPRejectStaleMatch || !reflect.DeepEqual(afterACK, f.sequence()) {
							t.Fatalf("BUSINESS_FAIL: stale game affected new anchor round=%d direction=%d rejected=%t kind=%d", round, direction, old.rejected, old.kind)
						}
					}
					body := deliveryACKGameplay(t, f.actor.routingPlayerID(), gameID)
					input := f.packet(1, body)
					output := f.packet(afterACK.OutputHighWater+1, body)
					f.expectRelay(label+"_current_data", f.exchange(label+"_current_data", input), output)
					anchored := f.sequence()
					wantGeneration := before.Generation
					if before.GameID != 0 {
						wantGeneration++
					}
					if anchored.GameID != gameID || anchored.Generation != wantGeneration || !anchored.NativeInitialized ||
						anchored.NativePacket != 1 || anchored.OutputPacket != afterACK.OutputHighWater+1 ||
						anchored.OutputHighWater != afterACK.OutputHighWater+1 || len(anchored.Recent) != 1 ||
						anchored.Recent[1] != anchored.OutputPacket || !reflect.DeepEqual(anchored.RecentOrder, []uint32{1}) {
						t.Fatalf("BUSINESS_FAIL: current game did not own sole new native mapping round=%d direction=%d state=%+v", round, direction, anchored)
					}
					f.expectRelay(label+"_retry", f.exchange(label+"_retry", input), output)
					if !reflect.DeepEqual(anchored, f.sequence()) {
						t.Fatalf("BUSINESS_FAIL: retry changed sequence state round=%d direction=%d", round, direction)
					}
					previous[direction] = body
				}
				// Complete a real registered battle through the ordinary TCP fast
				// dispatcher and its original-room after-unlock settlement callback.
				// Fast is the accounting mirror; it must not create extra Type-2s.
				sequence := uint32(0)
				for piece := 0; piece < 4; piece++ {
					for _, pickup := range []bool{true, false} {
						sequence++
						packet := encodeAdventurePickupFastTest(t, owner.UIN, peer.routingPlayerID(),
							qqt4HeroPackage(t, owner.routingPlayerID(), gameID, sequence, qqt4HeroAction(1, piece, pickup), pickup))
						roundDispatchTCP(t, server, owner, config, packet)
					}
				}
				resolution, concluded := battle.ConcludedResolution()
				if !concluded || resolution.WinnerTeamID != 1 {
					t.Fatalf("BUSINESS_FAIL: round=%d did not conclude correct winner: %+v", round, resolution)
				}
				qqt4AssertHeroPreparing(t, server, owner, peer)
				if _, err := server.competitiveBattle(gameID); err == nil {
					t.Fatalf("BUSINESS_FAIL: round=%d completed battle remained registered", round)
				}
				for _, connection := range written {
					roundDispatchWaitTCP(t, connection, gameID, round, round)
				}
				server.roomPeerUDPMu.Lock()
				presence, sequences := len(server.roomPeerUDPPresence), len(server.roomPeerUDPSequences)
				server.roomPeerUDPMu.Unlock()
				if presence != 2 || sequences != 2 {
					t.Fatalf("BUSINESS_FAIL: round=%d ordinary maps grew: presence=%d sequences=%d", round, presence, sequences)
				}
				t.Logf("ROUND_COMPLETE round=%d game=%d winner=1 actual_game_begin_each=%d actual_game_over_each=%d presence_entries=%d sequence_entries=%d", round, gameID, round, round, presence, sequences)
			}
			for _, socket := range []*net.UDPConn{forward.actorUDP, forward.peerUDP} {
				_ = socket.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
				buffer := make([]byte, 4096)
				if n, _, err := socket.ReadFromUDP(buffer); err == nil {
					t.Fatalf("BUSINESS_FAIL: extra buffered datagram after all expected reads, len=%d wire=%x", n, buffer[:n])
				} else if networkError, ok := err.(net.Error); !ok || !networkError.Timeout() {
					t.Fatal("FIXTURE_ERROR: final tail read:", err)
				}
			}
			wantSent := uint64(2 + 2*(3*16+15))
			if refresh {
				wantSent += 2 * 16
			}
			if forward.sent+reverse.sent != wantSent || server.connection.Load() != wantSent ||
				forward.peerReads != 1+3*16+uint64(btoiRoundDispatch(refresh)*16) || reverse.peerReads != 3*16 {
				t.Fatalf("FIXTURE_INCOMPLETE: actual counts sent=%d ingress=%d forward_reads=%d reverse_reads=%d expected_sent=%d", forward.sent+reverse.sent, server.connection.Load(), forward.peerReads, reverse.peerReads, wantSent)
			}
			t.Logf("ACTUAL_MULTIROUND rounds=16 directions=2 sent=%d ingress_callbacks=%d actor_client_reads=%d peer_client_reads=%d real_game_client_matches=0", wantSent, server.connection.Load(), forward.actorReads+reverse.peerReads, forward.peerReads+reverse.actorReads)
		})
	}
}

func btoiRoundDispatch(value bool) int {
	if value {
		return 1
	}
	return 0
}

func newRoundDispatchUDPFixture(t *testing.T) (*deliveryACKIngressFixture, *deliveryACKIngressFixture, [2]*roundDispatchWrittenConn) {
	t.Helper()
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		root = filepath.Join("..", "..", "..", "client", "original")
		if _, err := os.Stat(filepath.Join(root, "map", "sculpture10_8.map")); os.IsNotExist(err) {
			t.Skip("set QQT_TEST_CLIENT_ROOT to run sixteen-round dispatch with pinned Hero resources")
		}
	}
	asset, err := os.ReadFile(filepath.Join(root, "map", "sculpture10_8.map"))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(asset)) != "065d5301ce68e4b4ae8b69d9be023f36c86eb5c259b9476471c19e3734d292c6" {
		t.Fatal("FIXTURE_ERROR: pinned Hero asset unavailable or changed:", err)
	}
	catalog, err := mapdata.LoadCatalog(root)
	if err != nil {
		t.Fatal("FIXTURE_ERROR: catalog:", err)
	}
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, roomstate.GameTypeCompetitiveNoItem)
	server.serverLifecycle = newServerLifecycle()
	server.mapCatalog = catalog
	server.config.MaxPacketSize = 4096
	server.config.EnableGameplayCompatibilityMode = true
	server.config.DisableUDPReceiveQueue = false
	var written [2]*roundDispatchWrittenConn
	for index, session := range []*connectionSession{owner, peer} {
		previous := session.connection
		written[index] = &roundDispatchWrittenConn{Conn: previous}
		delete(server.liveSessions, previous)
		session.connection = written[index]
		server.liveSessions[session.connection] = session
		session.connectionID = fmt.Sprintf("round-dispatch-player-%d", index+1)
	}
	forward := &deliveryACKIngressFixture{t: t, server: server, actor: owner, peer: peer,
		listener: listenRoomPeerUDPTest(t), actorUDP: listenRoomPeerUDPTest(t), peerUDP: listenRoomPeerUDPTest(t)}
	reverse := &deliveryACKIngressFixture{t: t, server: server, actor: peer, peer: owner,
		listener: forward.listener, actorUDP: forward.peerUDP, peerUDP: forward.actorUDP}
	ctx, cancel := context.WithCancel(t.Context())
	server.wg.Add(1)
	go server.serveUDP(ctx, forward.listener, ListenerConfig{Name: "round-dispatch-queued-udp"})
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		server.mu.Unlock()
		server.roomReadyTimeouts.close()
		server.roomLobbyPushes.close()
		server.roomLobbyCache.close()
		cancel()
		_ = forward.listener.Close()
		close(server.done)
		_ = forward.actorUDP.Close()
		_ = forward.peerUDP.Close()
		server.stopTCP(owner.connection)
		server.stopTCP(peer.connection)
		server.wg.Wait()
		server.roomActors.close()
		for index, connection := range written {
			stream, writes := connection.snapshot()
			t.Logf("ACTUAL_TCP_WRITES player=%d writes=%d bytes=%d", index+1, writes, len(stream))
		}
	})
	t.Logf("OWN_LOOPBACK listener=%s owner=%s peer=%s mode=queued; TCP=drained_net.Pipe; account_store=nil", forward.listener.LocalAddr(), forward.actorUDP.LocalAddr(), forward.peerUDP.LocalAddr())
	return forward, reverse, written
}

func roundDispatchTCP(t *testing.T, server *Server, session *connectionSession, config ListenerConfig, packet []byte) {
	t.Helper()
	if !server.handleTCPMessage(session.connection, config, session, session.connectionID, "local", session.remoteAddress, packet) {
		t.Fatal("BUSINESS_FAIL: ordinary TCP dispatcher closed retained synthetic session")
	}
}

func roundDispatchWaitTCP(t *testing.T, connection *roundDispatchWrittenConn, currentGame uint32, wantBegins, wantEnds int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stream, _ := connection.snapshot()
		begins, ends, sawCurrent, partial := 0, 0, false, false
		for len(stream) > 0 {
			if len(stream) < 4 {
				partial = true
				break
			}
			length := int(binary.BigEndian.Uint32(stream[:4]))
			if length < 4 || length > 1<<20 {
				t.Fatalf("BUSINESS_FAIL: actual TCP frame length=%d", length)
			}
			if length > len(stream) {
				partial = true
				break
			}
			packet, err := game.InspectLocalPacket(stream[:length])
			if err != nil {
				t.Fatal("BUSINESS_FAIL: actual TCP frame could not decode:", err)
			}
			if packet.Command == game.GameBeginNotifyCommand {
				begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
				if err != nil || begin.MapID != 1210 || len(begin.Players) != 2 {
					t.Fatal("BUSINESS_FAIL: actual GAME_BEGIN:", err)
				}
				begins++
				sawCurrent = sawCurrent || begin.GameID == currentGame
			}
			if packet.Command == game.GameEventNotifyCommand {
				event, err := game.ParseNotifyGameEventPayload(packet.Payload)
				if err != nil {
					t.Fatal("BUSINESS_FAIL: actual game notification:", err)
				}
				if event.Schema == game.NotifyGameOverEvent {
					result, err := game.ParseGameOverData(event.Body)
					if err != nil || len(result.Results) != 2 {
						t.Fatal("BUSINESS_FAIL: actual GAME_OVER:", err)
					}
					ends++
				}
			}
			stream = stream[length:]
		}
		if begins > wantBegins || ends > wantEnds {
			t.Fatalf("BUSINESS_FAIL: duplicate TCP scene boundary begin=%d/%d end=%d/%d", begins, wantBegins, ends, wantEnds)
		}
		if begins == wantBegins && ends == wantEnds && sawCurrent && !partial {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("FIXTURE_INCOMPLETE: missing actual TCP scene boundary game=%d begin=%d/%d end=%d/%d partial=%t", currentGame, begins, wantBegins, ends, wantEnds, partial)
		}
		time.Sleep(time.Millisecond)
	}
}
