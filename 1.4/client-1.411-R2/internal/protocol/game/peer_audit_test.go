package game

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"qqtang/internal/protocol/qqtea"
	"qqtang/internal/transport/peer"
)

func auditTestStream() peer.Stream {
	return peer.Stream{Identity: [16]byte{1, 2, 3}, UIN: 1000002, Player: 2, Room: 7, Game: 16, Epoch: 42}
}
func auditFrame(in peer.Input, kind byte, generation, counter uint64) PeerTransportPacket {
	body, _ := EncodePeerAuditInput(in)
	return PeerTransportPacket{Kind: kind, Identity: in.Stream.Identity, UIN: in.Stream.UIN, PeerUIN: 1000001, PlayerID: in.Stream.Player,
		RoomID: in.Stream.Room, GameID: in.Stream.Game, Generation: generation, Counter: counter, Payload: body}
}

func auditReceiptFrame(s peer.Stream, high uint64, status byte) PeerTransportPacket {
	body, _ := EncodePeerAuditReceipt(PeerAuditReceipt{s, high, status})
	return PeerTransportPacket{Kind: PeerAuditAck, Identity: s.Identity, UIN: s.UIN, PeerUIN: 1000001, PlayerID: s.Player,
		RoomID: s.Room, GameID: s.Game, Generation: 9, Counter: 5, Payload: body}
}

func auditNativeDatagram(t *testing.T, gameID uint32) []byte {
	t.Helper()
	plain := nativeMovementBatchPlaintext(t)
	plain[1] = byte(gameID)
	binary.BigEndian.PutUint32(plain[17:21], gameID)
	batch, err := ParseGameplayBatch(plain)
	if err != nil {
		t.Fatal(err)
	}
	body, err := EncodeQQTPPPGameplayBatch(batch)
	if err != nil {
		t.Fatal(err)
	}
	packet := LegacyUDPControlPacket{Header: LegacyUDPControlHeader{Type: 2, PlayerID: 2, UIN: 1000002, PacketNumber: 321},
		Multicast: &LegacyUDPMulticastPayload{Data: body, Targets: []LegacyUDPMulticastTarget{{PlayerID: 1, UIN: 1000001}}}}
	wire, err := packet.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestPeerAuditShadowReceiptPeerKeyAndEpochCannotCommit(t *testing.T) {
	s := auditTestStream()
	q, _ := peer.NewOutbox(s)
	in, _ := q.Enqueue(auditNativeDatagram(t, 16), time.Unix(1, 0))
	q.Poll(time.Unix(1, 0))
	login, link := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{9}, 32)
	session, _ := NewSecureNextMapSession(login, s.Identity)
	seal := func(frame PeerTransportPacket) []byte {
		wire, err := SealPeerTransport(frame, login)
		if err != nil {
			t.Fatal(err)
		}
		return wire
	}
	if session.ApplyPeerAuditReceipt(seal(auditReceiptFrame(s, 1, PeerAuditReceived)), q) {
		t.Fatal("received shadow retires accounting")
	}
	wire, _ := SealPeerTransport(auditReceiptFrame(s, 1, PeerAuditCommitted), link)
	if session.ApplyPeerAuditReceipt(wire, q) {
		t.Fatal("peer MAC mistaken for login MAC")
	}
	wrong := s
	wrong.Epoch++
	if session.ApplyPeerAuditReceipt(seal(auditReceiptFrame(wrong, 1, PeerAuditCommitted)), q) {
		t.Fatal("old/new stream acknowledged")
	}
	if !q.PeerReceipt(s, in.Instance) || !session.ApplyPeerAuditReceipt(seal(auditReceiptFrame(s, 1, PeerAuditCommitted)), q) {
		t.Fatal("valid independent receipt rejected")
	}
	for _, size := range []int{1, peer.MaxPayload} {
		in.Payload = make([]byte, size)
		packet := auditFrame(in, PeerAudit, 9, 1)
		sealed, err := SealPeerTransport(packet, login)
		if err != nil || len(sealed) > PeerTransportMaxSize {
			t.Fatal(size, len(sealed), err)
		}
		decoded, err := DecodePeerAuditInput(packet)
		if err != nil || !bytes.Equal(decoded.Payload, in.Payload) {
			t.Fatal(err)
		}
	}
	session.Close()
	if session.ApplyPeerAuditReceipt(seal(auditReceiptFrame(s, 1, PeerAuditCommitted)), q) {
		t.Fatal("revoked login acknowledged")
	}
}

