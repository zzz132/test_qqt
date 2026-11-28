package probe

import (
	"math"
	"net"
	"sync"
	"testing"
	"time"
)

func TestRoomPeerBandwidthCountsSuccessesAndBoundsReportRate(t *testing.T) {
	var counter roomPeerBandwidthCounters
	start := time.Unix(1000, 0)
	counter.record(start, roomPeerBandwidthReport{SourceDatagrams: 1, InputBytes: 148,
		Datagrams: 7, CompactedDatagrams: 7, PayloadBytes: 7 * 112, RouteBytesSaved: 7 * 36})
	counter.record(start.Add(time.Second), roomPeerBandwidthReport{SourceDatagrams: 1, InputBytes: 148, WriteErrors: 7})
	if _, ok := counter.take(start.Add(9999 * time.Millisecond)); ok {
		t.Fatal("logged before interval")
	}
	report, ok := counter.take(start.Add(10 * time.Second))
	if !ok || report.SourceDatagrams != 2 || report.InputBytes != 296 || report.Datagrams != 7 ||
		report.CompactedDatagrams != 7 || report.PayloadBytes != 784 || report.RouteBytesSaved != 252 ||
		report.WriteErrors != 7 || report.WindowMS != 10000 || math.Abs(report.PayloadMbps-0.0006272) > 1e-12 ||
		math.Abs(report.IPv4UDPEstimateMbps-0.000784) > 1e-12 || math.Abs(report.SavedMbps-0.0002016) > 1e-12 {
		t.Fatalf("wrong traffic accounting: %+v", report)
	}
	if _, ok := counter.take(start.Add(10 * time.Second)); ok {
		t.Fatal("second listener emitted duplicate report")
	}
	if _, ok := counter.take(start.Add(20 * time.Second)); ok {
		t.Fatal("idle listener emitted traffic report")
	}
	counter.record(start.Add(21*time.Second), roomPeerBandwidthReport{SourceDatagrams: 1, Datagrams: 1, PayloadBytes: 40})
	report, ok = counter.take(start.Add(30 * time.Second))
	if !ok || report.Datagrams != 1 || report.PayloadBytes != 40 || report.RouteBytesSaved != 0 || report.WindowMS != 10000 {
		t.Fatalf("window counters did not reset: %+v", report)
	}
}

func TestRoomPeerBandwidthConcurrentRoomsHaveExactAccounting(t *testing.T) {
	var counter roomPeerBandwidthCounters
	start := time.Unix(1000, 0)
	var wg sync.WaitGroup
	// 50 full eight-person rooms: 400 senders. Counts are a workload model,
	// not a claim of live Internet capacity or player count in production.
	for range 50 {
		wg.Go(func() {
			for range 8 * 60 {
				counter.record(start, roomPeerBandwidthReport{SourceDatagrams: 1, InputBytes: 148,
					Datagrams: 7, CompactedDatagrams: 7, PayloadBytes: 784, RouteBytesSaved: 252})
			}
		})
	}
	wg.Wait()
	report, ok := counter.take(start.Add(10 * time.Second))
	if !ok || report.SourceDatagrams != 24000 || report.Datagrams != 168000 ||
		report.PayloadBytes != 18816000 || report.RouteBytesSaved != 6048000 {
		t.Fatalf("lost counters under concurrent rooms: %+v", report)
	}
}

func TestRoomPeerBandwidthFailedWritesAreNotCountedAsSavings(t *testing.T) {
	server, _, _ := newRoomPeerUDPTestServer(t)
	socket := listenRoomPeerUDPTest(t)
	address := socket.LocalAddr()
	socket.Close()
	server.relayLegacyUDPMulticastPayload(socket, "closed", address.String(), 1_000_001, 7,
		[]byte{1, 2, 3}, []roomPeerUDPEndpoint{{PlayerID: 2, Address: socket.LocalAddr().(*net.UDPAddr)}}, "current")
	report, ok := server.roomPeerBandwidth.take(time.Now().Add(11 * time.Second))
	if !ok || report.WriteErrors != 1 || report.Datagrams != 0 || report.PayloadBytes != 0 || report.RouteBytesSaved != 0 {
		t.Fatalf("failed delivery counted as savings: %+v", report)
	}
}
