package probe

import (
	"encoding/binary"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/mapdata"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

type matchStartDeliveryFixture struct {
	server *Server
	owner  *connectionSession
	peer   *connectionSession
	config ListenerConfig
}

func newMatchStartDeliveryFixture(t *testing.T) matchStartDeliveryFixture {
	return newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeCompetitiveNoItem, 1)
}

func newMatchStartDeliveryFixtureForMode(t *testing.T, gameType roomstate.GameType, mapID uint32) matchStartDeliveryFixture {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServerForMode(t, gameType)
	server.mapCatalog = footballDurationCatalog(t)
	if gameType == roomstate.GameTypeAdventure {
		rules, err := mapdata.LoadAdventureRules(filepath.Join("..", "..", "..", "configs", "adventure-rules.json"))
		if err != nil {
			t.Fatal(err)
		}
		server.adventureRules = rules
	}
	server.serverLifecycle = newServerLifecycle()
	cleanupTestTCPSenders(t, server)
	t.Cleanup(func() {
		server.mu.Lock()
		server.closed = true
		server.mu.Unlock()
		server.roomReadyTimeouts.close()
		server.roomLobbyPushes.close()
		server.roomLobbyCache.close()
		close(server.done)
		server.wg.Wait()
		server.roomActors.close()
		server.roomActors.wait()
	})
	state, err := server.sessionRoom(owner)
	if err != nil {
		t.Fatal(err)
	}
	settings := state.Snapshot().Settings
	settings.Map = roomstate.FixedMapSelection(mapID)
	if _, err = state.UpdateMatchSettings(owner.Profile.PlayerID, settings); err != nil {
		t.Fatal(err)
	}
	return matchStartDeliveryFixture{
		server: server, owner: owner, peer: peer,
		config: ListenerConfig{Response: ResponseConfig{
			QQTLoginSuccess: true, QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true,
		}},
	}
}

func (fixture matchStartDeliveryFixture) start(t *testing.T, peer *connectionSession) tcpDispatchOutcome {
	t.Helper()
	packet := func(session *connectionSession, command uint16) []byte {
		body := binary.BigEndian.AppendUint32(nil, session.UIN)
		body = binary.BigEndian.AppendUint32(body, 1)
		return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 7, session.UIN, body)
	}
	readyPacket := packet(peer, game.ReadyCommand)
	peer.notePacket(readyPacket)
	ready := fixture.server.dispatchTCPMessage(fixture.config, peer, "ready", "local", "synthetic", readyPacket)
	if !strings.HasSuffix(ready.result, "_ready_true") {
		t.Fatal(ready.result)
	}
	startPacket := packet(fixture.owner, game.StartGameCommand)
	fixture.owner.notePacket(startPacket)
	start := fixture.server.dispatchTCPMessage(fixture.config, fixture.owner, "start", "local", "synthetic", startPacket)
	if start.result != "qqt_start_game_success" || start.afterFollowUp == nil || len(start.followUp) == 0 {
		t.Fatalf("start failed: result=%s after=%t follow=%d", start.result, start.afterFollowUp != nil, len(start.followUp))
	}
	state, err := fixture.server.sessionRoom(fixture.owner)
	if err != nil {
		t.Fatal(err)
	}
	if fixture.owner.CurrentGameID == 0 || peer.CurrentGameID != fixture.owner.CurrentGameID || state.Snapshot().Phase != roomstate.PhaseInMatch {
		t.Fatal("start did not synchronize both participants")
	}
	return start
}

func recordMatchStartDelivery(t *testing.T, server *Server, session *connectionSession) *roundDispatchWrittenConn {
	t.Helper()
	connection := &roundDispatchWrittenConn{Conn: session.connection}
	server.liveMu.Lock()
	delete(server.liveSessions, session.connection)
	session.connection = connection
	server.liveSessions[connection] = session
	server.liveMu.Unlock()
	return connection
}

// A synchronous message on the same FIFO flushes earlier callbacks without a
// timing-based absence assertion. All connections are in-memory net.Pipes.
func matchStartDeliveredGameIDs(t *testing.T, server *Server, session *connectionSession, connection *roundDispatchWrittenConn) []uint32 {
	t.Helper()
	var games []uint32
	for _, packet := range matchStartDeliveredPackets(t, server, session, connection) {
		if packet.Command == game.GameBeginNotifyCommand {
			begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
			if err != nil {
				t.Fatal(err)
			}
			games = append(games, begin.GameID)
		}
	}
	return games
}

