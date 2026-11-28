package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"net"
	"testing"
	"time"

	"qqtang/internal/protocol/directory"
	"qqtang/internal/protocol/game"
	"qqtang/internal/protocol/qqtea"
)

// Synthetic loopback peers only. This exercises the real relay boundary, not
// any sample executable, injected game process or production endpoint.
type qqt4WaitingFixture struct {
	server                   *Server
	sender, peer             *connectionSession
	listener, source, target *net.UDPConn
	log                      bytes.Buffer
}

func qqt4NewWaitingFixture(t *testing.T) *qqt4WaitingFixture {
	t.Helper()
	f := &qqt4WaitingFixture{}
	f.server, f.sender, f.peer = newRoomPeerUDPTestServer(t)
	f.server.logWriter = &f.log
	f.listener, f.source, f.target = listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t), listenRoomPeerUDPTest(t)
	t.Cleanup(func() { f.listener.Close(); f.source.Close(); f.target.Close() })
	for _, setup := range []struct {
		s      *connectionSession
		socket *net.UDPConn
	}{{f.sender, f.source}, {f.peer, f.target}} {
		packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPPresenceType, UIN: setup.s.UIN, PlayerID: setup.s.routingPlayerID()}, Presence: &game.LegacyUDPEndpoint{Port: uint16(setup.socket.LocalAddr().(*net.UDPAddr).Port)}}
		wire, err := packet.Encode()
		if err != nil {
			t.Fatal(err)
		}
		f.server.handleLegacyUDPControl(f.listener, "waiting-test", "presence", f.listener.LocalAddr().String(), setup.socket.LocalAddr().(*net.UDPAddr), wire)
		expectLegacyUDPPresenceObserved(t, setup.socket, f.listener, packet)
	}
	f.log.Reset()
	return f
}

func (f *qqt4WaitingFixture) send(t *testing.T, payload []byte, seq uint32) {
	t.Helper()
	packet := game.LegacyUDPControlPacket{Header: game.LegacyUDPControlHeader{Type: game.LegacyUDPMulticastType, UIN: f.sender.UIN, PlayerID: f.sender.routingPlayerID(), PacketNumber: seq}, Multicast: &game.LegacyUDPMulticastPayload{Targets: []game.LegacyUDPMulticastTarget{{UIN: f.peer.UIN, PlayerID: f.peer.routingPlayerID()}}, Data: payload}}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !f.server.handleLegacyUDPControl(f.listener, "waiting-test", "waiting-source", f.listener.LocalAddr().String(), f.source.LocalAddr().(*net.UDPAddr), wire) {
		t.Fatal("unhandled packet")
	}
}

func (f *qqt4WaitingFixture) read(t *testing.T, payload []byte, allow bool) {
	t.Helper()
	wait := time.Second
	if !allow {
		wait = 20 * time.Millisecond
	}
	if err := f.target.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, game.LegacyUDPMaxDatagramSize)
	n, _, err := f.target.ReadFromUDP(buffer)
	if !allow {
		if err == nil {
			t.Fatal("invalid event reached the real UDP recipient")
		}
		if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	got, err := game.DecodeLegacyUDPControlPacket(buffer[:n])
	if err != nil {
		t.Fatal(err)
	}
	if got.Multicast == nil || !bytes.Equal(got.Multicast.Data, payload) {
		t.Fatal("normal payload was changed")
	}
}

func qqt4WaitingPayload(t *testing.T, id game.RoomFastEventID, size int, seat byte) []byte {
	t.Helper()
	body := make([]byte, size)
	if size > 0 {
		body[0] = seat
	}
	payload, err := (game.RoomFastEvent{Time: 1000, DataID: id, Sequence: 5, Data: body}).MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestQQT4WaitingRoomRejectsBeforeUDPRelay(t *testing.T) {
	valid := qqt4WaitingPayload(t, game.RoomPlayerPutBombEvent, 9, 0)
	oversized := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(oversized[6:8], 0xffff)
	ack, err := qqtea.EncryptWithReader([]byte{0, 77, 0, 1, 0, 7, 0x93}, []byte("qqt is the best!"), bytes.NewReader([]byte{0, 0, 1, 0x73, 0x97, 0, 0, 0, 0, 0}))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		data  []byte
		allow bool
	}{
		{"bomb_body_17", qqt4WaitingPayload(t, game.RoomPlayerPutBombEvent, 17, 0), false},
		{"declared_ffff", oversized, false},
		{"truncated_room_header", valid[:8], false},
		{"other_seat_bomb", qqt4WaitingPayload(t, game.RoomPlayerPutBombEvent, 9, 1), false},
		{"other_seat_move", qqt4WaitingPayload(t, game.RoomPlayerMoveInfoEvent, 17, 1), false},
		{"normal_bomb", valid, true},
		{"normal_move", qqt4WaitingPayload(t, game.RoomPlayerMoveInfoEvent, 17, 0), true},
		{"opaque_control", []byte{1, 2, 3, 4}, true},
		{"encrypted_ack", ack, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := qqt4NewWaitingFixture(t)
			f.send(t, valid, 10)
			f.read(t, valid, true)
			f.send(t, tc.data, 11)
			f.read(t, tc.data, tc.allow)
			if !tc.allow {
				f.server.roomPeerUDPMu.Lock()
				high := f.server.roomPeerUDPSequences[f.sender.UIN].OutputHighWater
				f.server.roomPeerUDPMu.Unlock()
				if high != 10 {
					t.Fatalf("rejected input consumed sequence: %d", high)
				}
			}
			// A rejected sequence remains usable, and ordinary retransmissions stay intact.
			f.send(t, valid, 11)
			f.read(t, valid, true)
			f.send(t, valid, 11)
			f.read(t, valid, true)
		})
	}
}