// Real loopback UDP sockets exercise the separate authenticated server leg.
// Accounting is a fixture transaction, not the paused live BossCoin database.
func TestPeerAuditRealUDPIndependentLostCopiesAndACK(t *testing.T) {
	listen := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	server, client := listen(), listen()
	s := auditTestStream()
	q, _ := peer.NewOutbox(s)
	r, _ := peer.NewReceiver(s)
	key := bytes.Repeat([]byte{7}, 32)
	security, _ := NewSecureNextMapSession(key, s.Identity)
	start := time.Unix(1, 0)
	in, _ := q.Enqueue(auditNativeDatagram(t, 16), start)
	q.PeerReceipt(s, in.Instance)
	q.Poll(start) // first server input lost
	commits, received := 0, 0
	for retry := range 3 {
		attempts, err := q.Poll(start.Add(time.Duration(retry+1) * time.Second))
		if err != nil || len(attempts) != 1 {
			t.Fatal(attempts, err)
		}
		wire, _ := SealPeerTransport(auditFrame(attempts[0], PeerAudit, 9, uint64(retry+1)), key)
		if _, err := client.WriteToUDP(wire, server.LocalAddr().(*net.UDPAddr)); err != nil {
			t.Fatal(err)
		}
		server.SetReadDeadline(time.Now().Add(time.Second))
		buffer := make([]byte, PeerTransportMaxSize)
		n, from, err := server.ReadFromUDP(buffer)
		if err != nil || from.String() != client.LocalAddr().String() {
			t.Fatal(from, err)
		}
		packet, err := OpenPeerTransport(buffer[:n], key)
		if err != nil {
			t.Fatal(err)
		}
		input, err := DecodePeerAuditInput(packet)
		if err != nil {
			t.Fatal(err)
		}
		high, err := r.Receive(input, func(in peer.Input) error {
			native, err := DecodeLegacyUDPControlPacket(in.Payload)
			if err != nil || native.Header.Type != 2 || native.Header.UIN != in.Stream.UIN || native.Header.PlayerID != in.Stream.Player {
				t.Fatal(native, err)
			}
			commits++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		received++
		if retry < 2 {
			continue
		} // ACK independently lost twice after commit
		ack, _ := SealPeerTransport(auditReceiptFrame(s, high, PeerAuditCommitted), key)
		if _, err := server.WriteToUDP(ack, from); err != nil {
			t.Fatal(err)
		}
		client.SetReadDeadline(time.Now().Add(time.Second))
		n, origin, err := client.ReadFromUDP(buffer)
		if err != nil || origin.String() != server.LocalAddr().String() {
			t.Fatal(origin, err)
		}
		if !security.ApplyPeerAuditReceipt(buffer[:n], q) {
			t.Fatal("audit ACK failed")
		}
	}
	if received != 3 || commits != 1 || r.SettlementBarrier(1) != nil {
		t.Fatal(received, commits)
	}
	if n, _, _, _ := q.Status(); n != 0 {
		t.Fatal("audit did not retire", n)
	}
}

func TestPeerAuditNativeFixtures(t *testing.T) {
	dir := os.Getenv("QQT_RELIABLE_FIXTURES")
	if dir == "" {
		t.Skip("set QQT_RELIABLE_FIXTURES for synthetic native vectors")
	}
	s := auditTestStream()
	login, link := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{9}, 32)
	in := peer.Input{Stream: s, Instance: 1, Payload: auditNativeDatagram(t, 16)}
	seal := func(p PeerTransportPacket, key []byte) string {
		wire, err := SealPeerTransport(p, key)
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(wire)
	}
	type nativeCase struct {
		Name   string   `json:"name"`
		Game   uint32   `json:"game_id"`
		Native string   `json:"native"`
		Frames []string `json:"frames"`
	}
	fixture := struct {
		Login     string       `json:"login_key"`
		Link      string       `json:"link_key"`
		Audit     string       `json:"audit"`
		Shadow    string       `json:"shadow_ack"`
		Committed string       `json:"committed_ack"`
		Cases     []nativeCase `json:"cases"`
	}{Login: hex.EncodeToString(login), Link: hex.EncodeToString(link), Audit: seal(auditFrame(in, PeerAudit, 9, 1), login),
		Shadow: seal(auditReceiptFrame(s, 1, PeerAuditReceived), login), Committed: seal(auditReceiptFrame(s, 1, PeerAuditCommitted), login)}
	for _, id := range []uint32{16, 77, 255, 256, 257, 65535, 65536, 0x12345678} {
		input := in
		input.Stream.Game = id
		input.Payload = auditNativeDatagram(t, id)
		first := auditFrame(input, PeerData, 9, 1)
		relay := auditFrame(input, PeerRelayData, 9, 2)
		// Native retry remains a second instance with identical native bytes.
		input.Instance = 2
		second := auditFrame(input, PeerData, 9, 3)
		fixture.Cases = append(fixture.Cases, nativeCase{Name: "full_game_" + strconv.FormatUint(uint64(id), 10), Game: id, Native: hex.EncodeToString(input.Payload),
			Frames: []string{seal(second, link), seal(first, link), seal(relay, link), seal(second, link)}})
	}
	// Native ACK-only batches have count zero. The high-level gameplay parser
	// cannot represent them, so reliable transport must keep their opaque bytes.
	ackCipher, err := qqtea.Encrypt([]byte{0, 16, 0, 1, 0, 7, 0x93}, qqtpppGameplayKey)
	if err != nil {
		t.Fatal(err)
	}
	ackPacket := LegacyUDPControlPacket{Header: LegacyUDPControlHeader{Type: 2, PlayerID: s.Player, UIN: s.UIN, PacketNumber: 322},
		Multicast: &LegacyUDPMulticastPayload{Data: ackCipher, Targets: []LegacyUDPMulticastTarget{{PlayerID: 1, UIN: 1000001}}}}
	in.Payload, err = ackPacket.Encode()
	if err != nil {
		t.Fatal(err)
	}
	first, relay := auditFrame(in, PeerData, 9, 1), auditFrame(in, PeerRelayData, 9, 2)
	in.Instance = 2
	second := auditFrame(in, PeerData, 9, 3)
	fixture.Cases = append(fixture.Cases, nativeCase{Name: "opaque_native_ack_only", Game: 16, Native: hex.EncodeToString(in.Payload),
		Frames: []string{seal(second, link), seal(first, link), seal(relay, link), seal(second, link)}})
	data, err := json.MarshalIndent(fixture, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reliable-native.json"), append(data, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}
