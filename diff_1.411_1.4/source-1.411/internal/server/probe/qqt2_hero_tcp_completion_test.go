package probe

import (
	"encoding/binary"
	"io"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/match"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Hold the triggering connection's first write after actual TCP dispatch has
// released the room actor and session mutex. Other room operations stay live.
type qqt2HeroGatedWrite struct {
	net.Conn
	entered   chan struct{}
	release   chan struct{}
	once      sync.Once
	mu        sync.Mutex
	gameOvers []uint16
}

func (connection *qqt2HeroGatedWrite) Write(data []byte) (int, error) {
	connection.once.Do(func() {
		close(connection.entered)
		<-connection.release
	})
	connection.record(data)
	return connection.Conn.Write(data)
}

func (connection *qqt2HeroGatedWrite) record(data []byte) {
	inspection, err := game.InspectLocalPacket(data)
	if err != nil || inspection.Command != game.GameEventNotifyCommand {
		return
	}
	notification, err := game.ParseNotifyGameEventPayload(inspection.Payload)
	if err == nil && notification.Schema == game.NotifyGameOverEvent {
		connection.mu.Lock()
		connection.gameOvers = append(connection.gameOvers, notification.RoomID)
		connection.mu.Unlock()
	}
}

func (connection *qqt2HeroGatedWrite) results() []uint16 {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	return append([]uint16(nil), connection.gameOvers...)
}

func qqt2ObserveHeroRecipient(t *testing.T, server *Server, session *connectionSession) *qqt2HeroGatedWrite {
	t.Helper()
	wire, reader := net.Pipe()
	connection := &qqt2HeroGatedWrite{Conn: wire, entered: make(chan struct{}), release: make(chan struct{})}
	close(connection.release)
	t.Cleanup(func() { wire.Close(); reader.Close() })
	go io.Copy(io.Discard, reader)
	server.liveMu.Lock()
	delete(server.liveSessions, session.connection)
	session.connection = connection
	server.liveSessions[connection] = session
	server.liveMu.Unlock()
	session.setUIN(session.UIN)
	session.livePlayerID.Store(uint32(session.Profile.PlayerID))
	session.notePacket(testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, session.Profile.PlayerID, session.UIN, nil))
	return connection
}

