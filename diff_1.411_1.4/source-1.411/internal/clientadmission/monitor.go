package clientadmission

import (
	"context"
	"time"
)

// WatchPolicy allows normal process/module churn a bounded grace period; an
// identified disallowed runtime is never given that grace. This is local
// admission only, with no account penalties or remotely accepted attestation.
type WatchPolicy struct {
	Interval        time.Duration
	IncompleteGrace time.Duration
	ScanTimeout     time.Duration
}

// DefaultWatchPolicy keeps a bounded grace period and per-scan deadline. The
// steady-state interval is 100s (10x the earlier 10s value): module enumeration
// and handle identity checks run at one tenth of the previous frequency.
// Changed/new modules are deeply checked on the next monitoring pass; each
// verified module is re-inspected after the scanner's 600s deep-cache interval.
var DefaultWatchPolicy = WatchPolicy{100 * time.Second, 30 * time.Second, 8 * time.Second}

// monitorLivenessPoll only asks the caller-owned process handle whether the
// game is still alive. It never enumerates modules, opens files or performs a
// scan, so the long steady-state interval cannot delay exit detection.
const monitorLivenessPoll = 500 * time.Millisecond

// Monitor returns only when the exact game process is gone, monitoring is
// cancelled, or a local denial must be enforced by its owning launcher.
func Monitor(ctx context.Context, alive func() bool, scan func(context.Context) Report, ready func(Report), policy WatchPolicy) (Report, bool) {
	var incompleteSince time.Time
	first := true
	for alive() {
		if ctx.Err() != nil {
			return Report{}, false
		}
		var r Report
		if first {
			// Readiness uses the same bounded retries as the pre-launch gate.
			// Do not terminate a new instance on a single enumeration race.
			r = CheckStartup(ctx, scan, nil)
		} else {
			scanContext, cancel := context.WithTimeout(ctx, policy.ScanTimeout)
			r = scan(scanContext)
			cancel()
		}
		if !alive() || ctx.Err() != nil {
			return Report{}, false
		}
		if first {
			first = false
			ready(r)
			if !r.Allowed() {
				return r, true
			}
		}
		if r.Verdict == Denied {
			return r, true
		}
		wait := policy.Interval
		if !r.Allowed() {
			if incompleteSince.IsZero() {
				incompleteSince = time.Now()
			}
			remaining := policy.IncompleteGrace - time.Since(incompleteSince)
			if remaining <= 0 {
				return r, true
			}
			// A long steady-state interval must not postpone the reviewed
			// incomplete grace. Retry no later than its deadline; a recovered
			// Clear still resets the grace below.
			if remaining < wait {
				wait = remaining
			}
		} else {
			incompleteSince = time.Time{}
		}
		if !waitForNextPass(ctx, alive, wait) {
			return Report{}, false
		}
	}
	return Report{}, false
}

// waitForNextPass waits out the monitoring interval while separately polling
// only the cheap lifetime check. A game exit or cancellation is therefore
// observed promptly even when the next full inspection is 100s away.
func waitForNextPass(ctx context.Context, alive func() bool, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	poll := time.NewTicker(monitorLivenessPoll)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return alive()
		case <-poll.C:
			if !alive() {
				return false
			}
		}
	}
}
