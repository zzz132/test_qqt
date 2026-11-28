package probe

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"qqtang/internal/protocol/game"
	"testing"
)

func TestNightDecodeDiagnosticsBoundedFastEnvelope(t *testing.T) {
	var log bytes.Buffer
	server := &Server{logWriter: &log}
	session := &connectionSession{UIN: 1000001}
	session.liveUIN.Store(session.UIN)
	// Complete TCP frame with a recognized fast discriminator but a truncated
	// ciphertext block. Only the ordinary decode rejection is exercised.
	packet := make([]byte, 40)
	binary.BigEndian.PutUint32(packet, uint32(len(packet)))
	binary.BigEndian.PutUint16(packet[10:], 0xffff)
	binary.BigEndian.PutUint32(packet[12:], session.UIN)
	packet[16], packet[17] = 1, 5
	binary.BigEndian.PutUint16(packet[18:], 0x0065)
	packet[20] = 1
	binary.BigEndian.PutUint16(packet[21:], 2)
	if !game.LooksLikeRoomFastPacket(packet) {
		t.Fatal("fixture does not reach TCP fast branch")
	}
	if _, err := game.InspectRoomFastPacket(packet); err == nil {
		t.Fatal("fixture must fail ordinary decoding")
	}
	for i := 0; i < 1000; i++ {
		if !server.handleRoomFastPacket(session, "same-connection", packet) {
			t.Fatal("logging changed keep-connection behavior")
		}
	}
	count := 0
	decoder := json.NewDecoder(bytes.NewReader(log.Bytes()))
	for decoder.More() {
		var event logEvent
		if err := decoder.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Event == "room_fast_packet_rejected" || event.Event == "match_input_rejected_summary" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("1000 identical decode rejections emitted %d warnings, want 1", count)
	}
	if session.UIN != 1000001 || session.RoomID != 0 || session.CurrentGameID != 0 {
		t.Fatal("diagnostics changed session")
	}
}

func TestNightDecodeDiagnosticsNormalMessagesRemain(t *testing.T) {
	var log bytes.Buffer
	server := &Server{logWriter: &log}
	server.log(logEvent{Level: "info", Event: "ordinary-control"})
	server.log(logEvent{Level: "warn", Event: "ordinary-warning"})
	if bytes.Count(log.Bytes(), []byte("ordinary-control")) != 1 || bytes.Count(log.Bytes(), []byte("ordinary-warning")) != 1 {
		t.Fatal("normal diagnostic lost")
	}
}
