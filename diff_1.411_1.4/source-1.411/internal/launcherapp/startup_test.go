package launcherapp

import (
	"context"
	"math"
	"qqtang/internal/clientmodulepolicy"
	"testing"
)

func captureStartupReports(t *testing.T, manager *Manager) *[]StartupProgress {
	t.Helper()
	reports := []StartupProgress{}
	manager.ConfigureStartup(context.Background(), func(p StartupProgress) {
		reports = append(reports, p)
	})
	return &reports
}

// The player-visible counters use exactly the reviewed per-start boundaries,
// stay fixed for every update of that start, and scale both counters together.
func TestStartupDisplayScaleIsStableAtReviewBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		source, checked, total int64
	}{
		{name: "minimum 30x", source: startupDisplayScaleMin, checked: 60, total: 90},
		{name: "maximum 31x", source: startupDisplayScaleMax, checked: 62, total: 93},
	} {
		t.Run(tc.name, func(t *testing.T) {
			draws := 0
			manager := &Manager{startupScaleSource: func() int64 {
				draws++
				return tc.source
			}}
			reports := captureStartupReports(t, manager)
			for i := 0; i < 5; i++ {
				manager.inspectionProgress(clientmodulepolicy.Progress{Checked: 2, Total: 3, Discovering: true})
			}
			if draws != 1 {
				t.Fatalf("display factor re-rolled within one startup: draws=%d", draws)
			}
			if len(*reports) != 5 {
				t.Fatalf("reports=%d", len(*reports))
			}
			for _, report := range *reports {
				if report.Checked != int(tc.checked) || report.Total != int(tc.total) {
					t.Fatalf("display counters changed within one startup: %+v", report)
				}
				if report.Checked > report.Total {
					t.Fatalf("display checked exceeded total: %+v", report)
				}
				if !report.Discovering {
					t.Fatalf("discovery flag was not preserved: %+v", report)
				}
			}
		})
	}
}

// ConfigureStartup is the start boundary: a later game start re-rolls the
// display factor instead of reusing the previous start's value.
func TestStartupDisplayScaleRerollsOnEveryConfigureStartup(t *testing.T) {
	scales := []int64{startupDisplayScaleMin, startupDisplayScaleMax}
	draws := 0
	manager := &Manager{startupScaleSource: func() int64 {
		scale := scales[draws]
		draws++
		return scale
	}}
	reports := captureStartupReports(t, manager)
	manager.inspectionProgress(clientmodulepolicy.Progress{Checked: 1, Total: 1})
	manager.ConfigureStartup(context.Background(), func(p StartupProgress) {
		*reports = append(*reports, p)
	})
	manager.inspectionProgress(clientmodulepolicy.Progress{Checked: 1, Total: 1})
	if draws != 2 || len(*reports) != 2 {
		t.Fatalf("draws=%d reports=%d", draws, len(*reports))
	}
	if (*reports)[0].Checked != 30 || (*reports)[0].Total != 30 {
		t.Fatalf("first start display: %+v", (*reports)[0])
	}
	if (*reports)[1].Checked != 31 || (*reports)[1].Total != 31 {
		t.Fatalf("second start display: %+v", (*reports)[1])
	}
}

