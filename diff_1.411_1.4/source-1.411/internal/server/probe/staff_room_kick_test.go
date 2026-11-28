package probe

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

// A non-staff peer has the smallest ID, so kicking the owner must promote that
// peer rather than the staff operator. Ordinary member kicks preserve ID 4.
func newStaffKickRoom(t *testing.T, identity game.PlayerIdentity, gameType byte) (*Server, map[uint16]*connectionSession, map[uint16]net.Conn) {
	t.Helper()
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	writer, err := capture.Open(t.TempDir() + "/capture.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	server.capture = writer
	t.Cleanup(func() { _ = writer.Close() })
	t.Cleanup(server.roomActors.close)
	sessions := make(map[uint16]*connectionSession)
	clients := make(map[uint16]net.Conn)
	for _, playerID := range []uint16{4, 3, 2, 1} {
		connection, client := net.Pipe()
		t.Cleanup(func() { _ = connection.Close(); _ = client.Close() })
		_ = client.SetReadDeadline(time.Now().Add(5 * time.Second))
		profile := game.DefaultPlayerProfile()
		profile.PlayerID = playerID
		if playerID == 3 {
			profile.Identity = uint32(identity)
		}
		uin := uint32(1_000_000) + uint32(playerID)
		session := &connectionSession{Profile: profile, connection: connection, connectionID: fmt.Sprint(playerID)}
		session.setUIN(uin)
		session.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xFFFF, profile.SectionID, uin))
		server.liveSessions[connection] = session
		sessions[playerID], clients[playerID] = session, client
		if playerID == 4 {
			if err := server.createSessionRoom(session, 1, gameType); err != nil {
				t.Fatal(err)
			}
		} else {
			response, joined, err := server.enterSessionRoom(session, game.EnterRoomRequest{UIN: uin, RoomID: 1, RoleID: 1})
			if err != nil || !joined {
				t.Fatalf("join player %d: %t, %v", playerID, joined, err)
			}
			if response.RoomOwnerID != 4 {
				t.Fatalf("player %d received fake room owner %d", playerID, response.RoomOwnerID)
			}
		}
	}
	return server, sessions, clients
}

func staffKickChatPacket(t *testing.T, actor *connectionSession, content string) []byte {
	t.Helper()
	encoded := gbkChatBytes(t, content)
	payload := make([]byte, game.RoomChatHeaderSize+len(encoded))
	binary.BigEndian.PutUint32(payload[0:4], actor.UIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[10:12], uint16(len(encoded)))
	copy(payload[12:], encoded)
	return testLocalRoutedPacketWithPayload(t, game.RoomChatCommand, 3, 0xFFFF, actor.RoomID, actor.UIN, payload)
}

func TestStaffRoomEntryPreservesRealOwnerAndHostControls(t *testing.T) {
	for _, identity := range []game.PlayerIdentity{game.IdentityNetAdmin, game.IdentityPatrol} {
		for _, category := range []roomstate.GameType{roomstate.GameTypeCompetitiveNoItem, roomstate.GameTypeAdventure} {
			t.Run(fmt.Sprintf("%x_%d", identity, category), func(t *testing.T) {
				server, sessions, _ := newStaffKickRoom(t, identity, byte(category))
				state, _ := server.worldState().Room(1)
				for _, session := range sessions {
					response, joined, err := server.enterSessionRoom(session, game.EnterRoomRequest{UIN: session.UIN, RoomID: 1})
					if err != nil || joined || response.RoomOwnerID != 4 {
						t.Fatalf("retained entry = owner:%d joined:%t err:%v", response.RoomOwnerID, joined, err)
					}
				}
				if _, _, err := server.worldState().StartMatch(sessions[3].UIN); err == nil {
					t.Fatal("non-owner staff acquired Start rights")
				}
				if state.Snapshot().OwnerID != 4 {
					t.Fatal("staff entry changed authoritative owner")
				}
			})
		}
	}
}

