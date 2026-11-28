package clientadmission

import (
	"context"
	"time"
)

// A cold scan can include thousands of distinct images. Give each retry a
// fresh deadline while retaining the scanner's bounded cache between attempts.
const StartupTimeout = 50 * time.Second
const StartupAttempts = 3

type startupPolicy struct {
	attempts                int
	scanTimeout, retryDelay time.Duration
}

func CheckStartup(ctx context.Context, scan func(context.Context) Report, attempt func(int, Report)) Report {
	ctx, cancel := context.WithTimeout(ctx, StartupTimeout)
	defer cancel()
	return checkStartup(ctx, scan, attempt, startupPolicy{StartupAttempts, 15 * time.Second, 200 * time.Millisecond})
}

func checkStartup(ctx context.Context, scan func(context.Context) Report, attempt func(int, Report), policy startupPolicy) Report {
	result := Report{Verdict: Incomplete, Reason: "inspection_deadline"}
	for n := 1; n <= policy.attempts; n++ {
		if ctx.Err() != nil {
			return interruptedReport(ctx.Err(), result)
		}
		if attempt != nil {
			attempt(n, result)
		}
		scanCtx, cancel := context.WithTimeout(ctx, policy.scanTimeout)
		result = scan(scanCtx)
		scanErr := scanCtx.Err()
		cancel()
		// A scanner returning after its deadline cannot establish a clean result.
		// A positive runtime identification remains a denial without any retry.
		if scanErr != nil && result.Verdict != Denied {
			result = interruptedReport(scanErr, result)
		}
		if result.Verdict != Incomplete || n == policy.attempts {
			return result
		}
		timer := time.NewTimer(policy.retryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return interruptedReport(ctx.Err(), result)
		case <-timer.C:
		}
	}
	return result
}

func interruptedReport(err error, r Report) Report {
	r.Verdict = Incomplete
	r.Reason = "inspection_deadline"
	if err == context.Canceled {
		r.Reason = "inspection_cancelled"
	}
	return r
}
