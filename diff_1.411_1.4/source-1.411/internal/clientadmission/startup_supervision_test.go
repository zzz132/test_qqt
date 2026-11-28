package clientadmission

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartupSupervisionDoesNotRescan(t *testing.T) {
	var scans, ready atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, enforce := StartupThenSupervise(ctx, func() bool { return true }, func(context.Context) Report { scans.Add(1); return Report{Verdict: Clear} }, func(Report) { ready.Add(1) })
	if enforce || scans.Load() != 1 || ready.Load() != 1 {
		t.Fatalf("scans=%d ready=%d enforce=%v", scans.Load(), ready.Load(), enforce)
	}
}
func TestStartupSupervisionRetainsDenial(t *testing.T) {
	report, enforce := StartupThenSupervise(context.Background(), func() bool { return true }, func(context.Context) Report { return Report{Verdict: Denied} }, func(Report) {})
	if !enforce || report.Verdict != Denied {
		t.Fatal("startup denial was not preserved")
	}
}
