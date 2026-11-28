//go:build qqt_multiround_integration

package probe

// Ordinary Go lifecycle integration only.
// Reuse the existing drained net.Pipe / queued loopback-UDP fixture. Its two
// initial authenticated accounts and initial room are setup assumptions; later
// game IDs, membership, TCP ownership and transport sequence maps are never
// assigned here. Replacements enter through the same config-request preparation
// and dispatch used by handleTCP. Departure calls its ordinary cleanup steps,
// including the room actor, but this is not a TCP login/framing-loop test.
// No native client, protected library, model/provider, external host or account
// store is opened. Successful wire reads prove server delivery, not game use.

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"reflect"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestQQT2TwentyFiveRoundSessionTransitions(t *testing.T) {
	// Prevent the inherited helper's missing-resource Skip from looking green.
	if os.Getenv("QQT_TEST_CLIENT_ROOT") == "" {
		t.Fatal("FIXTURE_ERROR: explicit pinned public QQT_TEST_CLIENT_ROOT required")
	}
	forward, reverse, initialWritten := newRoundDispatchUDPFixture(t)
	server, owner, peer := forward.server, forward.actor, forward.peer
	server.authenticationState = newAuthenticationState() // fixture setup only
	written := [2][]*roundDispatchWrittenConn{{initialWritten[0]}, {initialWritten[1]}}
	allUDP := []*net.UDPConn{forward.actorUDP, forward.peerUDP}
	t.Cleanup(func() {
		for _, socket := range allUDP {
			_ = socket.Close()
		}
	})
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
	config := ListenerConfig{Name: "multiround-session", Response: ResponseConfig{
		QQTRoomList: true, QQTStartGameSuccess: true, QQTGameBegin: true,
	}}
	seenGames := make(map[uint32]bool)
	var previousGame uint32
	var shops, handoffs, portChanges, refreshes, roomRejoins, leaseResumes int

	for round := 1; round <= 25; round++ {
		label := fmt.Sprintf("round_%02d", round)
		switch round {
		case 6, 23:
			aux, _ := multiSessionConnection(t, server, label+"_shop")
			multiSessionConfigRequest(t, server, aux, peer.UIN, true)
			if !aux.auxiliary || aux.liveUIN.Load() != 0 || aux.UIN != peer.UIN {
				t.Fatalf("BUSINESS_FAIL: shop became a primary or did not bind: auxiliary=%t live=%d uin=%d", aux.auxiliary, aux.liveUIN.Load(), aux.UIN)
			}
			multiSessionAssertOwner(t, server, peer)
			multiSessionDepart(t, server, aux)
			multiSessionAssertOwner(t, server, peer)
			shops++
			t.Logf("TRANSITION round=%d kind=shop_auxiliary_config_and_close primary=%s", round, peer.connectionID)
		case 8, 21:
			// Bare Type-1 is only a refresh for an existing binding. A port
			// change on the same login requires an authenticated return path,
			// which this ordinary fixture deliberately does not create.
			forward.register(peer, forward.peerUDP)
			refreshes++
			t.Logf("TRANSITION round=%d kind=same_socket_type1_refresh endpoint=%s", round, forward.peerUDP.LocalAddr())
		case 11:
			previous := peer
			oldActor := previous.routingPlayerID()
			next, output := multiSessionConnection(t, server, label+"_continuation")
			multiSessionConfigRequest(t, server, next, previous.UIN, false)
			if !next.continuation || next.liveUIN.Load() != 0 || next.boundUIN.Load() != previous.UIN {
				t.Fatal("BUSINESS_FAIL: replacement did not remain a bound non-owner before departure")
			}
			multiSessionAssertOwner(t, server, previous)
			multiSessionDepart(t, server, previous)
			peer = next
			forward.peer, reverse.actor = peer, peer // client fixture references only
			written[1] = append(written[1], output)
			if peer.routingPlayerID() != oldActor || peer.continuation {
				t.Fatalf("BUSINESS_FAIL: continuation lost current actor: old=%d new=%d continuation=%t", oldActor, peer.routingPlayerID(), peer.continuation)
			}
			// Deliberately no new Type-1: existing presence must transfer to
			// this current TCP owner, not keep the closed predecessor.
			handoffs++
			t.Logf("TRANSITION round=%d kind=continuation_handoff old=%s new=%s actor=%d type1_refresh=false", round, previous.connectionID, peer.connectionID, oldActor)
		case 13:
			body := binary.BigEndian.AppendUint32(nil, peer.UIN)
			body = binary.BigEndian.AppendUint32(body, uint32(round))
			leave := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, 7, peer.UIN, body)
			roundDispatchTCP(t, server, peer, config, leave)
			if _, _, present := server.worldState().PlayerRoom(peer.UIN); present || peer.liveRoomID.Load() != 0 {
				t.Fatal("BUSINESS_FAIL: LeaveRoom retained authoritative membership or live room")
			}
			multiSessionEnterRoom(t, server, peer, config, uint32(round))
			forward.register(peer, forward.peerUDP)
			roomRejoins++
			t.Logf("TRANSITION round=%d kind=tcp_leave_and_reenter_room connection=%s", round, peer.connectionID)
		case 18:
			previous := peer
			uin, oldActor := previous.UIN, previous.routingPlayerID()
			// The lease must have been produced by earlier ordinary TCP
			// dispatches; do not seed or refresh its fields in the test.
			lease, ok := server.authenticatedSession(previous.remoteAddress, uin)
			if !ok || lease.RoomID != 7 {
				t.Fatalf("FIXTURE_INCOMPLETE: prior dispatch did not leave a live room lease: ok=%t room=%d", ok, lease.RoomID)
			}
			multiSessionDepart(t, server, previous)
			if _, _, present := server.worldState().PlayerRoom(uin); present {
				t.Fatal("BUSINESS_FAIL: actual TCP departure retained authoritative member")
			}
			server.roomPeerUDPMu.Lock()
			_, oldPresence := server.roomPeerUDPPresence[uin]
			server.roomPeerUDPMu.Unlock()
			if oldPresence {
				t.Fatal("BUSINESS_FAIL: departed TCP owner retained old UDP presence")
			}
			oldUDP := forward.peerUDP
			nextUDP := listenRoomPeerUDPTest(t)
			allUDP = append(allUDP, nextUDP)
			if nextUDP.LocalAddr().String() == oldUDP.LocalAddr().String() {
				t.Fatal("FIXTURE_ERROR: distinct simultaneously open UDP sockets reused endpoint")
			}
			// Only the client's references change here. New Type-1 becomes
			// legal after actual departure removed the previous binding.
			forward.peerUDP, reverse.actorUDP = nextUDP, nextUDP
			portChanges++
			next, output := multiSessionConnection(t, server, label+"_lease")
			multiSessionConfigRequest(t, server, next, uin, false)
			next.mu.Lock()
			roomID, gameID, stageID, mapID := next.RoomID, next.CurrentGameID, next.CurrentStageGameID, next.CurrentMapID
			next.mu.Unlock()
			if roomID != 0 || next.liveRoomID.Load() != 0 || gameID != 0 || stageID != 0 || mapID != 0 {
				t.Fatalf("BUSINESS_FAIL: departed lease restored stale topology: room=%d live=%d game=%d stage=%d map=%d", roomID, next.liveRoomID.Load(), gameID, stageID, mapID)
			}
			if _, _, present := server.worldState().PlayerRoom(uin); present {
				t.Fatal("BUSINESS_FAIL: config lease resume manufactured a room member")
			}
			multiSessionAssertOwner(t, server, next)
			peer = next
			forward.peer, reverse.actor = peer, peer
			written[1] = append(written[1], output)
			multiSessionEnterRoom(t, server, peer, config, uint32(round))
			forward.register(peer, forward.peerUDP)
			leaseResumes++
			t.Logf("TRANSITION round=%d kind=depart_lease_lobby_then_tcp_room_with_new_udp old_actor=%d current_actor=%d old=%s current=%s previous_udp=%s current_udp=%s", round, oldActor, peer.routingPlayerID(), previous.connectionID, peer.connectionID, oldUDP.LocalAddr(), nextUDP.LocalAddr())
		}
		multiSessionAssertMembers(t, server, owner, peer)
		multiSessionAssertPresence(t, forward)
		multiSessionAssertPresence(t, reverse)

		multiSessionAssertStartTeams(t, server, owner, peer)
		readyBody := binary.BigEndian.AppendUint32(nil, peer.UIN)
		readyBody = binary.BigEndian.AppendUint32(readyBody, uint32(round))
		roundDispatchTCP(t, server, peer, config, testLocalRoutedPacketWithPayload(t, game.ReadyCommand, 3, 0xffff, 7, peer.UIN, readyBody))
		startBody := binary.BigEndian.AppendUint32(nil, owner.UIN)
		startBody = binary.BigEndian.AppendUint32(startBody, uint32(round))
		roundDispatchTCP(t, server, owner, config, testLocalRoutedPacketWithPayload(t, game.StartGameCommand, 3, 0xffff, 7, owner.UIN, startBody))
		state := room.Snapshot()
		gameID := state.ActiveGameID
		if gameID == 0 || seenGames[gameID] || state.Phase != roomstate.PhaseInMatch {
			t.Fatalf("BUSINESS_FAIL: round=%d did not create distinct active game: %+v", round, state)
		}
		seenGames[gameID] = true
		for _, session := range []*connectionSession{owner, peer} {
			session.mu.Lock()
			current, stage, mapID := session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID
			session.mu.Unlock()
			if current != gameID || stage != gameID || mapID != 1210 {
				t.Fatalf("BUSINESS_FAIL: game projection round=%d uin=%d current=%d stage=%d map=%d", round, session.UIN, current, stage, mapID)
			}
		}
		multiSessionAssertMembers(t, server, owner, peer)
		actors := []uint16{owner.routingPlayerID(), peer.routingPlayerID()}
		for _, history := range written {
			multiSessionWaitTCP(t, history, gameID, actors, round, round-1)
		}
		battle, err := server.competitiveBattle(gameID)
		if err != nil || !battle.UsesSculptureObjective() {
			t.Fatal("FIXTURE_ERROR: actual start did not select pinned Hero rule:", err)
		}
		for direction, f := range []*deliveryACKIngressFixture{forward, reverse} {
			before := f.sequence()
			ack := deliveryACKEncrypt(t, []byte{0, byte(gameID), 0x12, 0x34, 0x13, 0x57, 0xa5})
			prefix := fmt.Sprintf("%s_direction_%d", label, direction)
			f.expectRelay(prefix+"_ack", f.exchange(prefix+"_ack", f.packet(1, ack)), f.packet(before.OutputHighWater+1, ack))
			afterACK := f.sequence()
			wantACK := before
			wantACK.OutputHighWater++ // comparison copy only; never written back
			if !reflect.DeepEqual(wantACK, afterACK) {
				t.Fatalf("BUSINESS_FAIL: ACK changed data anchor round=%d direction=%d before=%+v after=%+v", round, direction, before, afterACK)
			}
			if previousGame != 0 {
				// Encode the previously observed full game ID with the current
				// legitimate actor, so a fresh lobby allocation cannot obscure
				// the stale-game control with an unrelated actor-ID rejection.
				oldBody := deliveryACKGameplay(t, f.actor.routingPlayerID(), previousGame)
				old := f.exchange(prefix+"_old_game", f.packet(2, oldBody))
				if !old.rejected || old.kind != roomPeerUDPRejectStaleMatch || !reflect.DeepEqual(afterACK, f.sequence()) {
					t.Fatalf("BUSINESS_FAIL: old full game crossed boundary round=%d direction=%d rejected=%t kind=%d", round, direction, old.rejected, old.kind)
				}
			}
			body := deliveryACKGameplay(t, f.actor.routingPlayerID(), gameID)
			input, output := f.packet(1, body), f.packet(afterACK.OutputHighWater+1, body)
			f.expectRelay(prefix+"_data", f.exchange(prefix+"_data", input), output)
			anchored := f.sequence()
			wantGeneration := before.Generation
			if before.GameID != 0 {
				wantGeneration++
			}
			if anchored.GameID != gameID || anchored.Generation != wantGeneration || !anchored.NativeInitialized ||
				anchored.NativePacket != 1 || anchored.OutputPacket != afterACK.OutputHighWater+1 ||
				anchored.OutputHighWater != afterACK.OutputHighWater+1 || len(anchored.Recent) != 1 ||
				anchored.Recent[1] != anchored.OutputPacket || !reflect.DeepEqual(anchored.RecentOrder, []uint32{1}) {
				t.Fatalf("BUSINESS_FAIL: sole current mapping round=%d direction=%d state=%+v", round, direction, anchored)
			}
			f.expectRelay(prefix+"_retry", f.exchange(prefix+"_retry", input), output)
			if !reflect.DeepEqual(anchored, f.sequence()) {
				t.Fatalf("BUSINESS_FAIL: retransmission changed mapping round=%d direction=%d", round, direction)
			}
			if t.Failed() {
				t.Fatal("BUSINESS_FAIL: a relay assertion above failed; do not continue accumulating rounds")
			}
		}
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
			t.Fatalf("BUSINESS_FAIL: round=%d did not conclude owner team: %+v", round, resolution)
		}
		qqt4AssertHeroPreparing(t, server, owner, peer)
		if _, err := server.competitiveBattle(gameID); err == nil {
			t.Fatalf("BUSINESS_FAIL: round=%d completed battle retained", round)
		}
		for _, history := range written {
			multiSessionWaitTCP(t, history, gameID, actors, round, round)
		}
		multiSessionAssertMembers(t, server, owner, peer)
		server.roomPeerUDPMu.Lock()
		presenceCount, sequenceCount := len(server.roomPeerUDPPresence), len(server.roomPeerUDPSequences)
		server.roomPeerUDPMu.Unlock()
		server.liveMu.RLock()
		liveCount := len(server.liveSessions)
		server.liveMu.RUnlock()
		if presenceCount != 2 || sequenceCount != 2 || liveCount != 2 {
			t.Fatalf("BUSINESS_FAIL: round=%d retained stale identity maps: presence=%d sequence=%d live=%d", round, presenceCount, sequenceCount, liveCount)
		}
		previousGame = gameID
		t.Logf("ROUND_COMPLETE round=%d game=%d actor_owner=%d actor_peer=%d begin_each=%d over_each=%d live=%d presence=%d sequence=%d", round, gameID, actors[0], actors[1], round, round, liveCount, presenceCount, sequenceCount)
	}
	// The old sockets remain open until now. Unexpected output to a superseded
	// port is a failure, not hidden by draining it before each positive read.
	for _, socket := range allUDP {
		_ = socket.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
		buffer := make([]byte, 4096)
		if n, _, err := socket.ReadFromUDP(buffer); err == nil {
			t.Fatalf("BUSINESS_FAIL: unexpected buffered datagram socket=%s length=%d wire=%x", socket.LocalAddr(), n, buffer[:n])
		} else if networkError, ok := err.(net.Error); !ok || !networkError.Timeout() {
			t.Fatal("FIXTURE_ERROR: tail read:", err)
		}
	}
	const wantSent = uint64(204) // 6 Type-1, 150 accepted Type-2, 48 stale controls.
	if forward.sent+reverse.sent != wantSent || server.connection.Load() != wantSent ||
		forward.actorReads != 1 || forward.peerReads != 80 || reverse.peerReads != 75 || reverse.actorReads != 0 ||
		shops != 2 || handoffs != 1 || portChanges != 1 || refreshes != 2 || roomRejoins != 1 || leaseResumes != 1 || len(seenGames) != 25 {
		t.Fatalf("FIXTURE_INCOMPLETE: counts sent=%d ingress=%d reads=(%d,%d,%d,%d) transitions=(%d,%d,%d,%d,%d,%d) games=%d", forward.sent+reverse.sent, server.connection.Load(), forward.actorReads, forward.peerReads, reverse.actorReads, reverse.peerReads, shops, handoffs, portChanges, refreshes, roomRejoins, leaseResumes, len(seenGames))
	}
	t.Logf("ACTUAL_SESSION_SEQUENCE rounds=25 game_begin_each=25 game_over_each=25 udp_sent=204 ingress=%d type1=6 accepted_type2=150 rejected_old_game=48 owner_reads=76 peer_reads=80 shop_aux=2 continuation=1 port_changes=1 same_socket_refreshes=2 room_rejoin=1 lease_resume=1 real_game_client_matches=0", server.connection.Load())
}

