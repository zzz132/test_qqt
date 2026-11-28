package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNightDiagnosticsMatchSummaryScope(t *testing.T) {
	for kind := qqt4MatchInputKind(0); kind < qqt4MatchInputKindCount; kind++ {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			var output bytes.Buffer
			server := &Server{logWriter: &output}
			var d qqt4MatchInputRejectionDiagnostics
			reject := &qqt4MatchInputRejection{kind: kind, cause: io.EOF}
			for i := 1; i <= 3; i++ {
				if !server.logQQT4MatchInputRejection(&d, reject, logEvent{AccountID: fmt.Sprint(i), RemoteAddress: fmt.Sprintf("127.0.0.1:%d", i)}) {
					t.Fatal("not handled")
				}
			}
			d.mu.Lock()
			d.buckets[kind].last = time.Now().Add(-qqt4MatchInputLogWindow)
			d.mu.Unlock()
			server.logQQT4MatchInputRejection(&d, reject, logEvent{AccountID: "4", RemoteAddress: "127.0.0.1:4"})
			lines := strings.Split(strings.TrimSpace(output.String()), "\n")
			if len(lines) != 2 {
				t.Fatalf("lines=%d", len(lines))
			}
			var event logEvent
			if err := json.Unmarshal([]byte(lines[1]), &event); err != nil {
				t.Fatal(err)
			}
			if event.Result != fmt.Sprintf("kind_%d_rejections_3", kind) {
				t.Fatalf("count=%s", event.Result)
			}
			if event.AccountID != "4" {
				t.Fatal("sample identity changed")
			}
			if event.AggregateScope != "all_senders_in_rejection_bucket" {
				t.Fatalf("three-account aggregate attached to sample account %s without all-sender scope: %+v", event.AccountID, event)
			}
		})
	}
}
func TestNightDiagnosticsMatchWindowAndTail(t *testing.T) {
	var d qqt4MatchInputRejectionDiagnostics
	now := time.Now()
	for k := qqt4MatchInputKind(0); k < qqt4MatchInputKindCount; k++ {
		n, ok := d.take(k, now)
		if n != 1 || !ok {
			t.Fatal(n, ok)
		}
	}
	var wg sync.WaitGroup
	for k := qqt4MatchInputKind(0); k < qqt4MatchInputKindCount; k++ {
		for range 8 {
			wg.Go(func() {
				for range 1000 {
					if _, emit := d.take(k, now.Add(time.Second)); emit {
						t.Error("early emission")
					}
				}
			})
		}
	}
	wg.Wait()
	for k := qqt4MatchInputKind(0); k < qqt4MatchInputKindCount; k++ {
		if _, ok := d.take(k, now.Add(10*time.Second-time.Nanosecond)); ok {
			t.Fatal("before exact boundary")
		}
		n, ok := d.take(k, now.Add(10*time.Second))
		if n != 8002 || !ok {
			t.Fatal(n, ok)
		}
		if _, ok := d.take(k, now.Add(-time.Hour)); ok {
			t.Fatal("backward timestamp emitted")
		}
		if _, ok := d.take(k, now.Add(11*time.Second)); ok {
			t.Fatal("tail emitted")
		}
		if d.buckets[k].count != 2 {
			t.Fatal("tail not retained")
		}
		n, ok = d.take(k, now.Add(72*time.Hour))
		if n != 3 || !ok {
			t.Fatal("idle tail lost", n, ok)
		}
	}
}
func TestNightDiagnosticsUDPConcurrentFlushConservesCounts(t *testing.T) {
	var output bytes.Buffer
	server := &Server{logWriter: &output}
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Go(func() {
			for i := 0; i < 1000; i++ {
				k := (worker + i) % roomPeerUDPRejectKindCount
				server.recordRoomPeerUDPRejection(k, logEvent{Event: "reject", ConnectionID: fmt.Sprintf("%d/%d", worker, i), Result: fmt.Sprint(k)})
			}
		})
	}
	wg.Go(func() {
		for range 1000 {
			server.flushRoomPeerUDPRejections()
		}
	})
	wg.Wait()
	server.flushRoomPeerUDPRejections()
	server.flushRoomPeerUDPRejections()
	totals := map[string]int{}
	kinds := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var e logEvent
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		k, n := 0, 1
		if e.Event == "reject_summary" {
			if _, err := fmt.Sscanf(e.Result, "%d_packets_%d", &k, &n); err != nil {
				t.Fatal(err)
			}
			if e.AggregateScope != "all_senders_in_rejection_bucket" {
				t.Fatal("scope absent")
			}
		} else {
			if _, err := fmt.Sscan(e.Result, &k); err != nil {
				t.Fatal(err)
			}
		}
		if n > totals[e.ConnectionID] {
			totals[e.ConnectionID] = n
		}
		kinds[e.ConnectionID] = k
	}
	perKind := make([]int, roomPeerUDPRejectKindCount)
	for id, n := range totals {
		perKind[kinds[id]] += n
	}
	for k, n := range perKind {
		want := 0
		for worker := 0; worker < 8; worker++ {
			for i := 0; i < 1000; i++ {
				if (worker+i)%roomPeerUDPRejectKindCount == k {
					want++
				}
			}
		}
		if n != want {
			t.Fatalf("kind=%d aggregate=%d want%d", k, n, want)
		}
	}
}
