//go:build windows

package clientadmission

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func reducedLoadScan(s *Scanner, paths ...string) Report {
	return s.scan(context.Background(), []processImages{{paths, func() bool { return true }}}, nil)
}

// The steady-state frequency is lower but still bounded; first readiness and
// the incomplete grace remain on the pre-existing paths.
func TestRuntimeAdmissionSteadyStatePolicyStaysBounded(t *testing.T) {
	if DefaultWatchPolicy.Interval != 100*time.Second {
		t.Fatalf("steady interval changed beyond the reviewed value: %v", DefaultWatchPolicy.Interval)
	}
	if DefaultWatchPolicy.IncompleteGrace != 30*time.Second {
		t.Fatalf("incomplete grace was not preserved: %v", DefaultWatchPolicy.IncompleteGrace)
	}
	if DefaultWatchPolicy.ScanTimeout != 8*time.Second {
		t.Fatalf("per-scan deadline was not preserved: %v", DefaultWatchPolicy.ScanTimeout)
	}
	if deepInspectionCacheTTL != 600*time.Second {
		t.Fatalf("deep re-inspection interval changed beyond the reviewed value: %v", deepInspectionCacheTTL)
	}
}

// A verified module whose handle identity, size and timestamp are unchanged is
// served from cache without any ReaderAt call; a replacement that preserves
// path, size and timestamp but is a different physical file must be re-read.
func TestRuntimeAdmissionDeepCacheRequiresSamePhysicalFile(t *testing.T) {
	original := imageFile(t, "verified.png", fixtureImage(false, 0x1000))
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	replacement := imageFile(t, "replacement.tmp", fixtureCoreExports())
	if replacementInfo, err := os.Stat(replacement); err != nil || replacementInfo.Size() != info.Size() {
		t.Fatalf("replacement fixture differs in size: %v %v", replacementInfo, err)
	}
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	replacementInfo, err := os.Stat(replacement)
	if err != nil {
		t.Fatal(err)
	}
	if replacementInfo.Size() != info.Size() || !replacementInfo.ModTime().Equal(info.ModTime()) {
		t.Fatal("replacement must preserve size and timestamp")
	}
	if os.SameFile(info, replacementInfo) {
		t.Fatal("replacement must be a different physical file")
	}

	s := NewScanner()
	var reads int
	s.onRead = func() { reads++ }
	first := reducedLoadScan(s, original)
	if !first.Allowed() || first.Images != 1 || first.CacheHits != 0 {
		t.Fatalf("first inspection: %+v", first)
	}
	deep := reads
	if deep == 0 {
		t.Fatal("first inspection performed no ReaderAt read")
	}
	second := reducedLoadScan(s, original)
	if !second.Allowed() || second.Images != 1 || second.CacheHits != 1 {
		t.Fatalf("unchanged module: %+v", second)
	}
	t.Logf("deep ReaderAt calls=%d; unchanged cache hit extra reads=%d", deep, reads-deep)
	if reads != deep {
		t.Fatalf("cache hit performed %d extra ReaderAt reads", reads-deep)
	}

	// Rename gives the replacement a different file ID before it is opened at
	// the cached path; its size and timestamp are forced to the old values.
	if err := os.Rename(replacement, original); err != nil {
		t.Fatal(err)
	}
	renamedInfo, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	if renamedInfo.Size() != info.Size() || !renamedInfo.ModTime().Equal(info.ModTime()) {
		t.Fatal("renamed replacement must preserve size and timestamp")
	}
	if os.SameFile(info, renamedInfo) {
		t.Fatal("renamed replacement must retain its distinct physical identity")
	}
	third := reducedLoadScan(s, original)
	if third.Verdict != Denied || third.CacheHits != 0 {
		t.Fatalf("same path/size/mtime replacement reused stale Clear: %+v", third)
	}
	if reads == deep {
		t.Fatal("replacement file was not read")
	}
}

// The deep pass repeats after the reviewed interval, using an injected clock so
// the test does not wait. It is not skipped or cleared at some later point.
func TestRuntimeAdmissionDeepCacheExpiresOnInjectedClock(t *testing.T) {
	p := imageFile(t, "verified.dll", fixtureImage(false, 0x1000))
	s := NewScanner()
	clock := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return clock }
	var reads int
	s.onRead = func() { reads++ }
	first := reducedLoadScan(s, p)
	if !first.Allowed() || first.CacheHits != 0 {
		t.Fatalf("first inspection: %+v", first)
	}
	deep := reads
	clock = clock.Add(deepInspectionCacheTTL - time.Second)
	hit := reducedLoadScan(s, p)
	if !hit.Allowed() || hit.CacheHits != 1 || reads != deep {
		t.Fatalf("unexpired cache: %+v reads=%d", hit, reads)
	}
	clock = clock.Add(2 * time.Second)
	expired := reducedLoadScan(s, p)
	if !expired.Allowed() || expired.CacheHits != 0 {
		t.Fatalf("expired cache reused: %+v", expired)
	}
	t.Logf("deep ReaderAt calls before expiry=%d; after expiry=%d", deep, reads)
	if reads == deep {
		t.Fatal("expired module was not re-read")
	}
}

