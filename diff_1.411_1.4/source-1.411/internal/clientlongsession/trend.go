package clientlongsession

import (
	"sort"
	"time"
)

type trendPoint struct {
	At     time.Duration
	Values map[string]float64
}
type Trends struct {
	points  []trendPoint
	last    time.Duration
	samples int
}
type TrendHint struct {
	Metric            string   `json:"metric"`
	Status            string   `json:"status"`
	ValidSamples      int      `json:"valid_samples"`
	SpanSeconds       float64  `json:"span_seconds"`
	MaximumGapSeconds float64  `json:"maximum_gap_seconds"`
	EarlyMedian       *float64 `json:"early_median"`
	LateMedian        *float64 `json:"late_median"`
	Delta             *float64 `json:"delta"`
}

func (t *Trends) Observe(at time.Duration, m Metrics) {
	t.samples++
	if len(t.points) > 0 && at-t.last < 30*time.Second {
		return
	}
	v := make(map[string]float64)
	if m.PrivateBytes != nil {
		v["private_bytes"] = float64(*m.PrivateBytes)
	}
	if m.WorkingSetBytes != nil {
		v["working_set_bytes"] = float64(*m.WorkingSetBytes)
	}
	for name, p := range map[string]*uint32{"handles": m.Handles, "threads": m.Threads, "gdi_objects": m.GDI, "user_objects": m.USER} {
		if p != nil {
			v[name] = float64(*p)
		}
	}
	if len(t.points) == 120 {
		copy(t.points, t.points[1:])
		t.points = t.points[:119]
	}
	t.points = append(t.points, trendPoint{at, v})
	t.last = at
}

func median(values []float64) float64 {
	v := append([]float64(nil), values...)
	sort.Float64s(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}

func (t *Trends) Hints() []TrendHint {
	var out []TrendHint
	for _, name := range []string{"private_bytes", "working_set_bytes", "handles", "threads", "gdi_objects", "user_objects"} {
		h := TrendHint{Metric: name, Status: "insufficient_data"}
		var vals []float64
		var first, last, maxGap time.Duration
		for _, p := range t.points {
			if v, ok := p.Values[name]; ok {
				if len(vals) == 0 {
					first = p.At
				} else if p.At-last > maxGap {
					maxGap = p.At - last
				}
				last = p.At
				vals = append(vals, v)
			}
		}
		h.ValidSamples = len(vals)
		h.SpanSeconds = (last - first).Seconds()
		h.MaximumGapSeconds = maxGap.Seconds()
		if len(vals) >= 20 && last-first >= 10*time.Minute {
			if maxGap > 2*time.Minute || last-first > time.Duration(len(vals))*90*time.Second {
				h.Status = "insufficient_time_coverage"
				out = append(out, h)
				continue
			}
			n := len(vals) / 3
			early, late := median(vals[:n]), median(vals[len(vals)-n:])
			delta := late - early
			h.EarlyMedian = &early
			h.LateMedian = &late
			h.Delta = &delta
			h.Status = "no_sustained_growth_in_retained_samples"
			threshold := 100.0
			if name == "threads" {
				threshold = 20
			}
			if name == "private_bytes" || name == "working_set_bytes" {
				threshold = 32 << 20
			}
			// Require a late-window shift AND a non-reverted last reading. This
			// is a hint, never a leak verdict or a statement about GC causality.
			if delta >= threshold && delta >= early*0.10 && vals[len(vals)-1] >= early+threshold {
				h.Status = "sustained_growth_observed"
			}
		}
		out = append(out, h)
	}
	return out
}
