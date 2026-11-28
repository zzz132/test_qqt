package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Exercise the ordinary Go listener entry with synthetic input and loopback
// recipients. No external endpoint, sample executable or game process is used.
func TestQQT4UDPRejectionBudgetAtDatagramEntry(t *testing.T) {
	for _, tc := range []struct {
		name, event, result string
	}{
		{"presence_checksum", "legacy_udp_control_rejected", "invalid_packet"},
		{"multicast_checksum", "legacy_udp_control_rejected", "invalid_packet"},
		{"room_peer_checksum", "legacy_udp_control_rejected", "invalid_packet"},
		{"handshake_checksum", "room_peer_udp_handshake_rejected", "invalid_packet"},
		{"presence_unknown_sender", "legacy_udp_presence", "lease_touched_unregistered"},
		{"handshake_request_unknown_sender", "room_peer_udp_handshake_rejected", "unauthorized"},
		{"handshake_response_unknown_sender", "room_peer_udp_handshake_rejected", "unauthorized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			f.server.capture = nil // Normal service mode, without opt-in packet capture.
			f.server.config.MaxPacketSize = game.LegacyUDPMaxDatagramSize
			f.server.config.LogLevel = "info"
			valid := qqt4WaitingPayload(t, game.RoomPlayerMoveInfoEvent, 17, 0)
			f.send(t, valid, 10)
			f.read(t, valid, true)
			f.log.Reset()
			before := qqt4UDPBindingCounts(f.server)
			const requests = 512
			for i := range requests {
				wire := qqt4UDPRejectedControl(t, f, tc.name, uint32(9_000_000+i))
				// Vary source and UIN: diagnostics must not allocate a sender map.
				remote := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 20000 + i}
				f.server.handleUDPDatagram(f.listener, ListenerConfig{Name: "qqt4-rejection-test"}, f.listener.LocalAddr().String(), udpReceivedPacket{remote: remote, data: wire, length: len(wire)})
			}
			if got := qqt4UDPBindingCounts(f.server); got != before {
				t.Errorf("rejected senders created routing state: before=%v after=%v", before, got)
			}
			f.server.roomPeerUDPMu.Lock()
			high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
			f.server.roomPeerUDPMu.Unlock()
			if high != 10 {
				t.Errorf("rejected control consumed a live sender sequence: %d", high)
			}
			f.read(t, nil, false)
			events := qqt4UDPRejectionLog(t, &f.log)
			if len(events) != 1 {
				t.Errorf("%d invalid requests wrote %d synchronous log records; want one first example", requests, len(events))
			} else if events[0].Event != tc.event || events[0].Result != tc.result || events[0].ErrorContext == "" {
				t.Errorf("first rejection lost its reason: %+v", events[0])
			}
			f.server.flushRoomPeerUDPRejections()
			f.server.flushRoomPeerUDPRejections()
			events = qqt4UDPRejectionLog(t, &f.log)
			if len(events) != 2 {
				t.Errorf("rejection window wrote %d records; want one example and one summary", len(events))
			} else {
				last := events[1]
				if last.Event != tc.event+"_summary" || last.Result != fmt.Sprintf("%s_packets_%d", tc.result, requests) || last.AggregateScope != "all_senders_in_rejection_bucket" || last.ErrorContext != "" {
					t.Errorf("incorrect global rejection summary: %+v", last)
				}
			}
			// A fresh reporting window must keep its first example, with no stale
			// aggregate, and without suppressing subsequent normal traffic.
			f.log.Reset()
			wire := qqt4UDPRejectedControl(t, f, tc.name, 9_100_000)
			f.server.handleUDPDatagram(f.listener, ListenerConfig{Name: "qqt4-rejection-test"}, f.listener.LocalAddr().String(), udpReceivedPacket{remote: f.source.LocalAddr().(*net.UDPAddr), data: wire, length: len(wire)})
			f.server.flushRoomPeerUDPRejections()
			if events = qqt4UDPRejectionLog(t, &f.log); len(events) != 1 || events[0].Event != tc.event || events[0].Result != tc.result {
				t.Errorf("new window did not restart its first example: %+v", events)
			}
			qqt4UDPNormalTrafficAfterRejections(t, f)
		})
	}
}