func matchStartDeliveredPackets(t *testing.T, server *Server, session *connectionSession, connection *roundDispatchWrittenConn) []game.LocalPacketInspection {
	t.Helper()
	barrier, err := game.BuildLocalRoomChatNotification(session.packetTemplate(), game.RoomChatNotification{
		SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: session.Profile.PlayerID,
		Content: "delivery barrier",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !server.writeTCP(connection, "delivery-barrier", "local", "synthetic", barrier, "delivery-barrier") {
		t.Fatal("failed to flush TCP delivery queue")
	}
	stream, _ := connection.snapshot()
	var packets []game.LocalPacketInspection
	for len(stream) > 0 {
		if len(stream) < 4 {
			t.Fatal("partial TCP header after delivery barrier")
		}
		size := int(binary.BigEndian.Uint32(stream[:4]))
		if size < 4 || size > len(stream) {
			t.Fatalf("invalid TCP frame size %d in %d bytes", size, len(stream))
		}
		packet, err := game.InspectLocalPacket(stream[:size])
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, packet)
		stream = stream[size:]
	}
	return packets
}

func (fixture matchStartDeliveryFixture) deliver(t *testing.T, start tcpDispatchOutcome) {
	t.Helper()
	owner := fixture.owner
	if !fixture.server.deliverTCPSequence(tcpSequenceDelivery{
		connection: owner.connection, session: owner, connectionID: "owner-delivery", config: fixture.config,
		local: "local", remote: "synthetic", request: owner.packetTemplate(),
		matchStart:     start.matchStart,
		beforeResponse: start.beforeResponse, beforeResponseResult: start.beforeResponseResult,
		response: start.response, result: start.result, postResponse: start.postResponse,
		followUp: start.followUp, followUpResult: start.followUpResult, afterFollowUp: start.afterFollowUp,
		startFollowUp: start.startFollowUp, startFollowUpResult: start.startFollowUpResult,
		startFollowUpDelay: start.startFollowUpDelay, afterStartFollowUp: start.afterStartFollowUp,
	}) {
		t.Fatal("start delivery closed a healthy connection")
	}
}

func TestMatchStartDeliveryOwnerSequence(t *testing.T) {
	for _, stale := range []bool{false, true} {
		name := "current"
		if stale {
			name = "concluded_before_delivery"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newMatchStartDeliveryFixture(t)
			written := recordMatchStartDelivery(t, fixture.server, fixture.owner)
			start := fixture.start(t, fixture.peer)
			gameID := fixture.owner.CurrentGameID
			if stale {
				if err := fixture.server.handleActiveAdventureExitToLobby(fixture.peer, "departure"); err != nil {
					t.Fatal(err)
				}
			}
			fixture.deliver(t, start)
			got := matchStartDeliveredGameIDs(t, fixture.server, fixture.owner, written)
			if stale && len(got) != 0 {
				t.Fatalf("owner received stale GAME_BEGIN games=%v", got)
			}
			if !stale && !reflect.DeepEqual(got, []uint32{gameID}) {
				t.Fatalf("owner GAME_BEGIN games=%v, want %d", got, gameID)
			}
		})
	}
}

func TestMatchStartDeliveryBossCallbackDoesNotFollowOwnerToAnotherRoom(t *testing.T) {
	fixture := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
	server, owner, peer := fixture.server, fixture.owner, fixture.peer
	start := fixture.start(t, peer)
	if start.afterStartFollowUp == nil || len(start.startFollowUp) == 0 {
		t.Fatal("adventure start omitted real BOSS creation callback")
	}
	if err := server.handleActiveAdventureExitToLobby(peer, "peer-departure"); err != nil {
		t.Fatal(err)
	}
	if err := server.handleActiveAdventureExitToLobby(owner, "owner-departure"); err != nil {
		t.Fatal(err)
	}
	if err := server.createSessionRoom(owner, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
		t.Fatal(err)
	}
	if _, joined, err := server.enterSessionRoom(peer, game.EnterRoomRequest{UIN: peer.UIN, RoomID: 8, RoleID: peer.Profile.GameInfo.RoleID}); err != nil || !joined {
		t.Fatalf("join subsequent room: joined=%t err=%v", joined, err)
	}
	written := recordMatchStartDelivery(t, server, peer)
	start.afterStartFollowUp(start.startFollowUp)
	for _, packet := range matchStartDeliveredPackets(t, server, peer, written) {
		if packet.Command == game.GameEventNotifyCommand {
			t.Fatal("old BOSS callback delivered a game event in the owner's new room")
		}
	}
}

