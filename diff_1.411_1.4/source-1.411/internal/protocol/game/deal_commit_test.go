package game

import (
	"encoding/binary"
	"testing"
)

func TestLocalDealCommitByUINRoundTrip(t *testing.T) {
	const (
		uin        = uint32(1_000_001)
		clientTime = uint32(0x3EE236F1)
		itemType   = uint32(7)
	)
	payload := make([]byte, dealCommitByUINRequestSize)
	binary.BigEndian.PutUint32(payload[0:4], uin)
	binary.BigEndian.PutUint32(payload[4:8], clientTime)
	binary.BigEndian.PutUint32(payload[8:12], uin)
	binary.BigEndian.PutUint32(payload[12:16], itemType)
	packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(DealCommitByUINCommand), payload...))

	request, err := DecodeLocalDealCommitByUINRequest(packet)
	if err != nil {
		t.Fatal(err)
	}
	if request.UIN != uin || request.ClientTime != clientTime || request.SourceUIN != uin || request.ItemType != itemType {
		t.Fatalf("decoded request = %+v", request)
	}

	response, err := BuildLocalDealCommitByUINSuccess(packet)
	if err != nil {
		t.Fatal(err)
	}
	inspection, err := InspectLocalPacket(response)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Command != DealCommitByUINCommand || len(inspection.Payload) != dealCommitByUINResponseSize {
		t.Fatalf("response command/payload = 0x%04X/%x", inspection.Command, inspection.Payload)
	}
	if got := binary.BigEndian.Uint32(inspection.Payload[0:4]); got != uin {
		t.Fatalf("response UIN = %d, want %d", got, uin)
	}
	if got := binary.BigEndian.Uint16(inspection.Payload[4:6]); got != 0 {
		t.Fatalf("response result = %d, want 0", got)
	}
	if got := binary.BigEndian.Uint32(inspection.Payload[10:14]); got != itemType {
		t.Fatalf("response item type = %d, want %d", got, itemType)
	}
	if got := binary.BigEndian.Uint16(inspection.Payload[16:18]); got != 0 {
		t.Fatalf("response item count = %d, want 0", got)
	}
}

func TestDecodeLocalDealCommitByUINRequestRejectsEnvelopeMismatch(t *testing.T) {
	payload := make([]byte, dealCommitByUINRequestSize)
	binary.BigEndian.PutUint32(payload[0:4], 1_000_002)
	binary.BigEndian.PutUint32(payload[8:12], 1_000_002)
	binary.BigEndian.PutUint32(payload[12:16], 7)
	packet := makeLocalPacketForTest(t, append(buildInnerHeaderForTest(DealCommitByUINCommand), payload...))

	if _, err := DecodeLocalDealCommitByUINRequest(packet); err == nil {
		t.Fatal("envelope UIN mismatch was accepted")
	}
}
