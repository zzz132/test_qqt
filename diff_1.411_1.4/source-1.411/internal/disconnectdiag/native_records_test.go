//go:build windows

package disconnectdiag

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// Establish a current-scene publication boundary before producing records.
// Old ring entries can have plausible ticks after a scene change; ticks alone
// cannot establish which scene produced them.
func evalAfterRecordBoundary(mem *fakeNativeMemory, pins nativePins, cfg *Config) AuxObservation {
	actual := mem.autonomies
	mem.autonomies = [][]byte{testAutonomy(0, 0, 0, 0, 0, 0, 0, 0)}
	mem.autIndex = 0
	gen := &nativeGeneration{}
	_ = evalNative(mem, pins, cfg, gen, time.Unix(999, 0))
	mem.autonomies, mem.autIndex = actual, 0
	return evalNative(mem, pins, cfg, gen, time.Unix(1000, 0))
}

func testRecordSlices(sequence, kind, id, serial, tick uint32, nativeX, nativeY, x, y int32, reason uint32) autonomyRecordSlices {
	head := make([]byte, autonomyRecordHeadSize)
	binary.LittleEndian.PutUint32(head[0:], sequence)
	binary.LittleEndian.PutUint32(head[4:], kind)
	binary.LittleEndian.PutUint32(head[8:], id)
	binary.LittleEndian.PutUint32(head[12:], serial)
	body := make([]byte, autonomyRecordBodySize)
	binary.LittleEndian.PutUint32(body[0:], tick)
	binary.LittleEndian.PutUint32(body[4:], uint32(nativeX))
	binary.LittleEndian.PutUint32(body[8:], uint32(nativeY))
	binary.LittleEndian.PutUint32(body[12:], uint32(x))
	binary.LittleEndian.PutUint32(body[16:], uint32(y))
	binary.LittleEndian.PutUint32(body[32:], reason)
	return autonomyRecordSlices{
		Slot: (sequence - 1) % autonomyRecordSlots, HeadBefore: head,
		Body: body, HeadAfter: append([]byte(nil), head...),
	}
}

func TestAutonomyRecordABIAndSegmentedWhitelist(t *testing.T) {
	if autonomyRecordSize != 96 || autonomyRecordHeadSize+16+autonomyRecordBodySize != 96 {
		t.Fatalf("unexpected ABI: total=%d head=%d body=%d", autonomyRecordSize, autonomyRecordHeadSize, autonomyRecordBodySize)
	}
	if autonomyRecordBodyOffset != 32 {
		t.Fatalf("body offset = %d", autonomyRecordBodyOffset)
	}
	if autonomyQ != 1024 || autonomyPixel(512) != 1 || autonomyPixel(-512) != -1 || autonomyPixel(511) != 0 || autonomyPixel(-511) != 0 {
		t.Fatalf("pixel rounding mismatch: Q=%d values=%d/%d/%d/%d", autonomyQ, autonomyPixel(512), autonomyPixel(-512), autonomyPixel(511), autonomyPixel(-511))
	}
	if !autonomyRecordSliceAllowed(0, 16) || !autonomyRecordSliceAllowed(32, 64) {
		t.Fatal("required head/body slices rejected")
	}
	if autonomyRecordSliceAllowed(16, 16) || autonomyRecordSliceAllowed(0, 96) || autonomyRecordSliceAllowed(32, 96) {
		t.Fatal("pointer range or full record slice accepted")
	}
	if allowedPydRead(formalD42Profile, autonomyRecordsRVA, autonomyRecordSize) || allowedPydRead(formalD42Profile, autonomyRecordsRVA+16, 16) {
		t.Fatal("generic ReadPyd accepted a record/pointer range")
	}
}

func TestAutonomyRecordZeroOffsetStillRecordsDraw(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.autonomies = [][]byte{
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
	}
	mem.autIndex = 0
	mem.records = map[uint32]autonomyRecordSlices{
		0: testRecordSlices(1, 1, 7, 9, 215210, 0, 0, 0, 0, 0),
	}
	obs := evalAfterRecordBoundary(mem, pins, cfg)
	if obs.Native == nil || obs.Native.Records.Valid != 1 {
		t.Fatalf("records = %+v", obs.Native)
	}
	if obs.Native.Records.Kind1ZeroOffset != 1 || obs.Native.Records.Kind1NonZeroOffset != 0 {
		t.Fatalf("zero offset counts = %+v", obs.Native.Records)
	}
	if obs.Native.Records.MaxAbsDX != 0 || obs.Native.Records.MaxAbsDY != 0 {
		t.Fatalf("max offset = %+v", obs.Native.Records)
	}
	if obs.Native.Autonomy.Draws != 1 {
		t.Fatalf("header draws = %d", obs.Native.Autonomy.Draws)
	}
	if strings.Contains(obs.Detail, "优化成功") || strings.Contains(obs.Detail, "根因") {
		t.Fatalf("detail overclaims: %s", obs.Detail)
	}
}

