package probe

import (
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/capture"
	"qqtang/internal/protocol/game"
)

var roomOwnerKickCases = []struct {
	name        string
	ownerPurple bool
	ready       bool
	purple      bool
	antiKick    bool
	protected   bool
}{
	{name: "ordinary owner unready ordinary"},
	{name: "ordinary owner ready ordinary", ready: true},
	{name: "ordinary owner unready purple", purple: true},
	{name: "ordinary owner ready purple", ready: true, purple: true},
	{name: "purple owner unready ordinary", ownerPurple: true},
	{name: "purple owner ready ordinary", ownerPurple: true, ready: true},
	{name: "purple owner unready purple", ownerPurple: true, purple: true},
	{name: "purple owner ready purple", ownerPurple: true, ready: true, purple: true},
	{name: "ordinary owner unready anti kick card", antiKick: true, protected: true},
	{name: "ordinary owner ready anti kick card", ready: true, antiKick: true, protected: true},
	{name: "purple owner unready anti kick card", ownerPurple: true, antiKick: true},
	{name: "purple owner ready anti kick card", ownerPurple: true, ready: true, antiKick: true, protected: true},
}

func TestRoomOwnerKickDependsOnReadyStateAndProtection(t *testing.T) {
	for _, test := range roomOwnerKickCases {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
			owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile()}
			if test.ownerPurple {
				owner.Profile.Identity = uint32(game.IdentityPurpleDiamond)
			}
			owner.setUIN(owner.UIN)
			if err := server.createSessionRoom(owner, 1, 2); err != nil {
				t.Fatal(err)
			}
			memberProfile := game.DefaultPlayerProfile()
			memberProfile.PlayerID = 2
			if test.purple {
				memberProfile.Identity = uint32(game.IdentityPurpleDiamond)
			}
			if test.antiKick {
				memberProfile.Inventory = append(memberProfile.Inventory, game.NewPermanentItemInfo(antiKickCardItemID, 1))
			}
			member := &connectionSession{UIN: 1_000_002, Profile: memberProfile}
			member.setUIN(member.UIN)
			if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
				t.Fatal(err)
			}
			if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, member.Profile.GameInfo.RoleID, 1); err != nil {
				t.Fatal(err)
			}
			member.setRoomID(owner.RoomID)
			member.worldUIN = member.UIN
			if test.ready {
				if _, err := server.worldState().SetReady(member.UIN, true); err != nil {
					t.Fatal(err)
				}
			}
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			server.liveSessions[serverSide] = member

			request := kickOffRequestPacket(t, owner, member)
			result := server.handleRoomMessage(ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}, owner, "owner", request)
			if !result.handled || len(result.response) == 0 {
				t.Fatalf("kick result = %+v", result)
			}
			inspection, err := game.InspectLocalPacket(result.response)
			if err != nil {
				t.Fatal(err)
			}
			want := game.KickOffPlayerSuccess
			if test.protected {
				want = game.KickOffPlayerFailed
			}
			if got := binary.BigEndian.Uint16(inspection.Payload); got != uint16(want) {
				t.Fatalf("kick response = %d, want %d", got, want)
			}
			room, active := server.worldState().Room(owner.RoomID)
			if !active {
				t.Fatal("room was removed")
			}
			wantMembers := 1
			if test.protected {
				wantMembers = 2
			}
			if got := len(room.Snapshot().Members); got != wantMembers {
				t.Fatalf("room has %d members, want %d", got, wantMembers)
			}
		})
	}
}

func TestRoomOwnerKickDoesNotRelockDispatchActor(t *testing.T) {
	server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
	owner := &connectionSession{UIN: 1_000_001, Profile: game.DefaultPlayerProfile(), connectionID: "owner"}
	owner.setUIN(owner.UIN)
	if err := server.createSessionRoom(owner, 1, 2); err != nil {
		t.Fatal(err)
	}
	memberProfile := game.DefaultPlayerProfile()
	memberProfile.PlayerID = 2
	member := &connectionSession{UIN: 1_000_002, Profile: memberProfile, connectionID: "member"}
	member.setUIN(member.UIN)
	if err := server.worldState().EnterLobby(member.UIN, member.Profile); err != nil {
		t.Fatal(err)
	}
	if _, err := server.worldState().JoinRoom(member.UIN, member.Profile, owner.RoomID, member.Profile.GameInfo.RoleID, 1); err != nil {
		t.Fatal(err)
	}
	member.setRoomID(owner.RoomID)
	member.worldUIN = member.UIN
	ownerServer, ownerClient := net.Pipe()
	memberServer, memberClient := net.Pipe()
	defer ownerServer.Close()
	defer ownerClient.Close()
	defer memberServer.Close()
	defer memberClient.Close()
	server.liveSessions[ownerServer] = owner
	server.liveSessions[memberServer] = member
	request := kickOffRequestPacket(t, owner, member)
	config := ListenerConfig{Response: ResponseConfig{QQTRoomList: true}}

	// The production TCP loop owns actor.mu for the whole dispatch. Target
	// lookup must therefore use the atomic live identity and never walk back
	// into the already locked owner session.
	owner.mu.Lock()
	done := make(chan protocolMessageResult, 1)
	go func() {
		done <- server.handleKickOffPlayerMessage(config, owner, owner.connectionID, request)
	}()
	select {
	case result := <-done:
		owner.mu.Unlock()
		if !result.handled || result.result != "qqt_room_kick_success" {
			t.Fatalf("locked-actor kick result = %+v", result)
		}
	case <-time.After(time.Second):
		owner.mu.Unlock()
		t.Fatal("kick handler relocked the dispatch actor")
	}
}

