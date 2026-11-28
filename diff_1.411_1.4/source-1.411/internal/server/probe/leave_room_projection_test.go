package probe

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestLeaveRoomTCPAcknowledgesRecoveredAndRepeatedDeparture(t *testing.T) {
	for _, tc := range []struct {
		name         string
		recoverRoom  bool
		missingLobby bool
		ownerLeaves  bool
		emptyRoom    bool
	}{
		{name: "normal"},
		{name: "recover missing connection room", recoverRoom: true},
		{name: "missing lobby presence and owner handoff", missingLobby: true, ownerLeaves: true},
		{name: "missing lobby presence and last player", missingLobby: true, ownerLeaves: true, emptyRoom: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, owner, peer, _, _ := teamSyncFixture(t, !tc.emptyRoom)
			t.Cleanup(server.roomLobbyPushes.close)
			t.Cleanup(server.roomLobbyCache.close)
			leaving, remaining := peer, owner
			if tc.ownerLeaves {
				leaving, remaining = owner, peer
			}
			leavingFrames := recordHandoffFrames(t, server, leaving)
			remainingFrames := recordHandoffFrames(t, server, remaining)
			roomID := leaving.RoomID
			request := leaving.packetTemplate()
			world := server.worldState()
			if tc.recoverRoom {
				leaving.setRoomID(0)
				if route, ok := server.roomActorRouteForTCP(leaving, request); !ok || route != roomID {
					t.Fatalf("leave routed to %d/%t, want room %d", route, ok, roomID)
				}
			}
			if tc.missingLobby {
				world.LeaveLobby(leaving.UIN, leaving.Profile.SectionID)
			}
			config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTRoomList: true}}
			dispatch := func() {
				t.Helper()
				if !server.handleTCPMessage(leaving.connection, config, leaving, "leave", "local", "remote", request) {
					t.Fatal("leave closed the game connection")
				}
				ack := readLeaveTestFrame(t, leavingFrames)
				if ack.Command != game.LeaveRoomCommand || !bytes.Equal(ack.Payload, []byte{0, 0}) || ack.SectionID != roomID {
					t.Fatalf("wrong leave acknowledgement: command=%04X route=%d room=%d payload=%x", ack.Command, ack.Route, ack.SectionID, ack.Payload)
				}
			}
			dispatch()
			if _, _, joined := world.PlayerRoom(leaving.UIN); joined || leaving.RoomID != 0 || leaving.liveRoomID.Load() != 0 {
				t.Fatal("departure retained membership")
			}
			state, active := world.Room(roomID)
			if tc.emptyRoom {
				if active {
					t.Fatal("last departure retained an empty room")
				}
			} else {
				notice := readLeaveTestFrame(t, remainingFrames)
				if notice.Command != game.LeaveRoomNotifyCommand || notice.SectionID != roomID || len(notice.Payload) != 8 ||
					binary.BigEndian.Uint16(notice.Payload[:2]) != leaving.Profile.PlayerID ||
					binary.BigEndian.Uint16(notice.Payload[2:4]) != remaining.Profile.PlayerID {
					t.Fatalf("wrong peer departure notification: command=%04X room=%d payload=%x", notice.Command, notice.SectionID, notice.Payload)
				}
				if !active || state.Snapshot().OwnerID != remaining.Profile.PlayerID {
					t.Fatal("remaining room did not preserve its owner")
				}
			}
			lobby, err := world.LobbySnapshot(leaving.Profile.SectionID, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.emptyRoom {
				if len(lobby.Rooms) != 0 {
					t.Fatal("empty room still advertised in the lobby")
				}
			} else if len(lobby.Rooms) != 1 || lobby.Rooms[0].Players != 1 || lobby.Rooms[0].OwnerID != remaining.Profile.PlayerID {
				t.Fatalf("lobby did not reflect departure: %+v", lobby.Rooms)
			}

			dispatch()
			// A TCP fence drains notifications queued by both requests. The
			// duplicate ACK must not generate a second leave notice.
			fence := testLocalRoutedPacketWithPayload(t, game.HelloCommand, 3, 0xffff, roomID, remaining.UIN, nil)
			if !server.writeTCP(remaining.connection, "fence", "local", "remote", fence, "leave-test-fence") {
				t.Fatal("could not write peer fence")
			}
			if next := readLeaveTestFrame(t, remainingFrames); next.Command != game.HelloCommand {
				t.Fatalf("duplicate departure notified peer: %04X", next.Command)
			}
		})
	}
}

func readLeaveTestFrame(t *testing.T, frames <-chan []byte) game.LocalPacketInspection {
	t.Helper()
	select {
	case frame := <-frames:
		inspection, err := game.InspectLocalPacket(frame)
		if err != nil {
			t.Fatal(err)
		}
		return inspection
	case <-time.After(2 * time.Second):
		t.Fatal("expected a TCP frame")
		return game.LocalPacketInspection{}
	}
}

func TestCurrentRoomOwnerAfterNonOwnerDepartureKeepsExistingOwner(t *testing.T) {
	server := &Server{}
	one := game.DefaultPlayerProfile()
	two := game.DefaultPlayerProfile()
	two.PlayerID = 2
	if err := server.worldState().EnterLobby(1_000_001, one); err != nil {
		t.Fatal(err)
	}
	if err := server.worldState().EnterLobby(1_000_002, two); err != nil {
		t.Fatal(err)
	}
	created, err := server.worldState().CreateRoom(1_000_001, one, roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeAdventure}, roomstate.Properties{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().JoinRoom(1_000_002, two, created.RoomID, two.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	departure, err := server.worldState().LeaveRoom(1_000_002, roomstate.LeaveVoluntary)
	if err != nil {
		t.Fatal(err)
	}
	if departure.NewOwnerID != 0 {
		t.Fatalf("domain transition owner = %d, want unchanged marker 0", departure.NewOwnerID)
	}
	ownerID, err := server.currentRoomOwnerAfterDeparture(created.RoomID, departure)
	if err != nil || ownerID != one.PlayerID {
		t.Fatalf("wire current owner = %d, err=%v, want %d", ownerID, err, one.PlayerID)
	}
}

func TestCurrentRoomOwnerAfterOwnerDepartureUsesMigratedOwner(t *testing.T) {
	server := &Server{}
	one := game.DefaultPlayerProfile()
	two := game.DefaultPlayerProfile()
	two.PlayerID = 2
	if err := server.worldState().EnterLobby(1_000_001, one); err != nil {
		t.Fatal(err)
	}
	if err := server.worldState().EnterLobby(1_000_002, two); err != nil {
		t.Fatal(err)
	}
	created, err := server.worldState().CreateRoom(1_000_001, one, roomstate.MatchSettings{Map: roomstate.RandomMapSelection(), GameType: roomstate.GameTypeAdventure}, roomstate.Properties{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = server.worldState().JoinRoom(1_000_002, two, created.RoomID, two.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	departure, err := server.worldState().LeaveRoom(1_000_001, roomstate.LeaveVoluntary)
	if err != nil {
		t.Fatal(err)
	}
	ownerID, err := server.currentRoomOwnerAfterDeparture(created.RoomID, departure)
	if err != nil || ownerID != two.PlayerID {
		t.Fatalf("wire migrated owner = %d, err=%v, want %d", ownerID, err, two.PlayerID)
	}
}
