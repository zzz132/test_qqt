package clientadmission

import (
	"context"
	"time"
)

// StartupThenSupervise retains startup denial/retries, then watches only the
// exact retained process lifetime. No file/module or memory scans run in game.
func StartupThenSupervise(ctx context.Context, alive func() bool, scan func(context.Context) Report, ready func(Report)) (Report, bool) {
	if ctx.Err() != nil || !alive() {
		return Report{}, false
	}
	report := CheckStartup(ctx, scan, nil)
	if ctx.Err() != nil || !alive() {
		return Report{}, false
	}
	ready(report)
	if ctx.Err() != nil {
		return Report{}, false
	}
	if !report.Allowed() {
		return report, true
	}
	poll := time.NewTicker(500 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return Report{}, false
		case <-poll.C:
			if !alive() {
				return Report{}, false
			}
		}
	}
}