func TestMatchStartDeliveryAdventureStage(t *testing.T) {
	for _, nextStage := range []bool{false, true} {
		name := "current_stage"
		if nextStage {
			name = "advanced_before_delivery"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newMatchStartDeliveryFixtureForMode(t, roomstate.GameTypeAdventure, 1601)
			ownerWritten := recordMatchStartDelivery(t, fixture.server, fixture.owner)
			peerWritten := recordMatchStartDelivery(t, fixture.server, fixture.peer)
			start := fixture.start(t, fixture.peer)
			gameID := fixture.owner.CurrentGameID
			if start.afterStartFollowUp == nil || len(start.startFollowUp) == 0 {
				t.Fatal("adventure start omitted BOSS follow-up")
			}
			if nextStage {
				battle, err := fixture.server.adventureBattle(gameID)
				if err != nil {
					t.Fatal(err)
				}
				// Exercise the domain transition used by NextMap: the room and
				// root GameID stay valid, but the scene generation changes.
				if err := battle.AdvanceStage(1602, fixture.owner.Profile.PlayerID, battle.Participants()); err != nil {
					t.Fatal(err)
				}
			}
			fixture.deliver(t, start)
			for _, recipient := range []struct {
				session *connectionSession
				written *roundDispatchWrittenConn
			}{{fixture.owner, ownerWritten}, {fixture.peer, peerWritten}} {
				packets := matchStartDeliveredPackets(t, fixture.server, recipient.session, recipient.written)
				begins, events := 0, 0
				for _, packet := range packets {
					if packet.Command == game.GameBeginNotifyCommand {
						begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
						if err != nil || begin.GameID != gameID {
							t.Fatalf("adventure GAME_BEGIN=%+v err=%v", begin, err)
						}
						begins++
					}
					if packet.Command == game.GameEventNotifyCommand {
						events++
					}
				}
				if nextStage && (begins != 0 || events != 0) {
					t.Fatalf("previous stage reached player %d: begins=%d events=%d", recipient.session.Profile.PlayerID, begins, events)
				}
				if !nextStage && (begins != 1 || events == 0) {
					t.Fatalf("current stage missing for player %d: begins=%d events=%d", recipient.session.Profile.PlayerID, begins, events)
				}
			}
		})
	}
}

func TestMatchStartDeliveryCurrentGameReachesPreparedPeer(t *testing.T) {
	fixture := newMatchStartDeliveryFixture(t)
	written := recordMatchStartDelivery(t, fixture.server, fixture.peer)
	start := fixture.start(t, fixture.peer)
	gameID := fixture.owner.CurrentGameID
	start.afterFollowUp()
	if got := matchStartDeliveredGameIDs(t, fixture.server, fixture.peer, written); !reflect.DeepEqual(got, []uint32{gameID}) {
		t.Fatalf("GAME_BEGIN games=%v, want current game %d", got, gameID)
	}
}