func TestAutonomyRecordReasonsAreFactsOnly(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.autonomies = [][]byte{
		testAutonomy(3, 3, 3, 0, 0, 0, 0, 0),
		testAutonomy(3, 3, 3, 0, 0, 0, 0, 0),
	}
	mem.autIndex = 0
	mem.records = map[uint32]autonomyRecordSlices{
		0: testRecordSlices(1, 1, 1, 1, 215210, 1024, 0, 1200, 0, 6), // Stale
		1: testRecordSlices(2, 1, 1, 2, 215211, 1024, 0, 1200, 0, 7), // ClockGap
		2: testRecordSlices(3, 1, 1, 3, 215212, 1024, 0, 1200, 0, 3), // NoPath
	}
	obs := evalAfterRecordBoundary(mem, pins, cfg)
	stats := obs.Native.Records
	if stats.Valid != 3 || stats.Kind1 != 3 || stats.ReasonCounts[6] != 1 || stats.ReasonCounts[7] != 1 || stats.ReasonCounts[3] != 1 {
		t.Fatalf("reason stats = %+v", stats)
	}
	for _, want := range []string{"Stale=1", "ClockGap=1", "NoPath=1"} {
		if !strings.Contains(obs.Detail, want) {
			t.Fatalf("detail missing %s: %s", want, obs.Detail)
		}
	}
	if strings.Contains(obs.Detail, "优化成功") || strings.Contains(obs.Detail, "根因") || strings.Contains(obs.Detail, "掉线") {
		t.Fatalf("reason frequency was overclaimed: %s", obs.Detail)
	}
}

func TestAutonomyRecordSequenceAndTickFilter(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.autonomies = [][]byte{
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
	}
	mem.autIndex = 0
	bad := testRecordSlices(1, 1, 1, 1, 215210, 0, 0, 0, 0, 0)
	bad.HeadAfter = append([]byte(nil), bad.HeadBefore...)
	binary.LittleEndian.PutUint32(bad.HeadAfter[0:], 999)
	mem.records = map[uint32]autonomyRecordSlices{0: bad}
	obs := evalAfterRecordBoundary(mem, pins, cfg)
	if obs.Native.Records.Valid != 0 || obs.Native.Records.Unknown != 1 || obs.Native.Records.Status != "unknown" {
		t.Fatalf("unstable sequence = %+v", obs.Native.Records)
	}

	mem, pins, cfg, _ = testNativeFixture(t)
	mem.autonomies = [][]byte{
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
		testAutonomy(1, 1, 1, 0, 0, 0, 0, 0),
	}
	mem.autIndex = 0
	mem.records = map[uint32]autonomyRecordSlices{
		0: testRecordSlices(1, 1, 1, 1, 100, 0, 0, 0, 0, 0),
	}
	obs = evalAfterRecordBoundary(mem, pins, cfg)
	if obs.Native.Records.Valid != 0 || obs.Native.Records.Filtered != 1 || obs.Native.Records.Status != "filtered" {
		t.Fatalf("old tick = %+v", obs.Native.Records)
	}
}

func TestAutonomyRecordLatestAtMost32(t *testing.T) {
	mem, pins, cfg, _ := testNativeFixture(t)
	mem.autonomies = [][]byte{
		testAutonomy(1000, 1000, 1000, 0, 0, 0, 0, 0),
		testAutonomy(1000, 1000, 1000, 0, 0, 0, 0, 0),
	}
	mem.autIndex = 0
	obs := evalAfterRecordBoundary(mem, pins, cfg)
	if obs.Native.Records.Examined != 32 {
		t.Fatalf("examined = %d", obs.Native.Records.Examined)
	}
	if mem.recordReads != 32 {
		t.Fatalf("record reads = %d", mem.recordReads)
	}
}

func TestRecordSequenceBoundaryRejectsOldSceneWithPlausibleTick(t *testing.T) {
	mem, _, _, _ := testNativeFixture(t)
	mem.records = map[uint32]autonomyRecordSlices{
		0: testRecordSlices(1, 1, 7, 1, 1001, 1024, 0, 2048, 0, 3),
		1: testRecordSlices(2, 1, 7, 2, 1002, 1024, 0, 2048, 0, 0),
	}
	gen := &nativeGeneration{RecordGeneration: 1, RecordStartTick: 1000, RecordFloor: 1}
	sample := sampleAutonomyRecords(mem, formalD42Profile, gen, AutonomyDiagnostics{Published: 2}, NativeCounters{SceneTick: 1002})
	if sample.Valid != 1 || sample.Filtered != 1 || sample.ReasonCounts[3] != 0 {
		t.Fatalf("old generation was reported as current: %+v", sample)
	}
}