func TestQQT2HeroReliableCompletionSurvivesCarrierExit(t *testing.T) {
	for _, destination := range []string{"lobby", "new_match", "lobby_write_failure", "new_match_write_failure"} {
		t.Run(destination, func(t *testing.T) {
			writeFailure := destination == "lobby_write_failure" || destination == "new_match_write_failure"
			server, owner, peer, battle := qqt4HeroServer(t)
			roomID, gameID := owner.RoomID, battle.GameID()
			peerWire := qqt2ObserveHeroRecipient(t, server, peer)
			// The first three deposits and final pickup use the same reliable
			// event dispatcher as the final TCP request below.
			for piece := 0; piece < 4; piece++ {
				for _, pickup := range []bool{true, false} {
					if piece == 3 && !pickup {
						break
					}
					schema := uint16(game.NotifyPlayerPutBun)
					sequence := uint32(piece*2 + 2)
					if pickup {
						schema, sequence = game.NotifyPlayerGetBun, sequence-1
					}
					body, err := qqt4HeroAction(owner.Profile.PlayerID, piece, pickup).MarshalNetworkBinary()
					if err != nil {
						t.Fatal(err)
					}
					result := sendReliableBossRuleEvent(t, server, owner, sequence, schema, body)
					if !result.handled || len(result.response) == 0 || result.completeCompetitiveAfterSend {
						t.Fatalf("setup event %d did not remain in match: %+v", sequence, result)
					}
				}
			}
			body, err := qqt4HeroAction(owner.Profile.PlayerID, 3, false).MarshalNetworkBinary()
			if err != nil {
				t.Fatal(err)
			}
			payload, err := game.MarshalGameEventPayload(owner.UIN, 8, game.NotifyPlayerPutBun, body)
			if err != nil {
				t.Fatal(err)
			}
			request := testLocalRoutedPacketWithPayload(t, game.GameEventRequestCommand, 3, 0xffff, owner.Profile.PlayerID, owner.UIN, payload)
			wire, reader := net.Pipe()
			connection := &qqt2HeroGatedWrite{Conn: wire, entered: make(chan struct{}), release: make(chan struct{})}
			var released sync.Once
			unblock := func() { released.Do(func() { close(connection.release) }) }
			t.Cleanup(func() { unblock(); wire.Close(); reader.Close() })
			go io.Copy(io.Discard, reader)
			completed := make(chan bool, 1)
			go func() {
				completed <- server.handleTCPMessage(connection, ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, owner, "qqt2-hero-delayed-tcp", "local", "remote", request)
			}()
			select {
			case <-connection.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("final TCP request never reached the settlement write boundary")
			}
			resolution, concluded := battle.ConcludedResolution()
			if !concluded || resolution.WinnerTeamID != 1 {
				t.Fatalf("fourth reliable deposit was not concluded before delivery: %+v", resolution)
			}
			leaveBody := binary.BigEndian.AppendUint32(nil, owner.UIN)
			leaveBody = binary.BigEndian.AppendUint32(leaveBody, 1)
			leave := testLocalRoutedPacketWithPayload(t, game.LeaveRoomCommand, 3, 0xffff, roomID, owner.UIN, leaveBody)
			if !server.handleTCPMessage(owner.connection, ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "qqt2-hero-leave", "local", "remote", leave) {
				t.Fatal("carrier departure closed the connection")
			}
			if owner.RoomID != 0 || owner.CurrentGameID != 0 {
				t.Fatal("carrier did not leave during delayed reliable completion")
			}
			var fresh *match.CompetitiveBattle
			var thirdWire *qqt2HeroGatedWrite
			if destination == "new_match" || destination == "new_match_write_failure" {
				if err := server.createSessionRoom(owner, 8, byte(roomstate.GameTypeCompetitiveNoItem)); err != nil {
					t.Fatal(err)
				}
				third := game.DefaultPlayerProfile()
				third.PlayerID = 3
				if err := server.worldState().EnterLobby(1_000_003, third); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().JoinRoom(1_000_003, third, 8, 8, 2); err != nil {
					t.Fatal(err)
				}
				thirdSession := &connectionSession{UIN: 1_000_003, Profile: third, CurrentGameID: 122, CurrentMapID: 1210, worldUIN: 1_000_003}
				thirdSession.setRoomID(8)
				thirdWire = qqt2ObserveHeroRecipient(t, server, thirdSession)
				freshRoom, _ := server.worldState().Room(8)
				if _, err := freshRoom.SetReady(third.PlayerID, true); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().StartMatchWithID(owner.UIN, 122); err != nil {
					t.Fatal(err)
				}
				owner.CurrentGameID, owner.CurrentMapID = 122, 1210
				if err := server.replaceCompetitiveBattle(122, 1210, owner.Profile.PlayerID,
					[]match.CompetitiveParticipant{{UIN: owner.UIN, PlayerID: owner.Profile.PlayerID, RoleID: 7, TeamID: 1}, {UIN: 1_000_003, PlayerID: 3, RoleID: 8, TeamID: 2}},
					match.CompetitiveRuleConfig{ConclusionPolicy: match.CompetitiveConclusionClientRule}); err != nil {
					t.Fatal(err)
				}
				fresh, err = server.competitiveBattle(122)
				if err != nil {
					t.Fatal(err)
				}
			}
			beforeOwner := clonePlayerProfile(owner.Profile)
			if writeFailure {
				wire.Close()
			}
			unblock()
			select {
			case keep := <-completed:
				if keep == writeFailure {
					t.Fatalf("reliable request keep=%t after writeFailure=%t", keep, writeFailure)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("reliable completion did not finish after releasing the write")
			}
			state, exists := server.worldState().Room(roomID)
			if !exists || peer.CurrentGameID != 0 || state.Snapshot().Phase != roomstate.PhasePreparing {
				t.Fatalf("reliable completion stranded survivor: game=%d room_exists=%t", peer.CurrentGameID, exists)
			}
			if !reflect.DeepEqual(beforeOwner, owner.Profile) {
				t.Fatal("departed carrier received the old settlement twice")
			}
			if fresh != nil {
				newRoom, exists := server.worldState().Room(8)
				registered, lookupErr := server.competitiveBattle(122)
				if !exists || newRoom.Snapshot().Phase != roomstate.PhaseInMatch || owner.CurrentGameID != 122 || lookupErr != nil || registered != fresh {
					t.Fatal("old reliable completion consumed the carrier's new match")
				}
			}
			// Queue barriers prove all previously enqueued frames were observed.
			server.writeTCP(peerWire, "qqt2-peer-barrier", "local", "remote", []byte("barrier"), "test")
			if got := peerWire.results(); !reflect.DeepEqual(got, []uint16{roomID}) {
				t.Errorf("original survivor's GAME_OVER rooms=%v, want [%d]", got, roomID)
			}
			if got := connection.results(); len(got) != 0 {
				t.Errorf("departed producer received stale GAME_OVER: %v", got)
			}
			if thirdWire != nil {
				server.writeTCP(thirdWire, "qqt2-third-barrier", "local", "remote", []byte("barrier"), "test")
				if got := thirdWire.results(); len(got) != 0 {
					t.Errorf("new room received old GAME_OVER: %v", got)
				}
			}
			beforePeer := clonePlayerProfile(peer.Profile)
			server.completeCompetitiveTimeoutOnRoomActor(competitiveTimeoutSchedule{RoomID: roomID, GameID: gameID})
			if !reflect.DeepEqual(beforePeer, peer.Profile) {
				t.Fatal("old timeout awarded the survivor twice")
			}
		})
	}
}