func multiSessionConnection(t *testing.T, server *Server, name string) (*connectionSession, *roundDispatchWrittenConn) {
	t.Helper()
	pipe, client := net.Pipe()
	written := &roundDispatchWrittenConn{Conn: pipe}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(io.Discard, client)
	}()
	session := &connectionSession{done: make(chan struct{}), transportDone: make(chan struct{})}
	t.Cleanup(func() {
		server.unregisterLiveSession(written)
		_ = written.Close()
		_ = client.Close()
		select {
		case <-drained:
		case <-time.After(time.Second):
			t.Error("FIXTURE_CLEANUP_FAILURE: synthetic TCP drain did not stop")
		}
	})
	if !server.registerLiveSession(session, written, name, "127.0.0.1:18000", "127.0.0.1:42002") {
		t.Fatal("FIXTURE_ERROR: new synthetic connection registration failed")
	}
	return session, written
}

func multiSessionConfigRequest(t *testing.T, server *Server, session *connectionSession, uin uint32, shop bool) {
	t.Helper()
	body := binary.BigEndian.AppendUint32(nil, uin)
	body = binary.BigEndian.AppendUint32(body, 1)
	body = binary.BigEndian.AppendUint32(body, 0) // real supported zero-file query
	packet := testLocalRoutedPacketWithPayload(t, game.GetConfigFileCommand, 2, 0xffff, 0, uin, body)
	if _, err := game.DecodeLocalConfigFileRequest(packet); err != nil {
		t.Fatal("FIXTURE_ERROR: encoded config request:", err)
	}
	config := ListenerConfig{Name: "multiround-config", Response: ResponseConfig{QQTLoginSuccess: true, QQTShopType2Session: shop}}
	server.prepareSessionContinuation(config, session, session.connectionID, packet)
	keep := server.handleTCPMessage(session.connection, config, session, session.connectionID, session.localAddress, session.remoteAddress, packet)
	if keep == shop {
		t.Fatalf("BUSINESS_FAIL: config connection lifetime shop=%t keep=%t", shop, keep)
	}
	if session.UIN != uin || session.boundUIN.Load() != uin || session.moderationKicked.Load() {
		t.Fatalf("BUSINESS_FAIL: config did not bind synthetic account uin=%d actual=%d bound=%d kicked=%t", uin, session.UIN, session.boundUIN.Load(), session.moderationKicked.Load())
	}
	multiSessionWaitConfigResponse(t, session.connection.(*roundDispatchWrittenConn), uin)
}

