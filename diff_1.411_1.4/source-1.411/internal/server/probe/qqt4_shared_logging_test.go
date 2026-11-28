package probe

import (
	"bytes"
	"testing"
)

func TestQQT4SecuritySharedRejectionLoggingBounded(t *testing.T) {
	server, owner, _, battle := newOrdinaryGameOverAuthorityFixture(t)
	packet := qqt4SecurityGameOverPacket(t, owner, battle)
	owner.transportClosed.Store(true)
	var log bytes.Buffer
	server.logWriter = &log
	for range 1000 {
		result := server.handleGameEventMessage(ListenerConfig{Response: ResponseConfig{QQTGameEventRelay: true}}, owner, "bounded-tcp-test", "local", "remote", packet)
		if len(result.response) != 0 || len(result.followUp) != 0 || result.competitiveRoomSettlement != nil {
			t.Fatal("rejected owning socket received a result plan")
		}
	}
	if records := bytes.Count(log.Bytes(), []byte("\n")); records != 1 {
		t.Fatalf("1000 rejected real dispatches wrote %d log records, want 1", records)
	}
	if !bytes.Contains(log.Bytes(), []byte("match_input_rejected_summary")) {
		t.Fatal("bounded rejection evidence was lost")
	}
}