func qqt4UDPBindingCounts(server *Server) [4]int {
	server.roomPeerUDPMu.Lock()
	defer server.roomPeerUDPMu.Unlock()
	return [4]int{len(server.roomPeerUDPPresence), len(server.roomPeerUDPEndpoints), len(server.roomPeerUDPSequences), len(server.roomPeerUDPSendMu)}
}

func qqt4UDPRejectionLog(t *testing.T, output *bytes.Buffer) []logEvent {
	t.Helper()
	var events []logEvent
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	for decoder.More() {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	return events
}

func qqt4UDPRejectedControl(t *testing.T, f *qqt4WaitingFixture, variant string, uin uint32) []byte {
	t.Helper()
	endpoint := game.LegacyUDPEndpoint{IPv4: [4]byte{127, 0, 0, 1}, Port: 30001}
	var wire []byte
	var err error
	if variant == "handshake_checksum" || variant == "handshake_request_unknown_sender" || variant == "handshake_response_unknown_sender" {
		flags := game.LegacyUDPPeerHandshakeRequest
		if variant == "handshake_response_unknown_sender" {
			flags = game.LegacyUDPPeerHandshakeResponse
		}
		wire, err = (game.LegacyUDPPeerHandshake{Flags: flags, UIN: uin, Endpoint: endpoint}).Encode()
		if err == nil && variant == "handshake_checksum" {
			wire[3] ^= 1
		}
	} else {
		packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{PlayerID: 7, UIN: uin}}
		switch variant {
		case "presence_checksum", "presence_unknown_sender":
			packet.Header.Type, packet.Presence = game.LegacyUDPPresenceType, &endpoint
		case "multicast_checksum":
			packet.Header.Type = game.LegacyUDPMulticastType
			packet.Multicast = &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: f.peer.UIN, PlayerID: f.peer.routingPlayerID()}}, Data: []byte{1, 2, 3, 4}}
		case "room_peer_checksum":
			packet.Header.Type = game.LegacyUDPRoomPeerType
			packet.RoomPeer = &game.LegacyUDPRoomPeerPayload{TargetPlayerID: f.peer.routingPlayerID(), TargetUIN: f.peer.UIN, Endpoint: endpoint}
		default:
			t.Fatalf("unknown fixture variant %s", variant)
		}
		wire, err = packet.Encode()
		if err == nil && variant != "presence_unknown_sender" {
			wire[15] ^= 1
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func qqt4UDPNormalTrafficAfterRejections(t *testing.T, f *qqt4WaitingFixture) {
	t.Helper()
	ack, err := qqtea.EncryptWithReader([]byte{0, 77, 0, 1, 0, 7, 0x93}, []byte("qqt is the best!"), bytes.NewReader([]byte{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0}))
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range [][]byte{
		qqt4WaitingPayload(t, game.RoomPlayerMoveInfoEvent, 17, 0),
		qqt4WaitingPayload(t, game.RoomPlayerPutBombEvent, 9, 0),
		{1, 2, 3, 4}, ack,
	} {
		for range 2 { // Byte-identical legitimate retransmissions remain allowed.
			f.send(t, payload, uint32(11+i))
			f.read(t, payload, true)
		}
	}
	presence := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: f.sender.UIN, PlayerID: f.sender.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(f.source.LocalAddr().(*net.UDPAddr).Port)}}
	wire, err := presence.Encode()
	if err != nil {
		t.Fatal(err)
	}
	f.server.handleUDPDatagram(f.listener, ListenerConfig{Name: "qqt4-rejection-test"}, f.listener.LocalAddr().String(), udpReceivedPacket{remote: f.source.LocalAddr().(*net.UDPAddr), data: wire, length: len(wire), receivedAt: time.Now()})
	expectLegacyUDPPresenceObserved(t, f.source, f.listener, presence)
}