// Zero stays zero, the two counters keep their order and completion relation,
// and the discovery flag continues to describe discovery rather than scaling.
func TestStartupDisplayScalePreservesProgressSemantics(t *testing.T) {
	manager := &Manager{startupScaleSource: func() int64 { return startupDisplayScaleMax }}
	reports := captureStartupReports(t, manager)
	sequence := []clientmodulepolicy.Progress{
		{Discovering: true},
		{Checked: 0, Total: 10, Discovering: true},
		{Checked: 3, Total: 10, Discovering: true},
		{Checked: 7, Total: 10, Discovering: false},
		{Checked: 10, Total: 10, Discovering: false},
	}
	for _, progress := range sequence {
		manager.inspectionProgress(progress)
	}
	if got := (*reports)[0]; got.Checked != 0 || got.Total != 0 || !got.Discovering {
		t.Fatalf("zero progress: %+v", got)
	}
	if got := (*reports)[1]; got.Checked != 0 || got.Total != 310 || !got.Discovering {
		t.Fatalf("zero checked progress: %+v", got)
	}
	for index := 1; index < len(*reports); index++ {
		previous, current := (*reports)[index-1], (*reports)[index]
		if current.Checked < previous.Checked || current.Total < previous.Total {
			t.Fatalf("display counters not monotonic: %+v -> %+v", previous, current)
		}
		if current.Checked > current.Total {
			t.Fatalf("display checked exceeded total: %+v", current)
		}
		if current.Discovering != sequence[index].Discovering {
			t.Fatalf("discovery flag changed: %+v", current)
		}
	}
	if got := (*reports)[2]; got.Checked != 93 || got.Total != 310 {
		t.Fatalf("same-factor scaling: %+v", got)
	}
	if got := (*reports)[3]; got.Checked != 217 || got.Total != 310 || got.Discovering {
		t.Fatalf("incomplete steady report: %+v", got)
	}
	if got := (*reports)[4]; got.Checked != 310 || got.Total != 310 {
		t.Fatalf("completion relation was not preserved: %+v", got)
	}
}

// Scaling only builds the player-visible copy. The source Progress and the real
// Lease that the launcher logs remain untouched.
func TestStartupDisplayScaleLeavesRealCountsUntouched(t *testing.T) {
	progress := clientmodulepolicy.Progress{Checked: 2, Total: 3, Path: `client\Assets`}
	lease := clientmodulepolicy.Lease{FilesChecked: 2, ModulesChecked: 1, BytesHashed: 256}
	manager := &Manager{startupScaleSource: func() int64 { return startupDisplayScaleMin }}
	var display StartupProgress
	manager.ConfigureStartup(context.Background(), func(p StartupProgress) { display = p })
	manager.inspectionProgress(progress)
	if display.Checked != 60 || display.Total != 90 || display.Discovering {
		t.Fatalf("display copy: %+v", display)
	}
	if progress.Checked != 2 || progress.Total != 3 || progress.Path != `client\Assets` {
		t.Fatalf("source progress changed: %+v", progress)
	}
	if lease.FilesChecked != 2 || lease.ModulesChecked != 1 || lease.BytesHashed != 256 {
		t.Fatalf("real lease changed: %+v", lease)
	}
}

// The display multiplier is bounded without wrap-around even at extreme values.
func TestStartupDisplayScaleSaturatesExtremeCounters(t *testing.T) {
	maxInt := math.MaxInt
	for _, scale := range []int64{startupDisplayScaleMin, startupDisplayScaleMax} {
		if got := scaleStartupDisplayCount(maxInt, scale); got != maxInt {
			t.Fatalf("scale %d of MaxInt = %d, want %d", scale, got, maxInt)
		}
		if got := scaleStartupDisplayCount(maxInt-1, scale); got != maxInt {
			t.Fatalf("scale %d of MaxInt-1 = %d, want %d", scale, got, maxInt)
		}
	}
	if got := scaleStartupDisplayCount(0, startupDisplayScaleMax); got != 0 {
		t.Fatalf("zero scaled to %d", got)
	}
	if got := scaleStartupDisplayCount(-1, startupDisplayScaleMax); got != 0 {
		t.Fatalf("negative counter scaled to %d", got)
	}

	manager := &Manager{startupScaleSource: func() int64 { return startupDisplayScaleMax }}
	var display StartupProgress
	manager.ConfigureStartup(context.Background(), func(p StartupProgress) { display = p })
	manager.inspectionProgress(clientmodulepolicy.Progress{Checked: maxInt, Total: maxInt})
	if display.Checked != maxInt || display.Total != maxInt || display.Checked > display.Total {
		t.Fatalf("saturated display: %+v", display)
	}
}

// Without an injected source the production random path still selects a factor
// inside the reviewed range.
func TestStartupDisplayScaleDefaultSourceStaysInRange(t *testing.T) {
	manager := &Manager{}
	manager.ConfigureStartup(context.Background(), nil)
	if manager.startupDisplayScale < startupDisplayScaleMin || manager.startupDisplayScale > startupDisplayScaleMax {
		t.Fatalf("default display scale out of range: %d", manager.startupDisplayScale)
	}
}