func TestStaffRoomKickDeliversAuthoritativeOwnerWithoutTakeover(t *testing.T) {
	for _, identity := range []game.PlayerIdentity{game.IdentityNetAdmin, game.IdentityPatrol} {
		for _, targetID := range []uint16{2, 4} {
			for _, privateCommand := range []bool{false, true} {
				t.Run(fmt.Sprintf("%x_target_%d_chat_%t", identity, targetID, privateCommand), func(t *testing.T) {
					server, sessions, clients := newStaffKickRoom(t, identity, byte(roomstate.GameTypeCompetitiveNoItem))
					actor, target := sessions[3], sessions[targetID]
					request := kickOffRequestPacket(t, actor, target)
					ackCommand := uint16(game.KickOffPlayerCommand)
					if privateCommand {
						request = staffKickChatPacket(t, actor, fmt.Sprintf("/qqt staff-kick %d", target.UIN))
						ackCommand = game.RoomChatCommand
					}
					reads := make(map[uint16]<-chan chatPacketRead)
					for id, client := range clients {
						count := 1
						if id == 3 || id == targetID {
							count = 2
						}
						reads[id] = readChatPackets(client, count)
					}
					config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTRoomList: true}}
					done := make(chan bool, 1)
					go func() {
						done <- server.handleTCPMessage(actor.connection, config, actor, actor.connectionID, "local", "remote", request)
					}()
					read := func(id uint16, command uint16) game.LocalPacketInspection {
						t.Helper()
						packet := <-reads[id]
						if packet.err != nil {
							t.Fatalf("player %d: %v", id, packet.err)
						}
						inspection, err := game.InspectLocalPacket(packet.packet)
						if err != nil || inspection.Command != command || inspection.EnvelopeUIN != sessions[id].UIN || inspection.SectionID != 1 {
							t.Fatalf("player %d packet: %+v, %v", id, inspection, err)
						}
						return inspection
					}
					ack := read(3, ackCommand)
					if len(ack.Payload) != 2 || binary.BigEndian.Uint16(ack.Payload) != 0 {
						t.Fatalf("staff ACK = %x", ack.Payload)
					}
					read(targetID, game.KickOffRoomNotifyCommand)
					wantOwner := uint16(4)
					if targetID == 4 {
						wantOwner = 1
					}
					for id := range sessions {
						leave := read(id, game.LeaveRoomNotifyCommand)
						if len(leave.Payload) != 8 || binary.BigEndian.Uint16(leave.Payload[0:2]) != targetID || binary.BigEndian.Uint16(leave.Payload[2:4]) != wantOwner {
							t.Fatalf("player %d received wrong owner: %x", id, leave.Payload)
						}
					}
					if !<-done {
						t.Fatal("staff action closed the operator connection")
					}
					state, _ := server.worldState().Room(1)
					if state.Snapshot().OwnerID != wantOwner || len(state.Snapshot().Members) != 3 || target.RoomID != 0 || target.liveRoomID.Load() != 0 {
						t.Fatal("kick left incorrect membership or host")
					}
				})
			}
		}
	}
}

func TestStaffRoomKickPrivateCommandKeepsAuthorizationGuards(t *testing.T) {
	for _, test := range []struct {
		name           string
		identity       game.PlayerIdentity
		content        string
		targetIdentity game.PlayerIdentity
		active         bool
	}{
		{name: "ordinary", content: "/qqt staff-kick 1000002"},
		{name: "referee", identity: game.IdentityReferee, content: "/qqt staff-kick 1000002"},
		{name: "outranked", identity: game.IdentityPatrol, targetIdentity: game.IdentityNetAdmin, content: "/qqt staff-kick 1000002"},
		{name: "active match", identity: game.IdentityNetAdmin, active: true, content: "/qqt staff-kick 1000002"},
		{name: "self", identity: game.IdentityNetAdmin, content: "/qqt staff-kick 1000003"},
		{name: "outside room", identity: game.IdentityNetAdmin, content: "/qqt staff-kick 2000000"},
		{name: "overflow", identity: game.IdentityNetAdmin, content: "/qqt staff-kick 4294967296"},
		{name: "extra argument", identity: game.IdentityNetAdmin, content: "/qqt staff-kick 1000002 force"},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, sessions, _ := newStaffKickRoom(t, test.identity, byte(roomstate.GameTypeCompetitiveNoItem))
			actor, target := sessions[3], sessions[2]
			target.Profile.Identity = uint32(test.targetIdentity)
			state, _ := server.worldState().Room(1)
			if test.active {
				if _, err := state.StartMatch(99); err != nil {
					t.Fatal(err)
				}
			}
			packet := staffKickChatPacket(t, actor, test.content)
			result := server.handleChatMessage(actor, actor.connectionID, packet)
			if !result.handled || len(result.response) == 0 || !strings.Contains(result.result, "rejected") {
				t.Fatalf("rejected command result = %+v", result)
			}
			if state.Snapshot().OwnerID != 4 || len(state.Snapshot().Members) != 4 || target.liveRoomID.Load() != 1 {
				t.Fatal("unauthorized command changed membership or ownership")
			}
		})
	}
}

func TestNonOwnerCannotKickEvenWhenStoredTargetIsStaff(t *testing.T) {
	for _, identity := range []game.PlayerIdentity{0, game.IdentityPurpleDiamond} {
		for _, storedStaff := range []bool{false, true} {
			t.Run(fmt.Sprintf("actor_%x_stored_staff_%t", identity, storedStaff), func(t *testing.T) {
				server, sessions, _ := newStaffKickRoom(t, identity, byte(roomstate.GameTypeCompetitiveNoItem))
				actor, target := sessions[3], sessions[2]
				store, err := persistence.OpenPlayerStore(t.TempDir() + "/players.sqlite")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = store.Close() })
				server.playerStore = store
				stored := target.Profile
				if storedStaff {
					stored.Identity = uint32(game.IdentityNetAdmin)
					target.Profile.Identity = 0
				} else {
					stored.Identity = 0
					target.Profile.Identity = uint32(game.IdentityNetAdmin)
				}
				if err := store.Save(t.Context(), target.UIN, stored); err != nil {
					t.Fatal(err)
				}
				packet := kickOffRequestPacket(t, actor, target)
				result := server.handleKickOffPlayerMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, actor, actor.connectionID, packet)
				if result.result == "qqt_room_kick_success" {
					t.Fatalf("non-owner gained permission from target identity: %+v", result)
				}
				state, _ := server.worldState().Room(1)
				wantMembers := 4
				if snapshot := state.Snapshot(); snapshot.OwnerID != 4 || len(snapshot.Members) != wantMembers {
					t.Fatalf("wrong membership or owner: %+v", snapshot)
				}
			})
		}
	}
}
