package clientadmission

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestRuntimeAdmissionMonitorNeverReadiesDeniedOrIncomplete(t *testing.T) {
	for _, verdict := range []Verdict{Denied, Incomplete, ""} {
		var readies int
		r, enforce := Monitor(context.Background(), func() bool { return true }, func(context.Context) Report { return Report{Verdict: verdict} },
			func(r Report) {
				readies++
				if r.Allowed() {
					t.Fatal("bad report readied")
				}
			}, WatchPolicy{time.Millisecond, time.Second, time.Second})
		if !enforce || r.Allowed() || readies != 1 {
			t.Fatalf("%+v %t ready=%d", r, enforce, readies)
		}
	}
}

func TestRuntimeAdmissionMonitorDetectsProgramStartedLater(t *testing.T) {
	var calls, readies int
	r, enforce := Monitor(context.Background(), func() bool { return true }, func(context.Context) Report {
		calls++
		if calls == 1 {
			return Report{Verdict: Clear}
		}
		return Report{Verdict: Denied, Reason: "epl_core_exports"}
	}, func(r Report) {
		readies++
		if !r.Allowed() {
			t.Fatal("startup not clear")
		}
	}, WatchPolicy{time.Millisecond, time.Hour, time.Second})
	if !enforce || r.Verdict != Denied || calls != 2 || readies != 1 {
		t.Fatalf("%+v enforce=%t calls=%d ready=%d", r, enforce, calls, readies)
	}
}

func TestRuntimeAdmissionMonitorGraceResetsAfterRecovery(t *testing.T) {
	var calls int
	r, enforce := Monitor(context.Background(), func() bool { return true }, func(context.Context) Report {
		calls++
		if calls < 6 && calls%2 != 0 {
			return Report{Verdict: Clear}
		}
		return Report{Verdict: Incomplete}
	}, func(Report) {}, WatchPolicy{time.Millisecond, 3 * time.Millisecond, time.Second})
	if !enforce || r.Verdict != Incomplete || calls < 6 {
		t.Fatalf("%+v enforce=%t calls=%d", r, enforce, calls)
	}
}

func TestRuntimeAdmissionMonitorLongIntervalKeepsIncompleteGrace(t *testing.T) {
	var scans atomic.Int32
	started := time.Now()
	r, enforce := Monitor(context.Background(), func() bool { return true }, func(context.Context) Report {
		scans.Add(1)
		return Report{Verdict: Incomplete, Reason: "image_inspection_unavailable"}
	}, func(Report) {}, WatchPolicy{time.Hour, 50 * time.Millisecond, time.Second})
	if !enforce || r.Verdict != Incomplete || scans.Load() < 2 {
		t.Fatalf("%+v enforce=%t scans=%d", r, enforce, scans.Load())
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("incomplete grace enforcement took %s", elapsed)
	}
}

func TestRuntimeAdmissionMonitorExitsWithOwnedClientOrCancellation(t *testing.T) {
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	r, enforce := Monitor(ctx, func() bool { return true }, func(context.Context) Report {
		calls.Add(1)
		cancel()
		return Report{Verdict: Denied}
	}, func(Report) { t.Fatal("cancelled ready callback") }, WatchPolicy{time.Second, time.Second, time.Second})
	if enforce || r.Verdict != "" || calls.Load() != 1 {
		t.Fatalf("%+v %t", r, enforce)
	}
	r, enforce = Monitor(context.Background(), func() bool { return false }, func(context.Context) Report { t.Fatal("inspected after game exit"); return Report{} },
		func(Report) { t.Fatal("ready after exit") }, DefaultWatchPolicy)
	if enforce || r.Verdict != "" {
		t.Fatalf("%+v %t", r, enforce)
	}
}

// A long steady-state interval must not delay observing that the owned game
// exited, and the lightweight lifetime poll must not trigger another scan.
func TestRuntimeAdmissionMonitorDetectsExitDuringLongIntervalWithoutRescan(t *testing.T) {
	var alive atomic.Bool
	alive.Store(true)
	var scans atomic.Int32
	go func() {
		time.Sleep(100 * time.Millisecond)
		alive.Store(false)
	}()
	started := time.Now()
	r, enforce := Monitor(context.Background(), alive.Load, func(context.Context) Report {
		scans.Add(1)
		return Report{Verdict: Clear}
	}, func(Report) {}, WatchPolicy{time.Hour, time.Second, time.Second})
	if enforce || r.Verdict != "" || scans.Load() != 1 {
		t.Fatalf("%+v enforce=%t scans=%d", r, enforce, scans.Load())
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("owned game exit observed after %s", elapsed)
	}
}

func TestRuntimeAdmissionMonitorRetriesInitialSnapshotBeforeReady(t *testing.T) {
	calls, readies := 0, 0
	r, enforce := Monitor(context.Background(), func() bool { return true }, func(context.Context) Report {
		calls++
		if calls == 1 {
			return Report{Verdict: Incomplete, Reason: "process_snapshot_unavailable"}
		}
		if calls == 2 {
			return Report{Verdict: Clear}
		}
		return Report{Verdict: Denied, Reason: "epl_core_exports"}
	}, func(r Report) {
		readies++
		if !r.Allowed() {
			t.Fatal("readied before retry recovered")
		}
	}, WatchPolicy{time.Millisecond, time.Second, time.Second})
	if !enforce || r.Verdict != Denied || calls != 3 || readies != 1 {
		t.Fatalf("%+v enforce=%v calls=%d readies=%d", r, enforce, calls, readies)
	}
}