func multiSessionWaitConfigResponse(t *testing.T, connection *roundDispatchWrittenConn, uin uint32) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		stream, _ := connection.snapshot()
		count, partial := 0, false
		for len(stream) != 0 {
			if len(stream) < 4 {
				partial = true
				break
			}
			length := int(binary.BigEndian.Uint32(stream[:4]))
			if length < 4 || length > 1<<20 {
				t.Fatalf("BUSINESS_FAIL: config TCP frame length=%d", length)
			}
			if length > len(stream) {
				partial = true
				break
			}
			packet, err := game.InspectLocalPacket(stream[:length])
			if err != nil {
				t.Fatal("BUSINESS_FAIL: undecodable config response:", err)
			}
			if packet.Command == game.GetConfigFileCommand {
				if packet.EnvelopeUIN != uin {
					t.Fatal("BUSINESS_FAIL: config response belongs to another account")
				}
				count++
			}
			stream = stream[length:]
		}
		if count > 1 {
			t.Fatal("BUSINESS_FAIL: duplicate config response")
		}
		if count == 1 && !partial {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("FIXTURE_INCOMPLETE: config response not delivered count=%d partial=%t", count, partial)
		}
		time.Sleep(time.Millisecond)
	}
}

func multiSessionDepart(t *testing.T, server *Server, session *connectionSession) {
	t.Helper()
	server.stopTCP(session.connection)
	if session.done != nil {
		close(session.done)
	}
	depart := func() error {
		session.mu.Lock()
		defer session.mu.Unlock()
		server.handleConnectionDeparture(session, session.connectionID)
		return nil
	}
	roomID := uint16(session.liveRoomID.Load())
	var err error
	if roomID != 0 {
		err = runRoomActor(server, roomID, "multiround-tcp-departure", depart)
	} else {
		err = depart()
	}
	if err != nil {
		t.Fatal("FIXTURE_ERROR: ordinary departure actor rejected:", err)
	}
	server.unregisterLiveSession(session.connection)
}

