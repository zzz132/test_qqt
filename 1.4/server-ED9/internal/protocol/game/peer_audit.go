package game

import (
	"encoding/binary"
	"fmt"

	"qqtang/internal/transport/peer"
)

const (
	PeerAuditBodyHeaderSize      = 16
	PeerAuditReceiptSize         = 17
	PeerAuditReceived       byte = 1 // Shadow receipt; does NOT authorize retirement or settlement.
	PeerAuditCommitted      byte = 2
)

// Audit counter and native outer sequence are independent of the per-attempt
// authenticated transport counter. The payload is copied before retention.
func EncodePeerAuditInput(in peer.Input) ([]byte, error) {
	if !in.Stream.Valid() || in.Instance == 0 || len(in.Payload) == 0 || len(in.Payload) > peer.MaxPayload {
		return nil, fmt.Errorf("invalid bounded audit input")
	}
	if len(in.Payload)+PeerAuditBodyHeaderSize+PeerTransportHeaderSize+PeerTransportMACSize > PeerTransportMaxSize {
		return nil, fmt.Errorf("audit input exceeds MTU")
	}
	body := make([]byte, PeerAuditBodyHeaderSize+len(in.Payload))
	binary.BigEndian.PutUint64(body[:8], in.Stream.Epoch)
	binary.BigEndian.PutUint64(body[8:16], in.Instance)
	copy(body[16:], in.Payload)
	return body, nil
}

func DecodePeerAuditInput(packet PeerTransportPacket) (peer.Input, error) {
	if packet.Kind != PeerAudit && packet.Kind != PeerData && packet.Kind != PeerRelayData || len(packet.Payload) <= 16 || len(packet.Payload)-16 > peer.MaxPayload {
		return peer.Input{}, fmt.Errorf("invalid audit input direction/size")
	}
	in := peer.Input{Stream: peer.Stream{Identity: packet.Identity, UIN: packet.UIN, Player: packet.PlayerID, Room: packet.RoomID, Game: packet.GameID,
		Epoch: binary.BigEndian.Uint64(packet.Payload[:8])}, Instance: binary.BigEndian.Uint64(packet.Payload[8:16]), Payload: append([]byte(nil), packet.Payload[16:]...)}
	if !in.Stream.Valid() || in.Instance == 0 {
		return peer.Input{}, fmt.Errorf("invalid audit stream binding")
	}
	return in, nil
}

type PeerAuditReceipt struct {
	Stream    peer.Stream
	HighWater uint64
	Status    byte
}

func EncodePeerAuditReceipt(receipt PeerAuditReceipt) ([]byte, error) {
	if !receipt.Stream.Valid() || receipt.Status != PeerAuditReceived && receipt.Status != PeerAuditCommitted {
		return nil, fmt.Errorf("invalid audit receipt")
	}
	body := make([]byte, PeerAuditReceiptSize)
	body[0] = receipt.Status
	binary.BigEndian.PutUint64(body[1:9], receipt.Stream.Epoch)
	binary.BigEndian.PutUint64(body[9:17], receipt.HighWater)
	return body, nil
}

func DecodePeerAuditReceipt(packet PeerTransportPacket) (PeerAuditReceipt, error) {
	if packet.Kind != PeerAuditAck || len(packet.Payload) != PeerAuditReceiptSize || packet.Payload[0] != PeerAuditReceived && packet.Payload[0] != PeerAuditCommitted {
		return PeerAuditReceipt{}, fmt.Errorf("invalid independent audit receipt")
	}
	receipt := PeerAuditReceipt{Status: packet.Payload[0], Stream: peer.Stream{Identity: packet.Identity, UIN: packet.UIN, Player: packet.PlayerID,
		Room: packet.RoomID, Game: packet.GameID, Epoch: binary.BigEndian.Uint64(packet.Payload[1:9])}, HighWater: binary.BigEndian.Uint64(packet.Payload[9:17])}
	if !receipt.Stream.Valid() {
		return PeerAuditReceipt{}, fmt.Errorf("invalid audit receipt binding")
	}
	return receipt, nil
}

// ApplyPeerAuditReceipt checks the owning login MAC and revocation before any
// retirement. Per-link MAC and shadow receipt cannot ACK server accounting.
// A network integrator must also pin the server endpoint before invoking this.
func (session *SecureNextMapSession) ApplyPeerAuditReceipt(data []byte, outbox *peer.Outbox) bool {
	if session == nil || outbox == nil {
		return false
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return false
	}
	packet, err := OpenPeerTransport(data, session.key[:])
	if err != nil || packet.Identity != session.identity {
		return false
	}
	receipt, err := DecodePeerAuditReceipt(packet)
	return err == nil && receipt.Status == PeerAuditCommitted && outbox.CommitReceipt(receipt.Stream, receipt.HighWater)
}
