package probe

import (
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func teamSyncEightPlayerFixture(t *testing.T) (*Server, []*connectionSession, []net.Conn) {
	t.Helper()
	sessions := make([]*connectionSession, 8)
	clients := make([]net.Conn, 8)
	live := make(map[net.Conn]*connectionSession)
	for i := range sessions {
		conn, client := net.Pipe()
		sessions[i] = newChatSession(uint32(1000001+i), uint16(i+1), 1, 0, conn, nil)
		sessions[i].notePacket(teamSyncRequest(t, sessions[i], 1))
		clients[i], live[conn] = client, sessions[i]
		t.Cleanup(func() { conn.Close(); client.Close() })
		client.SetReadDeadline(time.Now().Add(15 * time.Second))
	}
	server := newChatTestServer(t, live)
	t.Cleanup(func() { server.roomActors.close() })
	if err := server.createSessionRoom(sessions[0], 1, 0); err != nil {
		t.Fatal(err)
	}
	for _, session := range sessions[1:] {
		if _, err := server.worldState().JoinRoom(session.UIN, session.Profile, 1, session.selectedRoleID(), 1); err != nil {
			t.Fatal(err)
		}
		session.setRoomID(1)
	}
	return server, sessions, clients
}

func teamSyncAssertAllClients(t *testing.T, server *Server, sessions []*connectionSession, clients []net.Conn, want map[uint16]byte) {
	t.Helper()
	for i, session := range sessions {
		got := teamSyncThroughFence(t, server, session, clients[i])
		if len(got) != len(want) {
			t.Fatalf("recipient %d roster = %v, want %v", session.UIN, got, want)
		}
		for player, team := range want {
			if got[player] != team {
				t.Fatalf("recipient %d player %d team = %d, want %d", session.UIN, player, got[player], team)
			}
		}
	}
}

func TestRoomTeamSyncEightPlayersConcurrentChanges(t *testing.T) {
	server, sessions, clients := teamSyncEightPlayerFixture(t)
	config := ListenerConfig{Response: ResponseConfig{QQTGameBegin: true}}
	var delayed []func()
	for round := 0; round < 16; round++ {
		requests := make([][]byte, len(sessions))
		want := make(map[uint16]byte)
		for i, session := range sessions {
			team := byte((round+i)%8 + 1)
			requests[i], want[session.Profile.PlayerID] = teamSyncRequest(t, session, team), team
		}
		results := make([]protocolMessageResult, len(sessions))
		errors := make(chan error, len(sessions))
		var group sync.WaitGroup
		start := make(chan struct{})
		for i, session := range sessions {
			group.Add(1)
			go func(i int, session *connectionSession) {
				defer group.Done()
				<-start
				// Use the production actor -> session-lock order. Responses may
				// subsequently arrive in a different order from state commits.
				result, err := callRoomActor(server, 1, "test-concurrent-team", func() (protocolMessageResult, error) {
					session.mu.Lock()
					defer session.mu.Unlock()
					return server.handleRoomMessage(config, session, "stress", requests[i]), nil
				})
				if err != nil {
					errors <- err
					return
				}
				ack, err := game.InspectLocalPacket(result.response)
				if err != nil || len(ack.Payload) != 2 || binary.BigEndian.Uint16(ack.Payload) != 0 || result.postResponse == nil {
					errors <- fmt.Errorf("player %d team response: %s / %v", session.UIN, result.result, err)
					return
				}
				// Also deliver while other players are still committing, then
				// replay it below after newer commits and next round's requests.
				result.postResponse()
				results[i] = result
			}(i, session)
		}
		close(start)
		group.Wait()
		close(errors)
		for err := range errors {
			t.Fatal(err)
		}
		callbacks := append([]func(){}, delayed...)
		for i := len(results) - 1; i >= 0; i-- {
			callbacks = append(callbacks, results[i].postResponse)
		}
		for _, callback := range callbacks {
			group.Add(1)
			go func(callback func()) { defer group.Done(); callback() }(callback)
		}
		group.Wait()
		// Replay this round's callbacks after next round's newer commits.
		delayed = delayed[:0]
		for _, result := range results {
			delayed = append(delayed, result.postResponse)
		}
		teamSyncAssertAllClients(t, server, sessions, clients, want)
	}
}

func TestRoomTeamSyncEightPlayersRepeatedMatchBoundaries(t *testing.T) {
	server, sessions, clients := teamSyncEightPlayerFixture(t)
	roomColors := make(map[uint16]byte)
	for i, session := range sessions {
		team := byte(i + 1)
		if err := server.updateSessionRoomTeam(session, team); err != nil {
			t.Fatal(err)
		}
		roomColors[session.Profile.PlayerID] = team
	}
	var previous []game.ChangeTeamNotification
	for round := uint32(0); round < 12; round++ {
		gameID := 77 + round
		for _, session := range sessions[1:] {
			if _, err := server.worldState().SetReady(session.UIN, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := runRoomActor(server, 1, "test-eight-start", func() error {
			_, err := server.worldState().StartMatchWithIDOptions(sessions[0].UIN, gameID, roomstate.StartValidationOptions{DeferCompetitiveTopology: true})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		var players []game.PlayerGameInfo
		want := make(map[uint16]byte)
		for i, session := range sessions {
			team := byte((uint32(i)+round)%2 + 1)
			players = append(players, game.PlayerGameInfo{PlayerID: session.Profile.PlayerID, TeamID: team})
			want[session.Profile.PlayerID] = team
		}
		changes := server.gameBeginTeamNotifications(sessions[0], players)
		server.syncMatchTeamColors(1, gameID, changes)
		server.syncRoomTeamColors(1)
		server.syncMatchTeamColors(1, gameID-1, previous)
		teamSyncAssertAllClients(t, server, sessions, clients, want)
		if err := runRoomActor(server, 1, "test-eight-complete", func() error {
			_, err := server.worldState().CompleteMatch(sessions[0].UIN, gameID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		server.syncMatchTeamColors(1, gameID, changes)
		teamSyncAssertAllClients(t, server, sessions, clients, roomColors)
		previous = changes
	}
}

func TestRoomTeamSyncLateCallbackAfterChangingRooms(t *testing.T) {
	server, owner, peer, ac, bc := teamSyncFixture(t, true)
	result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTGameBegin: true}}, peer, "before-leave", teamSyncRequest(t, peer, 8))
	if result.postResponse == nil {
		t.Fatal("missing team callback")
	}
	if _, err := server.worldState().LeaveRoom(peer.UIN, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	peer.setRoomID(0)
	if err := server.createSessionRoom(peer, 2, 0); err != nil {
		t.Fatal(err)
	}
	if peer.RoomID == owner.RoomID {
		t.Fatal("fixture did not allocate a different room")
	}
	if err := server.updateSessionRoomTeam(peer, 3); err != nil {
		t.Fatal(err)
	}
	result.postResponse()
	got := teamSyncThroughFence(t, server, owner, ac)
	if len(got) != 1 || got[owner.Profile.PlayerID] != 1 {
		t.Fatalf("departed member leaked into old room snapshot: %v", got)
	}
	if got := teamSyncThroughFence(t, server, peer, bc); len(got) != 0 {
		t.Fatalf("old room callback reached new room: %v", got)
	}
	server.syncRoomTeamColors(peer.RoomID)
	if got := teamSyncThroughFence(t, server, peer, bc); len(got) != 1 || got[peer.Profile.PlayerID] != 3 {
		t.Fatalf("new room did not retain its current color: %v", got)
	}
}