func qqt4TCPWaitingPacket(t *testing.T, f *qqt4WaitingFixture, events ...game.RoomFastEvent) []byte {
	t.Helper()
	plain := make([]byte, 15)
	binary.BigEndian.PutUint16(plain[8:10], 1)
	binary.BigEndian.PutUint16(plain[10:12], 0xffff)
	binary.BigEndian.PutUint16(plain[12:14], 1)
	plain[14] = byte(len(events))
	for _, event := range events {
		data, err := event.MarshalRoomMessageData()
		if err != nil {
			t.Fatal(err)
		}
		plain = binary.BigEndian.AppendUint32(plain, event.GameTime)
		plain = binary.BigEndian.AppendUint32(plain, event.Flag)
		plain = binary.BigEndian.AppendUint16(plain, uint16(len(data)))
		plain = append(plain, data...)
	}
	cipher, err := qqtea.Encrypt(plain, directory.LocalKey)
	if err != nil {
		t.Fatal(err)
	}
	wire := make([]byte, 23)
	binary.BigEndian.PutUint32(wire[:4], uint32(len(wire)+len(cipher)))
	binary.BigEndian.PutUint16(wire[10:12], 0xffff)
	binary.BigEndian.PutUint32(wire[12:16], f.sender.UIN)
	wire[16], wire[17] = 1, 5
	binary.BigEndian.PutUint16(wire[18:20], 0x65)
	wire[20] = 1
	binary.BigEndian.PutUint16(wire[21:23], f.peer.routingPlayerID())
	return append(wire, cipher...)
}

func TestQQT4WaitingRoomTCPMixedBatchAndLogBound(t *testing.T) {
	f := qqt4NewWaitingFixture(t)
	valid := game.RoomFastEvent{Time: 1000, DataID: game.RoomPlayerPutBombEvent, Sequence: 5, Data: make([]byte, 9)}
	bad := valid
	bad.Data = make([]byte, 17)
	packet := qqt4TCPWaitingPacket(t, f, valid, bad)
	if !game.LooksLikeRoomFastPacket(packet) {
		t.Fatal("fixture cannot reach fast dispatcher")
	}
	if _, err := game.InspectRoomFastPacket(packet); err != nil {
		t.Fatal(err)
	}
	for range 1000 {
		if !f.server.handleRoomFastPacket(f.sender, "waiting-tcp", packet) {
			t.Fatal("handler closed source")
		}
	}
	f.read(t, nil, false)
	decoder := json.NewDecoder(bytes.NewReader(f.log.Bytes()))
	rejects := 0
	for decoder.More() {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Event == "room_fast_packet_rejected" {
			t.Fatal("unbounded rejection fallback used")
		}
		if event.Event == "match_input_rejected_summary" {
			rejects++
			if event.AccountID != "1000001" || event.RoomID != "7" {
				t.Fatal("lost server identity")
			}
		}
	}
	if rejects != 1 {
		t.Fatalf("1000 TCP rejections emitted %d records", rejects)
	}
	wire := qqt4TCPWaitingPacket(t, f, valid)
	if !f.server.handleRoomFastPacket(f.sender, "waiting-tcp", wire) {
		t.Fatal("valid input closed source")
	}
	expected, err := valid.MarshalRoomMessageData()
	if err != nil {
		t.Fatal(err)
	}
	f.read(t, expected, true)
}

func TestQQT4WaitingRoomRejectionsAreBoundedAndAttributed(t *testing.T) {
	f := qqt4NewWaitingFixture(t)
	bad := qqt4WaitingPayload(t, game.RoomPlayerPutBombEvent, 17, 0)
	for i := range 1000 {
		f.send(t, bad, uint32(i+1))
	}
	decoder := json.NewDecoder(bytes.NewReader(f.log.Bytes()))
	rejects := 0
	for decoder.More() {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Event == "match_input_rejected_summary" {
			rejects++
			if event.AccountID != "1000001" || event.RoomID != "7" || event.Network != "udp" || event.ConnectionID != "waiting-source" || event.ErrorContext == "" {
				t.Fatalf("rejection lost verified origin: %+v", event)
			}
		}
	}
	if rejects != 1 {
		t.Fatalf("1000 invalid inputs produced %d bounded rejection records, want 1", rejects)
	}
	f.read(t, nil, false)
}
