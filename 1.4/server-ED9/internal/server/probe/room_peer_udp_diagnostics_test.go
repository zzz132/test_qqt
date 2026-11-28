package probe

import (
	"bytes"
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestRoomPeerUDPRejectionStormKeepsCountsWithoutPacketLogs(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	var workers sync.WaitGroup
	for kind := 0; kind < roomPeerUDPRejectKindCount; kind++ {
		workers.Add(1)
		go func(kind int) {
			defer workers.Done()
			for i := 0; i < 100_000; i++ {
				server.recordRoomPeerUDPRejection(kind, logEvent{
					Level: "warn", Event: "room_peer_udp_multicast_rejected", Result: "stale_match_sequence",
					RoomID: "53", GameID: 424, OuterSequence: 7, ErrorContext: "decoded_game_413",
				})
			}
		}(kind)
	}
	workers.Wait()
	if got := strings.Count(output.String(), "\n"); got != roomPeerUDPRejectKindCount {
		t.Fatalf("300,000 rejected datagrams wrote %d lines before summary", got)
	}
	server.flushRoomPeerUDPRejections()
	server.flushRoomPeerUDPRejections() // No duplicate summaries in an idle window.
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 2*roomPeerUDPRejectKindCount {
		t.Fatalf("storm wrote %d lines after summary", len(lines))
	}
	var summaries int
	for _, line := range lines {
		var event logEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event.RoomID != "53" || event.GameID != 424 || event.OuterSequence != 7 {
			t.Fatalf("lost first rejection diagnostic: %+v", event)
		}
		if strings.HasSuffix(event.Event, "_summary") {
			summaries++
			if event.AggregateScope != "all_senders_in_rejection_bucket" {
				t.Fatalf("summary misrepresents a per-account count: %+v", event)
			}
			if event.Result != "stale_match_sequence_packets_100000" || event.ErrorContext != "" {
				t.Fatalf("incorrect summary: %+v", event)
			}
		} else if event.ErrorContext != "decoded_game_413" {
			t.Fatalf("lost first rejection error: %+v", event)
		}
	}
	if summaries != roomPeerUDPRejectKindCount {
		t.Fatalf("summary count = %d", summaries)
	}
	output.Reset()
	server.recordRoomPeerUDPRejection(roomPeerUDPRejectStaleMatch, logEvent{Level: "warn", Event: "room_peer_udp_multicast_rejected"})
	server.flushRoomPeerUDPRejections()
	if strings.Count(output.String(), "\n") != 1 {
		t.Fatal("next window did not log exactly its single rejection")
	}
}
