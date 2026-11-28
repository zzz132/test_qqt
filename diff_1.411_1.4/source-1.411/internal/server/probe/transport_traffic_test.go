package probe

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestTransportTrafficDisjointBoundedLanes(t *testing.T) {
	var counter transportTrafficCounters
	start := time.Unix(1000, 0)
	var wg sync.WaitGroup
	for lane := range trafficLaneCount {
		wg.Go(func() {
			for range 1000 {
				counter.record(start, lane, transportLaneReport{InputPackets: 1, InputBytes: 148})
				counter.record(start, lane, transportLaneReport{OutputWrites: 1, OutputBytes: 112})
			}
		})
	}
	wg.Wait()
	counter.record(start, -1, transportLaneReport{OutputBytes: 999})
	counter.record(start, trafficLaneCount, transportLaneReport{OutputBytes: 999})
	if _, ok := counter.take(start.Add(9 * time.Second)); ok {
		t.Fatal("unbounded report frequency")
	}
	report, ok := counter.take(start.Add(10 * time.Second))
	if !ok || len(report.Lanes) != trafficLaneCount {
		t.Fatal(report)
	}
	for _, lane := range report.Lanes {
		if lane.InputPackets != 1000 || lane.InputBytes != 148000 || lane.OutputWrites != 1000 || lane.OutputBytes != 112000 ||
			lane.PeakSecondOutBytes != 112000 || lane.InputSizeBuckets[2] != 1000 || lane.OutputSizeBuckets[1] != 1000 || lane.DirectBytes != 0 {
			t.Fatal(lane)
		}
	}
	if _, ok := counter.take(start.Add(10 * time.Second)); ok {
		t.Fatal("duplicate report")
	}
	counter.record(start.Add(11*time.Second), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 17})
	report, ok = counter.take(start.Add(20 * time.Second))
	if !ok || len(report.Lanes) != 1 || report.Lanes[trafficLaneNames[0]].OutputBytes != 17 {
		t.Fatal("windows overlap", report)
	}
}

type trafficPartialHTTPWriter struct{ http.ResponseWriter }

func (writer trafficPartialHTTPWriter) Write(data []byte) (int, error) {
	return len(data) / 2, errors.New("interrupted")
}

func TestTransportTrafficCountsPartialHTTPWritesAndUnwrap(t *testing.T) {
	var counter transportTrafficCounters
	underlying := trafficPartialHTTPWriter{httptest.NewRecorder()}
	writer := transportHTTPWriter{underlying, &counter}
	if writer.Unwrap() != underlying {
		t.Fatal("controller lost underlying writer")
	}
	n, err := writer.Write(make([]byte, 80))
	if n != 40 || err == nil {
		t.Fatal(n, err)
	}
	report, ok := counter.take(time.Now().Add(11 * time.Second))
	lane := report.Lanes[trafficLaneNames[trafficSpectatorHTTP]]
	if !ok || lane.OutputWrites != 1 || lane.OutputBytes != 40 || lane.WriteErrors != 1 || lane.InputBytes != 0 {
		t.Fatal(lane)
	}
}

func TestTransportTrafficCalendarPeakSurvivesConcurrentTimestampReordering(t *testing.T) {
	var counter transportTrafficCounters
	start := time.Unix(1000, 0)
	counter.record(start, trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 100})
	counter.record(start.Add(time.Second), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 200})
	counter.record(start, trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 250})
	report, ok := counter.take(start.Add(10 * time.Second))
	lane := report.Lanes[trafficLaneNames[0]]
	if !ok || lane.OutputBytes != 550 || lane.PeakSecondOutBytes != 350 {
		t.Fatal(lane)
	}
}