// Missing files and denials are never stored as Clear, so a later healthy state
// or a later replacement is inspected on its own merits.
func TestRuntimeAdmissionDeepCacheNeverStoresFailureOrDenial(t *testing.T) {
	p := filepath.Join(t.TempDir(), "module.dll")
	s := NewScanner()
	if missing := reducedLoadScan(s, p); missing.Verdict != Incomplete {
		t.Fatalf("missing image: %+v", missing)
	}
	if err := os.WriteFile(p, fixtureImage(false, 0x1000), 0600); err != nil {
		t.Fatal(err)
	}
	if clear := reducedLoadScan(s, p); !clear.Allowed() || clear.CacheHits != 0 {
		t.Fatalf("inspection failure was cached as Clear: %+v", clear)
	}
	later := time.Now().Add(time.Minute)
	if err := os.WriteFile(p, fixtureCoreExports(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if denied := reducedLoadScan(s, p); denied.Verdict != Denied || denied.CacheHits != 0 {
		t.Fatalf("restricted module: %+v", denied)
	}
	later = later.Add(time.Minute)
	if err := os.WriteFile(p, fixtureImage(false, 0x1000), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if restored := reducedLoadScan(s, p); !restored.Allowed() || restored.CacheHits != 0 {
		t.Fatalf("denial was cached as Clear: %+v", restored)
	}
}

// Executable content behind a resource extension still follows the PE rules,
// while a genuine image resource is verified once and then only identity /
// change checked.
func TestRuntimeAdmissionDeepCacheKeepsResourceAndExtensionRules(t *testing.T) {
	disguised := imageFile(t, "photo.png", fixtureCoreExports())
	if r := reducedLoadScan(NewScanner(), disguised); r.Verdict != Denied {
		t.Fatalf("PE content hidden behind .png was not denied: %+v", r)
	}
	resource := imageFile(t, "texture.png", fixtureResourceImages(t)["png"])
	s := NewScanner()
	var reads int
	s.onRead = func() { reads++ }
	first := reducedLoadScan(s, resource)
	if !first.Allowed() || first.Images != 1 || first.CacheHits != 0 {
		t.Fatalf("resource image: %+v", first)
	}
	deep := reads
	if deep == 0 {
		t.Fatal("resource inspection performed no ReaderAt read")
	}
	second := reducedLoadScan(s, resource)
	t.Logf("resource deep ReaderAt calls=%d; cache hit total=%d", deep, reads)
	if !second.Allowed() || second.Images != 1 || second.CacheHits != 1 || reads != deep {
		t.Fatalf("resource cache hit: %+v reads=%d", second, reads)
	}
}

// A cancellation raised through the injected clock during a warm cache hit
// must not be reported as Clear.
func TestRuntimeAdmissionCacheHitHonoursCancelledContext(t *testing.T) {
	p := imageFile(t, "verified.dll", fixtureImage(false, 0x1000))
	s := NewScanner()
	if warm := reducedLoadScan(s, p); !warm.Allowed() || warm.CacheHits != 0 {
		t.Fatalf("warm-up: %+v", warm)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.now = func() time.Time {
		cancel()
		return time.Now()
	}
	r := s.scan(ctx, []processImages{{[]string{p}, func() bool { return true }}}, nil)
	if r.Allowed() || r.Verdict != Incomplete {
		t.Fatalf("cancelled cache hit escaped as %+v", r)
	}
}

// Cancellation after a read (before the cache write) leaves no Clear entry and
// no permitted report.
func TestRuntimeAdmissionCancelledPassWritesNoCacheEntry(t *testing.T) {
	p := imageFile(t, "verified.dll", fixtureImage(false, 0x1000))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := NewScanner()
	s.onRead = func() { cancel() }
	r := s.scan(ctx, []processImages{{[]string{p}, func() bool { return true }}}, nil)
	if r.Allowed() || r.Verdict != Incomplete {
		t.Fatalf("cancelled pass: %+v", r)
	}
	if len(s.cache) != 0 {
		t.Fatalf("cancelled pass cached %d entries", len(s.cache))
	}
}

// Restricted modules are re-inspected rather than cached; only Clear is stored.
func TestRuntimeAdmissionDenialIsNeverCached(t *testing.T) {
	p := imageFile(t, "restricted.dll", fixtureCoreExports())
	s := NewScanner()
	var reads int
	s.onRead = func() { reads++ }
	first := reducedLoadScan(s, p)
	if first.Verdict != Denied || first.CacheHits != 0 {
		t.Fatalf("first denial: %+v", first)
	}
	deep := reads
	second := reducedLoadScan(s, p)
	if second.Verdict != Denied || second.CacheHits != 0 || reads == deep {
		t.Fatalf("denial was cached: %+v reads=%d->%d", second, deep, reads)
	}
	if len(s.cache) != 0 {
		t.Fatalf("denial populated the cache: %d entries", len(s.cache))
	}
}
