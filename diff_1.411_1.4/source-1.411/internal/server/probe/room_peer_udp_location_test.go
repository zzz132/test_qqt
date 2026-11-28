package probe

import (
	"bytes"
	"net"
	"testing"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestRoomPeerUDPRejectionDistinguishesRoomAndIdentityFailures(t *testing.T) {
	for _, scenario := range []struct{ name, reason string }{
		{"sender number", "sender_player_mismatch"}, {"target number", "target_player_mismatch"},
		{"target offline", "target_unavailable"}, {"different room", "room_mismatch"},
		{"lobby sender", "room_mismatch"}, {"missing room", "room_missing"},
		{"missing member", "membership_missing"}, {"closed sender", "sender_unavailable"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server, actor, peer := newRoomPeerUDPTestServer(t)
			data := encodeRoomPeerUDPTest(t, actor, peer, 40001)
			packet, err := game.DecodeLegacyUDPControlPacket(data)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario.name {
			case "sender number":
				packet.Header.PlayerID++
			case "target number":
				packet.RoomPeer.TargetPlayerID++
			case "target offline":
				peer.liveUIN.Store(0)
			case "different room":
				peer.liveRoomID.Store(8)
			case "lobby sender":
				actor.liveRoomID.Store(0)
			case "missing room":
				actor.liveRoomID.Store(77)
				peer.liveRoomID.Store(77)
			case "missing member":
				if _, err := server.worldState().LeaveRoom(peer.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "closed sender":
				actor.transportClosed.Store(true)
			}
			endpoint := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 40001}
			validation, err := server.validateRoomPeerUDPSender(packet, endpoint)
			if err == nil || validation.Reason != scenario.reason {
				t.Fatalf("validation: %+v / %v", validation, err)
			}
			if scenario.name == "lobby sender" && (validation.SenderRoomID == nil || *validation.SenderRoomID != 0) {
				t.Fatal("known lobby omitted as unknown")
			}
			var output bytes.Buffer
			server.logWriter = &output
			server.handleLegacyUDPRoomPeer(nil, "test", "datagram-sample", "127.0.0.1:8000", endpoint, packet, data)
			events := decodeDiagnosticEvents(t, &output)
			if len(events) != 1 || events[0].RejectReason != scenario.reason || events[0].TargetAccountID != "1000002" || events[0].RemoteAddress != endpoint.String() {
				t.Fatalf("reject log: %+v", events)
			}
			if scenario.name != "closed sender" && (events[0].SessionRoomID == nil || *events[0].SessionRoomID != *validation.SenderRoomID) {
				t.Fatal("lost authenticated sender room")
			}
			if len(server.roomPeerUDPEndpoints) != 0 {
				t.Fatal("rejected endpoint was registered")
			}
		})
	}
}

func TestLegacyUDPSenderRejectsClosedCachedPresence(t *testing.T) {
	server, actor, _ := newRoomPeerUDPTestServer(t)
	server.roomPeerUDPPresence[actor.UIN] = roomPeerUDPEndpoint{Session: actor}
	actor.transportClosed.Store(true)
	if _, err := server.validateLegacyUDPSender(game.LegacyUDPControlHeader{UIN: actor.UIN, PlayerID: actor.routingPlayerID()}, &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 40001}); err == nil {
		t.Fatal("closed cached UDP owner accepted")
	}
}