func multiSessionEnterRoom(t *testing.T, server *Server, session *connectionSession, config ListenerConfig, clock uint32) {
	t.Helper()
	body := make([]byte, 27)
	binary.BigEndian.PutUint32(body[:4], session.UIN)
	binary.BigEndian.PutUint32(body[4:8], clock)
	binary.BigEndian.PutUint16(body[8:10], 7)
	body[10] = session.selectedRoleID()
	packet := testLocalRoutedPacketWithPayload(t, game.EnterRoomCommand, 2, 0xffff, 0, session.UIN, body)
	if _, err := game.DecodeLocalEnterRoomRequest(packet); err != nil {
		t.Fatal("FIXTURE_ERROR: encoded EnterRoom:", err)
	}
	roundDispatchTCP(t, server, session, config, packet)
	member, _, present := server.worldState().PlayerRoom(session.UIN)
	if !present || member.RoomID != 7 || member.PlayerID != session.routingPlayerID() || session.liveRoomID.Load() != 7 {
		t.Fatalf("BUSINESS_FAIL: TCP EnterRoom did not establish authoritative actor: present=%t member=%+v actor=%d liveRoom=%d", present, member, session.routingPlayerID(), session.liveRoomID.Load())
	}
	// The initial common fixture seeded World team2 but not SelectedTeamID.
	// A real reentry defaults to the current selection; send the supported
	// client ChangeTeam request instead of assigning a projection by hand.
	teamRequest := teamSyncRequest(t, session, 2)
	if _, err := game.DecodeLocalChangeTeamRequest(teamRequest); err != nil {
		t.Fatal("FIXTURE_ERROR: encoded ChangeTeam:", err)
	}
	roundDispatchTCP(t, server, session, config, teamRequest)
	_, currentRoom, present := server.worldState().PlayerRoom(session.UIN)
	matched := false
	for _, current := range currentRoom.Members {
		if current.PlayerID == session.routingPlayerID() {
			matched = current.TeamID == 2 && !current.Ready
		}
	}
	if !present || !matched {
		t.Fatalf("BUSINESS_FAIL: actual ChangeTeam did not establish team2/notready: %+v", currentRoom.Members)
	}
	t.Logf("TEAM_SELECTION uin=%d actor=%d team=2 ready=false via=actual_tcp_change_team", session.UIN, session.routingPlayerID())
}

