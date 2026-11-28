package clientadmission

import (
	"context"
	"testing"
	"time"
)

func TestStartupRetryHasFreshDeadlineAfterColdScanTimeout(t *testing.T) {
	calls := 0
	previous := Report{}
	r := checkStartup(context.Background(), func(ctx context.Context) Report {
		calls++
		if calls == 1 {
			<-ctx.Done()
			return Report{Verdict: Incomplete, Reason: "inspection_deadline", Images: 73}
		}
		if ctx.Err() != nil {
			t.Fatal("retry inherited expired scan context")
		}
		return Report{Verdict: Clear, Images: 100}
	}, func(attempt int, last Report) {
		if attempt == 2 {
			previous = last
		}
	}, startupPolicy{3, 10 * time.Millisecond, time.Millisecond})
	if !r.Allowed() || calls != 2 || previous.Images != 73 || previous.Reason != "inspection_deadline" {
		t.Fatalf("%+v calls=%d previous=%+v", r, calls, previous)
	}
}
func TestStartupRetryLimitsAndDenial(t *testing.T) {
	for _, tc := range []struct {
		verdict Verdict
		calls   int
	}{{Denied, 1}, {Incomplete, 3}, {"", 1}, {Clear, 1}} {
		calls := 0
		r := checkStartup(context.Background(), func(context.Context) Report { calls++; return Report{Verdict: tc.verdict} }, nil, startupPolicy{3, time.Second, time.Millisecond})
		if calls != tc.calls || r.Verdict != tc.verdict {
			t.Fatalf("%s: %+v calls=%d", tc.verdict, r, calls)
		}
	}
}
func TestStartupRetryNeverAllowsLateCleanResult(t *testing.T) {
	r := checkStartup(context.Background(), func(ctx context.Context) Report { <-ctx.Done(); return Report{Verdict: Clear} }, nil, startupPolicy{2, time.Millisecond, time.Millisecond})
	if r.Allowed() || r.Reason != "inspection_deadline" {
		t.Fatal(r)
	}
}
func TestStartupRetryCancellationAndOverallDeadline(t *testing.T) {
	for _, cancelDuringScan := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		if !cancelDuringScan {
			cancel()
		}
		r := checkStartup(ctx, func(context.Context) Report { calls++; cancel(); return Report{Verdict: Incomplete} }, nil, startupPolicy{3, time.Second, time.Hour})
		if r.Allowed() || r.Reason != "inspection_cancelled" || calls > 1 {
			t.Fatalf("%+v calls=%d", r, calls)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	calls := 0
	r := checkStartup(ctx, func(ctx context.Context) Report { calls++; <-ctx.Done(); return Report{Verdict: Incomplete} }, nil, startupPolicy{3, time.Second, time.Hour})
	if r.Allowed() || calls != 1 || r.Reason != "inspection_deadline" {
		t.Fatalf("%+v calls=%d", r, calls)
	}
}