func kickOffRequestPacket(t *testing.T, owner, target *connectionSession) []byte {
	t.Helper()
	payload := make([]byte, 14)
	binary.BigEndian.PutUint32(payload[0:4], owner.UIN)
	binary.BigEndian.PutUint32(payload[4:8], 123)
	binary.BigEndian.PutUint16(payload[8:10], target.Profile.PlayerID)
	binary.BigEndian.PutUint32(payload[10:14], target.UIN)
	return testLocalRoutedPacketWithPayload(t, game.KickOffPlayerCommand, 3, 0xFFFF, owner.RoomID, owner.UIN, payload)
}

// Exercise production dispatch and delivery: the owner receives an ACK, the
// target returns to the lobby, and every remaining client removes its seat.
func TestRoomKickDeliversLeaveNotificationToTarget(t *testing.T) {
	for _, test := range roomOwnerKickCases {
		t.Run(test.name, func(t *testing.T) {
			server := &Server{logWriter: io.Discard, liveSessions: make(map[net.Conn]*connectionSession)}
			captureWriter, err := capture.Open(t.TempDir() + "/capture.jsonl")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = captureWriter.Close() })
			t.Cleanup(server.roomActors.close)
			server.capture = captureWriter
			newSession := func(uin uint32, profile game.PlayerProfile, name string) (*connectionSession, net.Conn) {
				connection, client := net.Pipe()
				t.Cleanup(func() { _ = connection.Close(); _ = client.Close() })
				if err := client.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatal(err)
				}
				session := &connectionSession{Profile: profile, connection: connection, connectionID: name, localAddress: "local", remoteAddress: "remote"}
				session.setUIN(uin)
				server.liveSessions[connection] = session
				// Each notification must use its recipient's account and packet template.
				session.notePacket(testLocalRoutedPacket(t, game.PlayerListCommand, 2, 0xFFFF, profile.SectionID, uin))
				return session, client
			}
			ownerProfile := game.DefaultPlayerProfile()
			if test.ownerPurple {
				ownerProfile.Identity = uint32(game.IdentityPurpleDiamond)
			}
			owner, ownerClient := newSession(1_000_001, ownerProfile, "owner")
			if err := server.createSessionRoom(owner, 1, 2); err != nil {
				t.Fatal(err)
			}
			memberProfile := game.DefaultPlayerProfile()
			memberProfile.PlayerID = 2
			if test.purple {
				memberProfile.Identity = uint32(game.IdentityPurpleDiamond)
			}
			if test.antiKick {
				memberProfile.Inventory = append(memberProfile.Inventory, game.NewPermanentItemInfo(antiKickCardItemID, 1))
			}
			member, memberClient := newSession(1_000_002, memberProfile, "member")
			peerProfile := game.DefaultPlayerProfile()
			peerProfile.PlayerID = 3
			peer, peerClient := newSession(1_000_003, peerProfile, "peer")
			for index, session := range []*connectionSession{member, peer} {
				if err := server.worldState().EnterLobby(session.UIN, session.Profile); err != nil {
					t.Fatal(err)
				}
				if _, err := server.worldState().JoinRoom(session.UIN, session.Profile, owner.RoomID, session.Profile.GameInfo.RoleID, byte(index+1)); err != nil {
					t.Fatal(err)
				}
				session.setRoomID(owner.RoomID)
				session.worldUIN = session.UIN
			}
			if test.ready {
				if _, err := server.worldState().SetReady(member.UIN, true); err != nil {
					t.Fatal(err)
				}
			}

			ownerPacketCount := 2
			if test.protected {
				ownerPacketCount = 1
			}
			ownerPackets := readChatPackets(ownerClient, ownerPacketCount)
			request := kickOffRequestPacket(t, owner, member)
			config := ListenerConfig{Response: ResponseConfig{QQTLoginSuccess: true, QQTRoomList: true}}
			done := make(chan bool, 1)
			go func() {
				done <- server.handleTCPMessage(owner.connection, config, owner, owner.connectionID, owner.localAddress, owner.remoteAddress, request)
			}()
			readPacket := func(packets <-chan chatPacketRead, recipient *connectionSession, command uint16) game.LocalPacketInspection {
				t.Helper()
				read := <-packets
				if read.err != nil {
					t.Fatalf("%s read command 0x%04X: %v", recipient.connectionID, command, read.err)
				}
				inspection, err := game.InspectLocalPacket(read.packet)
				if err != nil {
					t.Fatal(err)
				}
				if inspection.Command != command || inspection.EnvelopeUIN != recipient.UIN || inspection.Route != 3 || inspection.SectionID != owner.RoomID {
					t.Fatalf("%s received wrong command or routing: %+v", recipient.connectionID, inspection)
				}
				return inspection
			}
			response := readPacket(ownerPackets, owner, game.KickOffPlayerCommand)
			if test.protected {
				if len(response.Payload) != 2 || binary.BigEndian.Uint16(response.Payload) != uint16(game.KickOffPlayerFailed) {
					t.Fatalf("owner kick response = %x, want failure", response.Payload)
				}
				select {
				case keepConnection := <-done:
					if !keepConnection {
						t.Fatal("rejected kick closed the owner's connection")
					}
				case <-time.After(time.Second):
					t.Fatal("rejected kick dispatch did not finish")
				}
				state, active := server.worldState().Room(owner.RoomID)
				if !active || len(state.Snapshot().Members) != 3 || member.RoomID != owner.RoomID || member.liveRoomID.Load() != uint32(owner.RoomID) {
					t.Fatal("rejected kick changed room membership")
				}
				return
			}
			if len(response.Payload) != 2 || binary.BigEndian.Uint16(response.Payload) != uint16(game.KickOffPlayerSuccess) {
				t.Fatalf("owner kick response = %x, want success", response.Payload)
			}
			memberPackets := readChatPackets(memberClient, 2)
			peerPackets := readChatPackets(peerClient, 1)
			kicked := readPacket(memberPackets, member, game.KickOffRoomNotifyCommand)
			if len(kicked.Payload) != 9 || binary.BigEndian.Uint16(kicked.Payload[2:4]) != owner.RoomID || binary.BigEndian.Uint32(kicked.Payload[4:8]) != member.UIN {
				t.Fatalf("target kick notification = %x", kicked.Payload)
			}
			for _, recipient := range []struct {
				session *connectionSession
				packets <-chan chatPacketRead
			}{{member, memberPackets}, {peer, peerPackets}, {owner, ownerPackets}} {
				leave := readPacket(recipient.packets, recipient.session, game.LeaveRoomNotifyCommand)
				if len(leave.Payload) != 8 || binary.BigEndian.Uint16(leave.Payload[0:2]) != member.Profile.PlayerID || binary.BigEndian.Uint16(leave.Payload[2:4]) != owner.Profile.PlayerID {
					t.Fatalf("%s leave notification = %x", recipient.session.connectionID, leave.Payload)
				}
			}
			select {
			case keepConnection := <-done:
				if !keepConnection {
					t.Fatal("kick closed the owner's connection")
				}
			case <-time.After(time.Second):
				t.Fatal("kick dispatch did not finish")
			}
			if member.RoomID != 0 || member.liveRoomID.Load() != 0 {
				t.Fatal("kicked target still routes to the room")
			}
			state, active := server.worldState().Room(owner.RoomID)
			if !active || len(state.Snapshot().Members) != 2 {
				t.Fatal("kick did not preserve the remaining room members")
			}
			for _, remaining := range state.Snapshot().Members {
				if remaining.PlayerID == member.Profile.PlayerID {
					t.Fatal("kicked target is still a room member")
				}
			}
		})
	}
}

func frameLocalPackets(buf []byte) [][]byte {
	var packets [][]byte
	offset := 0
	for offset+4 <= len(buf) {
		total := int(binary.BigEndian.Uint32(buf[offset : offset+4]))
		if total <= 0 || offset+total > len(buf) {
			break
		}
		packets = append(packets, buf[offset:offset+total])
		offset += total
	}
	return packets
}