func multiSessionAssertStartTeams(t *testing.T, server *Server, owner, peer *connectionSession) {
	t.Helper()
	_, state, present := server.worldState().PlayerRoom(owner.UIN)
	ownerTeam, peerTeam, peerReady := byte(0), byte(0), false
	for _, member := range state.Members {
		if member.PlayerID == owner.routingPlayerID() {
			ownerTeam = member.TeamID
		}
		if member.PlayerID == peer.routingPlayerID() {
			peerTeam, peerReady = member.TeamID, member.Ready
		}
	}
	if !present || state.Phase != roomstate.PhasePreparing || len(state.Members) != 2 || ownerTeam != 1 || peerTeam != 2 || peerReady {
		t.Fatalf("FIXTURE_ERROR: valid two-team pre-Ready state required: owner_team=%d peer_team=%d peer_ready=%t state=%+v", ownerTeam, peerTeam, peerReady, state)
	}
}

func multiSessionAssertOwner(t *testing.T, server *Server, expected *connectionSession) {
	t.Helper()
	server.liveMu.RLock()
	count, exact := 0, false
	for _, session := range server.liveSessions {
		if session.liveUIN.Load() == expected.UIN {
			count++
			exact = exact || session == expected
		}
	}
	server.liveMu.RUnlock()
	if count != 1 || !exact || expected.transportClosed.Load() || expected.routingPlayerID() == 0 {
		t.Fatalf("BUSINESS_FAIL: account %d lacks one current TCP owner: count=%d exact=%t closed=%t actor=%d", expected.UIN, count, exact, expected.transportClosed.Load(), expected.routingPlayerID())
	}
}

