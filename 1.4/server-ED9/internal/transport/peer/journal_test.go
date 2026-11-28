package peer

import (
	"bytes"
	"errors"
	"testing"
)

func TestPeerJournalRetainedReceiverRecoveryAndEvictedBaseline(t *testing.T) {
	s := testStream()
	journal, _ := NewJournal(s)
	for i := uint64(1); i <= Window; i++ {
		if err := journal.Append(Input{s, i, bytes.Repeat([]byte{byte(i)}, MaxPayload)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.Append(Input{s, 65, []byte{65}}); !errors.Is(err, ErrWindow) {
		t.Fatal(err)
	}
	if err := journal.Retire(64, 0); err != nil {
		t.Fatal(err)
	}
	if _, n, b := journal.Status(); n != Window || b != MaxBytes {
		t.Fatal("peer/server ACK conflated", n, b)
	}
	replay, err := journal.Replay(s, 62, true)
	if err != nil || len(replay) != 2 || replay[0].Instance != 63 || replay[1].Instance != 64 {
		t.Fatal(len(replay), err)
	}
	replay[0].Payload[0] = 0
	readAgain, _ := journal.Replay(s, 62, true)
	if readAgain[0].Payload[0] != 63 {
		t.Fatal("replay aliases retained event")
	}
	if _, err := journal.Replay(s, 62, false); !errors.Is(err, ErrBaseline) {
		t.Fatal("fresh receiver restored by journal alone", err)
	}
	if err := journal.Retire(64, 32); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Replay(s, 31, true); !errors.Is(err, ErrBaseline) {
		t.Fatal("evicted gap silently skipped", err)
	}
	if err := journal.Append(Input{s, 65, []byte{65}}); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Replay(s, 66, true); !errors.Is(err, ErrBinding) {
		t.Fatal(err)
	}
	if err := journal.Append(Input{s, 67, []byte{67}}); !errors.Is(err, ErrGap) {
		t.Fatal(err)
	}
	if err := journal.Append(Input{s, 65, []byte{99}}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	other := s
	other.Game++
	if _, err := journal.Replay(other, 64, true); !errors.Is(err, ErrBinding) {
		t.Fatal("old/new stage replay", err)
	}
}