func TestTransportTrafficSecondBinsJoinSplitCalendarSecond(t *testing.T) {
	var counter transportTrafficCounters
	start := time.Unix(1000, int64(250*time.Millisecond))
	// A reporting boundary at 1010.25 splits one actual UTC second. The old
	// maxima are only 600/700; disjoint bins preserve its full observed 1300.
	counter.record(start, trafficAdventureUDP, transportLaneReport{InputPackets: 1, InputBytes: 10})
	counter.record(time.Unix(1010, int64(100*time.Millisecond)), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 600})
	first, ok := counter.take(start.Add(10 * time.Second))
	if !ok || !first.SecondBinsComplete {
		t.Fatal(first)
	}
	counter.record(time.Unix(1010, int64(500*time.Millisecond)), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 700})
	second, ok := counter.take(start.Add(20 * time.Second))
	if !ok || !second.SecondBinsComplete {
		t.Fatal(second)
	}
	var joinedBytes, joinedWrites uint64
	for _, report := range []transportTrafficReport{first, second} {
		bins := report.OutputSecondBins[trafficLaneNames[trafficAdventureUDP]]
		if len(bins) != 1 || bins[0].UTCSecond != 1010 {
			t.Fatal(bins)
		}
		joinedBytes += bins[0].OutputBytes
		joinedWrites += bins[0].OutputWrites
	}
	if joinedBytes != 1300 || joinedWrites != 2 {
		t.Fatal("overlapping or missing physical write increments", joinedBytes, joinedWrites)
	}
}

func TestTransportTrafficSecondBinsBoundedLongFlushMarksIncomplete(t *testing.T) {
	var counter transportTrafficCounters
	start := time.Unix(1000, 0)
	for second := range transportSecondSlots + 4 {
		counter.record(start.Add(time.Duration(second)*time.Second), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 100})
	}
	report, ok := counter.take(start.Add(time.Duration(transportSecondSlots+4) * time.Second))
	if !ok || report.SecondBinsComplete || len(report.OutputSecondBins[trafficLaneNames[0]]) != transportSecondSlots || report.Lanes[trafficLaneNames[0]].OutputBytes != uint64(transportSecondSlots+4)*100 {
		t.Fatal("delayed flush must retain totals without claiming exact per-second bins", report)
	}
	counter.record(start.Add(time.Duration(transportSecondSlots+5)*time.Second), trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 17})
	report, ok = counter.take(start.Add(time.Duration(transportSecondSlots+14) * time.Second))
	if !ok || !report.SecondBinsComplete || len(report.OutputSecondBins[trafficLaneNames[0]]) != 1 || report.OutputSecondBins[trafficLaneNames[0]][0].OutputBytes != 17 {
		t.Fatal("bounded bins carried an old reporting window", report)
	}
}

func BenchmarkTransportTrafficInstrumentation(b *testing.B) {
	// Same 148-byte input and seven 112-byte compact relay copies. This is
	// counter CPU/allocation overhead, not a network or gameplay benchmark.
	for _, added := range []bool{false, true} {
		name := "existing_global"
		if added {
			name = "global_and_classified"
		}
		b.Run(name, func(b *testing.B) {
			var global roomPeerBandwidthCounters
			var classified transportTrafficCounters
			now := time.Unix(1000, 0)
			b.ReportAllocs()
			for range b.N {
				global.record(now, roomPeerBandwidthReport{SourceDatagrams: 1, InputBytes: 148, Datagrams: 7, PayloadBytes: 784})
				if added {
					classified.record(now, trafficAdventureUDP, transportLaneReport{InputPackets: 1, InputBytes: 148})
					for range 7 {
						classified.record(now, trafficAdventureUDP, transportLaneReport{OutputWrites: 1, OutputBytes: 112})
					}
				}
			}
		})
	}
}

func TestTransportTrafficQueueQuantilesDoNotAveragePercentiles(t *testing.T) {
	queue := newUDPReceiveQueue(2, 100)
	start := time.Unix(1000, 0)
	queue.start = start
	for index := range 100 {
		wait := time.Millisecond
		if index >= 95 {
			wait = 80 * time.Millisecond
		}
		if index == 99 {
			wait = 2 * time.Second
		}
		queue.handled(udpReceivedPacket{receivedAt: start}, start.Add(wait), start.Add(wait+250*time.Microsecond))
	}
	report, ok := queue.takeReport(start.Add(10 * time.Second))
	if !ok || report.Processed != 100 || report.QueueP95UpperMS != 1 || report.QueueP99UpperMS != 100 ||
		report.MaxQueueWaitMS != 2000 || report.HandlerP99UpperMS != 0.25 {
		t.Fatal(report)
	}
	queue.handled(udpReceivedPacket{receivedAt: start}, start, start)
	report, ok = queue.takeReport(start.Add(20 * time.Second))
	if !ok || report.Processed != 1 || report.QueueP99UpperMS != 0 {
		t.Fatal("histogram was not reset", report)
	}
}