func multiSessionAssertMembers(t *testing.T, server *Server, owner, peer *connectionSession) {
	t.Helper()
	actors := make(map[uint16]bool)
	for _, session := range []*connectionSession{owner, peer} {
		multiSessionAssertOwner(t, server, session)
		member, room, present := server.worldState().PlayerRoom(session.UIN)
		session.mu.Lock()
		projectedRoom := session.RoomID
		session.mu.Unlock()
		actor := session.routingPlayerID()
		if !present || member.RoomID != 7 || member.PlayerID != actor || projectedRoom != member.RoomID ||
			session.liveRoomID.Load() != uint32(member.RoomID) || actors[actor] || len(room.Members) != 2 {
			t.Fatalf("BUSINESS_FAIL: membership/projection round boundary uin=%d member=%+v present=%t actor=%d projected=%d live=%d members=%d", session.UIN, member, present, actor, projectedRoom, session.liveRoomID.Load(), len(room.Members))
		}
		actors[actor] = true
	}
}

func multiSessionAssertPresence(t *testing.T, f *deliveryACKIngressFixture) {
	t.Helper()
	f.server.roomPeerUDPMu.Lock()
	presence, found := f.server.roomPeerUDPPresence[f.actor.UIN]
	f.server.roomPeerUDPMu.Unlock()
	if !found || presence.Session != f.actor || presence.PlayerID != f.actor.routingPlayerID() ||
		!sameDeliveryACKEndpoint(presence.Address, f.actorUDP.LocalAddr().(*net.UDPAddr)) {
		t.Fatalf("BUSINESS_FAIL: presence not owned by current session/socket uin=%d found=%t currentOwner=%t actor=%d address=%v want=%s", f.actor.UIN, found, presence.Session == f.actor, presence.PlayerID, presence.Address, f.actorUDP.LocalAddr())
	}
}

