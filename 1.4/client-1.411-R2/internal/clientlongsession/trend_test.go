package clientlongsession

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func metricHint(t *testing.T, tr *Trends, metric string) TrendHint {
	t.Helper()
	for _, h := range tr.Hints() {
		if h.Metric == metric {
			return h
		}
	}
	t.Fatal("missing metric")
	return TrendHint{}
}

func TestTrendRequiresTimeCoverageAndDoesNotTreatSpikeAsLeak(t *testing.T) {
	var short, spike, growth, unknown Trends
	for i := 0; i < 40; i++ {
		at := time.Duration(i) * 30 * time.Second
		stable := uint64(64 << 20)
		if i == 19 {
			stable = 1024 << 20
		}
		spike.Observe(at, Metrics{PrivateBytes: &stable})
		growth.Observe(at, Metrics{PrivateBytes: ptr(uint64(64+i*4) << 20)})
		unknown.Observe(at, Metrics{})
		if i < 10 {
			short.Observe(at, Metrics{PrivateBytes: ptr(uint64(64+i*100) << 20)})
		}
	}
	if metricHint(t, &short, "private_bytes").Status != "insufficient_data" {
		t.Fatal("short interval overclaimed")
	}
	if metricHint(t, &spike, "private_bytes").Status != "no_sustained_growth_in_retained_samples" {
		t.Fatal("isolated spike marked as leak")
	}
	if metricHint(t, &growth, "private_bytes").Status != "sustained_growth_observed" {
		t.Fatal("sustained growth not observed")
	}
	u := metricHint(t, &unknown, "private_bytes")
	if u.ValidSamples != 0 || u.Delta != nil {
		t.Fatal("missing values became zeros")
	}
	if len(growth.points) > 120 {
		t.Fatal("unbounded trend history")
	}
}

func TestTrendHistoryAndReversionStayBounded(t *testing.T) {
	var tr Trends
	for i := 0; i < 10000; i++ {
		value := uint64(64 << 20)
		if i < 9999 {
			value = 300 << 20
		}
		tr.Observe(time.Duration(i)*30*time.Second, Metrics{PrivateBytes: &value})
	}
	if len(tr.points) != 120 {
		t.Fatal("history is not bounded")
	}
	if metricHint(t, &tr, "private_bytes").Status == "sustained_growth_observed" {
		t.Fatal("reverted growth overclaimed")
	}
}

func TestTrendLongGapCannotBeCalledSustainedGrowth(t *testing.T) {
	var tr Trends
	for i := 0; i < 40; i++ {
		at := time.Duration(i) * 30 * time.Second
		if i >= 20 {
			at += time.Hour
		}
		tr.Observe(at, Metrics{PrivateBytes: ptr(uint64(64+i*4) << 20)})
	}
	if metricHint(t, &tr, "private_bytes").Status != "insufficient_time_coverage" {
		t.Fatal("blind hour presented as continuous observation")
	}
}

func TestNullZeroAndCounterResetAreDistinct(t *testing.T) {
	var m Metrics
	b, _ := json.Marshal(m)
	if !strings.Contains(string(b), `"private_bytes":null`) {
		t.Fatal("unknown not null")
	}
	m.PrivateBytes = ptr(uint64(0))
	m.CPUSeconds = ptr(2.0)
	m.PageFaults = ptr(uint32(3))
	addDeltas(&m, Metrics{CPUSeconds: ptr(4.0), PageFaults: ptr(uint32(7))}, 5)
	if m.CPUOneCorePercent != nil || m.PageFaultDelta != nil {
		t.Fatal("counter reset treated as a valid delta")
	}
	addDeltas(&m, Metrics{CPUSeconds: ptr(1.0), PageFaults: ptr(uint32(1))}, 5)
	if *m.CPUOneCorePercent != 20 || *m.PageFaultDelta != 2 {
		t.Fatal("delta calculation incorrect")
	}
}