func TestMatchStartDeliveryBusyPeerReceivesBeginBeforeProjection(t *testing.T) {
	fixture := newMatchStartDeliveryFixture(t)
	server, owner, peer := fixture.server, fixture.owner, fixture.peer
	// Production can load a busy participant's persisted profile without
	// waiting for its connection lock. Use an isolated database for that path.
	store, err := persistence.OpenPlayerStore(filepath.Join(t.TempDir(), "busy-start.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	server.playerStore = store
	for _, session := range []*connectionSession{owner, peer} {
		if err := store.Save(t.Context(), session.UIN, session.Profile); err != nil {
			t.Fatal(err)
		}
	}
	written := recordMatchStartDelivery(t, server, peer)
	packet := func(session *connectionSession, command uint16) []byte {
		body := binary.BigEndian.AppendUint32(nil, session.UIN)
		body = binary.BigEndian.AppendUint32(body, 1)
		return testLocalRoutedPacketWithPayload(t, command, 3, 0xffff, 7, session.UIN, body)
	}
	readyPacket := packet(peer, game.ReadyCommand)
	peer.notePacket(readyPacket)
	ready := server.dispatchTCPMessage(fixture.config, peer, "ready", "local", "synthetic", readyPacket)
	if !strings.HasSuffix(ready.result, "_ready_true") {
		t.Fatal(ready.result)
	}
	startPacket := packet(owner, game.StartGameCommand)
	owner.notePacket(startPacket)
	peer.mu.Lock()
	defer peer.mu.Unlock()
	started := make(chan tcpDispatchOutcome, 1)
	go func() {
		started <- server.dispatchTCPMessage(fixture.config, owner, "busy-start", "local", "synthetic", startPacket)
	}()
	var start tcpDispatchOutcome
	select {
	case start = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("start waited for the busy peer connection lock")
	}
	if start.result != "qqt_start_game_success" || start.afterFollowUp == nil {
		t.Fatalf("busy-peer start failed: %s", start.result)
	}
	gameID := owner.CurrentGameID
	if gameID == 0 || peer.CurrentGameID != 0 {
		t.Fatalf("busy peer projection was not deferred: owner=%d peer=%d", gameID, peer.CurrentGameID)
	}
	peer.projectionMu.Lock()
	pending := append([]sessionProjection(nil), peer.projections...)
	peer.projectionMu.Unlock()
	if len(pending) != 1 || pending[0].kind != sessionProjectionStartMatch || pending[0].gameID != gameID {
		t.Fatalf("pending start projection=%+v", pending)
	}
	callbackDone := make(chan struct{})
	go func() {
		start.afterFollowUp()
		close(callbackDone)
	}()
	select {
	case <-callbackDone:
	case <-time.After(2 * time.Second):
		t.Fatal("start callback waited for the busy peer connection lock")
	}
	if got := matchStartDeliveredGameIDs(t, server, peer, written); !reflect.DeepEqual(got, []uint32{gameID}) {
		t.Fatalf("busy peer GAME_BEGIN games=%v, want %d", got, gameID)
	}
	peer.applyPendingProjections()
	if peer.CurrentGameID != gameID {
		t.Fatalf("pending projection did not apply: game=%d want=%d", peer.CurrentGameID, gameID)
	}
}

func TestMatchStartDeliveryExistingSpectatorReceivesCurrentBegin(t *testing.T) {
	fixture := newMatchStartDeliveryFixture(t)
	serverSide, clientSide := net.Pipe()
	t.Cleanup(func() { serverSide.Close(); clientSide.Close() })
	go io.Copy(io.Discard, clientSide)
	spectator := newChatSession(1_000_003, 3, fixture.owner.Profile.SectionID, 0, serverSide, nil)
	if err := fixture.server.worldState().EnterLobby(spectator.UIN, spectator.Profile); err != nil {
		t.Fatal(err)
	}
	spectator.spectatingRoomID.Store(7)
	spectator.notePacket(testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, spectator.Profile.SectionID, spectator.UIN, nil))
	written := recordMatchStartDelivery(t, fixture.server, spectator)
	start := fixture.start(t, fixture.peer)
	gameID := fixture.owner.CurrentGameID
	start.afterFollowUp()
	if got := matchStartDeliveredGameIDs(t, fixture.server, spectator, written); !reflect.DeepEqual(got, []uint32{gameID}) {
		t.Fatalf("existing spectator GAME_BEGIN games=%v, want %d", got, gameID)
	}
	state, err := fixture.server.sessionRoom(fixture.owner)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Snapshot().Members) != 2 || spectator.RoomID != 0 || spectator.spectatingRoomID.Load() != 7 {
		t.Fatal("spectator notification changed playing membership or watching room")
	}
}