func multiSessionWaitTCP(t *testing.T, history []*roundDispatchWrittenConn, currentGame uint32, currentActors []uint16, wantBegins, wantEnds int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		begins, ends, currentCount, partial := 0, 0, 0, false
		for _, connection := range history {
			stream, _ := connection.snapshot()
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
					t.Fatal("BUSINESS_FAIL: undecodable completed TCP frame:", err)
				}
				if packet.Command == game.GameBeginNotifyCommand {
					begin, err := game.ParseLengthPrefixedGameBeginDataNetwork(packet.Payload)
					if err != nil || begin.MapID != 1210 || len(begin.Players) != 2 {
						t.Fatal("BUSINESS_FAIL: actual GAME_BEGIN:", err)
					}
					begins++
					if begin.GameID == currentGame {
						currentCount++
						seen := make(map[uint16]bool)
						for _, player := range begin.Players {
							if seen[player.PlayerID] {
								t.Fatal("BUSINESS_FAIL: duplicate actor in actual GAME_BEGIN")
							}
							seen[player.PlayerID] = true
						}
						for _, actor := range currentActors {
							if !seen[actor] {
								t.Fatalf("BUSINESS_FAIL: current authoritative actor %d absent from actual GAME_BEGIN", actor)
							}
						}
					}
				}
				if packet.Command == game.GameEventNotifyCommand {
					event, err := game.ParseNotifyGameEventPayload(packet.Payload)
					if err != nil {
						t.Fatal("BUSINESS_FAIL: actual notify frame:", err)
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
		}
		if begins > wantBegins || ends > wantEnds || currentCount > 1 {
			t.Fatalf("BUSINESS_FAIL: duplicated TCP scene boundary begin=%d/%d over=%d/%d current=%d", begins, wantBegins, ends, wantEnds, currentCount)
		}
		if begins == wantBegins && ends == wantEnds && currentCount == 1 && !partial {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("FIXTURE_INCOMPLETE: actual TCP delivery missing game=%d begin=%d/%d over=%d/%d current=%d partial=%t", currentGame, begins, wantBegins, ends, wantEnds, currentCount, partial)
		}
		time.Sleep(time.Millisecond)
	}
}
