package probe

import (
	"fmt"
	"io"
	"net"
	"testing"

	"qqtang/internal/protocol/game"
)

// These tests use the ordinary Go room, battle, TCP-owner and lease objects.
// No native client, player database or external server is opened.
func qqt2LeaseDepartureFixture(t *testing.T, active bool) (*Server, *connectionSession, *connectionSession) {
	t.Helper()
	server, owner, peer := newRoomPeerUDPTestServer(t)
	server.authenticationState = newAuthenticationState()
	if active {
		if _, err := server.worldState().SetReady(peer.UIN, true); err != nil {
			t.Fatal(err)
		}
		const gameID uint32 = 91001
		if _, err := server.worldState().StartMatchWithID(owner.UIN, gameID); err != nil {
			t.Fatal(err)
		}
		participants, err := server.localAdventureParticipants(owner)
		if err != nil {
			t.Fatal(err)
		}
		if err := server.replaceAdventureBattle(gameID, 1649, owner.Profile.PlayerID, participants); err != nil {
			t.Fatal(err)
		}
		server.projectRoomMatch(owner.RoomID, gameID, 1649)
	}
	peer.mu.Lock()
	server.rememberAuthenticatedSession(peer, peer.remoteAddress)
	peer.mu.Unlock()
	lease, ok := server.authenticatedSession(peer.remoteAddress, peer.UIN)
	if !ok || lease.RoomID != peer.RoomID || lease.Profile.PlayerID != peer.Profile.PlayerID {
		t.Fatalf("fixture lease: ok=%v lease=%+v", ok, lease)
	}
	return server, owner, peer
}

func qqt2LeaseRegisterConnection(t *testing.T, server *Server, name string) *connectionSession {
	t.Helper()
	connection, client := net.Pipe()
	t.Cleanup(func() {
		server.unregisterLiveSession(connection)
		connection.Close()
		client.Close()
	})
	go io.Copy(io.Discard, client)
	session := &connectionSession{}
	if !server.registerLiveSession(session, connection, name, "127.0.0.1:18000", "127.0.0.1:42002") {
		t.Fatal("fixture replacement registration failed")
	}
	return session
}

func qqt2LeaseOccupyOldActor(t *testing.T, server *Server, oldID uint16) {
	t.Helper()
	other := qqt2LeaseRegisterConnection(t, server, "different-account")
	other.Profile = game.DefaultPlayerProfile()
	other.Profile.PlayerID = oldID
	if !server.claimLiveUIN(other, 1_000_099) || other.routingPlayerID() != oldID {
		t.Fatalf("fixture legitimate actor reuse failed: id=%d want=%d", other.routingPlayerID(), oldID)
	}
}

func qqt2LeaseResume(t *testing.T, server *Server, session *connectionSession, uin uint32, path string) bool {
	t.Helper()
	if path == "config_request" {
		err := server.bindSessionContinuation(session, uin)
		t.Logf("ACTUAL_LEASE_RESUME path=%s err=%v room=%d game=%d stage=%d map=%d player=%d", path, err, session.RoomID, session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID, session.routingPlayerID())
		return err == nil
	}
	session.mu.Lock()
	ok := server.claimLiveUINFromLease(session, session.remoteAddress, uin)
	session.mu.Unlock()
	t.Logf("ACTUAL_LEASE_RESUME path=%s ok=%v room=%d game=%d stage=%d map=%d player=%d", path, ok, session.RoomID, session.CurrentGameID, session.CurrentStageGameID, session.CurrentMapID, session.routingPlayerID())
	return ok
}

func TestQQT2DepartureLeaseResumesOnlyLobby(t *testing.T) {
	for _, path := range []string{"config_request", "login"} {
		for _, active := range []bool{false, true} {
			for _, occupied := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/active_%t/reused_id_%t", path, active, occupied), func(t *testing.T) {
					server, _, previous := qqt2LeaseDepartureFixture(t, active)
					uin, oldRoom, oldID := previous.UIN, previous.RoomID, previous.Profile.PlayerID
					// This is the real handleTCP cleanup order: domain departure first,
					// transport unregister second. No membership map is fabricated.
					previous.mu.Lock()
					server.handleConnectionDeparture(previous, "departed-primary")
					previous.mu.Unlock()
					server.unregisterLiveSession(previous.connection)
					if _, _, present := server.worldState().PlayerRoom(uin); present {
						t.Fatal("fixture actual departure retained authoritative membership")
					}
					if occupied {
						qqt2LeaseOccupyOldActor(t, server, oldID)
					}
					next := qqt2LeaseRegisterConnection(t, server, "lease-replacement")
					if !qqt2LeaseResume(t, server, next, uin, path) {
						t.Fatal("DEPARTURE_LEASE_REJECTED_LOBBY_RECONNECT: a departed member must not require its retired room actor ID")
					}
					if next.RoomID != 0 || next.liveRoomID.Load() != 0 || next.CurrentGameID != 0 || next.CurrentStageGameID != 0 || next.CurrentMapID != 0 {
						t.Fatalf("DEPARTURE_LEASE_RESTORED_STALE_TOPOLOGY: old room=%d resumed room=%d/live=%d game=%d stage=%d map=%d", oldRoom, next.RoomID, next.liveRoomID.Load(), next.CurrentGameID, next.CurrentStageGameID, next.CurrentMapID)
					}
					if next.liveUIN.Load() != uin || next.routingPlayerID() == 0 || occupied && next.routingPlayerID() == oldID {
						t.Fatalf("lobby resume lost authenticated or temporary identity: uin=%d player=%d", next.liveUIN.Load(), next.routingPlayerID())
					}
					if _, _, present := server.worldState().PlayerRoom(uin); present {
						t.Fatal("lease restore must not manufacture a room member")
					}
				})
			}
		}
	}
}

func TestQQT2AuthoritativeRoomLeaseKeepsExactActor(t *testing.T) {
	for _, path := range []string{"config_request", "login"} {
		for _, occupied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reused_id_%t", path, occupied), func(t *testing.T) {
				server, _, previous := qqt2LeaseDepartureFixture(t, true)
				uin, roomID, gameID, stageID, mapID, oldID := previous.UIN, previous.RoomID, previous.CurrentGameID, previous.CurrentStageGameID, previous.CurrentMapID, previous.Profile.PlayerID
				// Deliberately keep the authoritative member, to distinguish a
				// valid room lease from the completed departure tested above.
				server.unregisterLiveSession(previous.connection)
				if _, _, present := server.worldState().PlayerRoom(uin); !present {
					t.Fatal("fixture did not retain authoritative member")
				}
				if occupied {
					qqt2LeaseOccupyOldActor(t, server, oldID)
				}
				next := qqt2LeaseRegisterConnection(t, server, "room-lease-replacement")
				ok := qqt2LeaseResume(t, server, next, uin, path)
				if occupied {
					if ok || next.liveUIN.Load() != 0 {
						t.Fatal("valid room member must not be rebound to another actor ID")
					}
					return
				}
				if !ok || next.RoomID != roomID || next.liveRoomID.Load() != uint32(roomID) || next.CurrentGameID != gameID || next.CurrentStageGameID != stageID || next.CurrentMapID != mapID || next.routingPlayerID() != oldID {
					t.Fatalf("valid authoritative room lease lost context: ok=%v room=%d game=%d stage=%d map=%d player=%d", ok, next.RoomID, next.CurrentGameID, next.CurrentStageGameID, next.CurrentMapID, next.routingPlayerID())
				}
			})
		}
	}
}