func TestMatchStartDeliveryDropsOldCallbackAfterQuickJoin(t *testing.T) {
	for _, test := range []struct {
		name       string
		playerID   uint16
		startAgain bool
		recreate   bool
	}{
		{name: "new_unready_player", playerID: 3},
		{name: "reused_player_slot", playerID: 2},
		{name: "same_room_next_game", playerID: 2, startAgain: true},
		{name: "reused_room_id", playerID: 2, recreate: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newMatchStartDeliveryFixture(t)
			server, owner := fixture.server, fixture.owner
			oldStart := fixture.start(t, fixture.peer)
			oldGameID := owner.CurrentGameID
			// Hold the genuine transport callback while another connection uses
			// the real departure and settlement path. Do not reset match fields.
			if err := server.handleActiveAdventureExitToLobby(fixture.peer, "departure"); err != nil {
				t.Fatal(err)
			}
			state, err := server.sessionRoom(owner)
			if err != nil {
				t.Fatal(err)
			}
			if state.Snapshot().Phase != roomstate.PhasePreparing || state.Snapshot().ActiveGameID != 0 || owner.CurrentGameID != 0 {
				t.Fatalf("leave did not conclude match: snapshot=%+v ownerGame=%d", state.Snapshot(), owner.CurrentGameID)
			}
			if _, err := server.competitiveBattle(oldGameID); err == nil {
				t.Fatal("completed battle still registered")
			}
			if test.playerID == fixture.peer.Profile.PlayerID {
				// A wire player ID is reused only after the old account leaves
				// the section. Keeping two section presences with the same ID
				// would be an impossible admission fixture.
				server.worldState().LeaveLobby(fixture.peer.UIN, fixture.peer.Profile.SectionID)
				server.stopTCP(fixture.peer.connection)
			}
			if test.recreate {
				if err := server.handleActiveAdventureExitToLobby(owner, "owner-departure"); err != nil {
					t.Fatal(err)
				}
				if _, exists := server.worldState().Room(7); exists {
					t.Fatal("empty room was not removed")
				}
				if err := server.createSessionRoom(owner, 7, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
				previousRoom := state
				state, err = server.sessionRoom(owner)
				if err != nil || state == previousRoom {
					t.Fatalf("room was not recreated: %v", err)
				}
			}

			serverSide, clientSide := net.Pipe()
			t.Cleanup(func() { serverSide.Close(); clientSide.Close() })
			go io.Copy(io.Discard, clientSide)
			newcomer := newChatSession(1_000_003, test.playerID, owner.Profile.SectionID, 0, serverSide, nil)
			if err := server.worldState().EnterLobby(newcomer.UIN, newcomer.Profile); err != nil {
				t.Fatal(err)
			}
			written := recordMatchStartDelivery(t, server, newcomer)
			joinBody := binary.BigEndian.AppendUint32(nil, newcomer.UIN)
			joinBody = binary.BigEndian.AppendUint32(joinBody, 3)
			joinBody = append(joinBody, byte(roomstate.GameTypeCompetitiveNoItem))
			joinPacket := testLocalRoutedPacketWithPayload(t, game.JoinRoomCommand, 3, 0xffff, newcomer.Profile.SectionID, newcomer.UIN, joinBody)
			newcomer.notePacket(joinPacket)
			joined := server.dispatchTCPMessage(fixture.config, newcomer, "quick-join", "local", "synthetic", joinPacket)
			if !joined.keepConnection || !strings.HasPrefix(joined.result, "qqt_join_room_") || newcomer.RoomID != 7 {
				t.Fatalf("quick join failed: %s room=%d", joined.result, newcomer.RoomID)
			}
			assertUnready := func() {
				t.Helper()
				if state.Snapshot().Phase != roomstate.PhasePreparing || newcomer.CurrentGameID != 0 {
					t.Fatal("newcomer entered server-side match")
				}
				for _, member := range state.Snapshot().Members {
					if member.PlayerID == newcomer.Profile.PlayerID {
						if member.Ready {
							t.Fatal("newcomer unexpectedly ready")
						}
						return
					}
				}
				t.Fatal("newcomer absent from room")
			}
			assertUnready()

			var newStart tcpDispatchOutcome
			var newGameID uint32
			if test.startAgain {
				if err := server.updateSessionRoomTeam(newcomer, 2); err != nil {
					t.Fatal(err)
				}
				newStart = fixture.start(t, newcomer)
				newGameID = owner.CurrentGameID
				if newGameID == oldGameID {
					t.Fatal("next match reused old game ID")
				}
			}
			oldStart.afterFollowUp()
			if got := matchStartDeliveredGameIDs(t, server, newcomer, written); len(got) != 0 {
				t.Fatalf("delayed old start reached newcomer: GAME_BEGIN games=%v, old game=%d", got, oldGameID)
			}
			if test.startAgain {
				newStart.afterFollowUp()
				if got := matchStartDeliveredGameIDs(t, server, newcomer, written); !reflect.DeepEqual(got, []uint32{newGameID}) {
					t.Fatalf("next GAME_BEGIN games=%v, want only %d", got, newGameID)
				}
			} else {
				assertUnready()
			}
		})
	}
}
