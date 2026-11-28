//go:build windows

package netdiag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	testPID     = uint32(4242)
	testCreated = uint64(169999999999999999)
)

func testTarget() NativeTarget {
	return NativeTarget{
		PID:      testPID,
		Created:  testCreated,
		Image:    `C:\QQT\QQT.exe`,
		Instance: "practice-alpha",
	}
}

type testSock struct {
	slot         int
	id           string
	gen          uint64
	rawOK        uint64
	rawFail      uint64
	type2        uint64
	rejected     uint64
	decompressed uint64
	control      uint64
}

func (s testSock) wire() map[string]any {
	apis := make([]any, 0, nativeAPICount)
	for _, name := range []string{"RecvFrom", "Recv", "MfcRecvFrom", "MfcRecv"} {
		apis = append(apis, map[string]any{
			"api":                    name,
			"entered":                s.rawOK,
			"succeeded":              s.rawOK - s.rawFail,
			"failed":                 s.rawFail,
			"lastEnterSerial":        10,
			"lastCompleteSerial":     9,
			"completedRequestLength": 32,
			"completedRequestFlags":  0,
			"completedResult":        5,
			"completedError":         0,
		})
	}
	return map[string]any{
		"slot":                        s.slot,
		"socket":                      s.id,
		"generation":                  s.gen,
		"active":                      true,
		"metadataKnownMask":           7,
		"localPort":                   40001,
		"peerPort":                    40002,
		"socketType":                  2,
		"metadataAgeMsAtSourceSample": 12,
		"apis":                        apis,
		"rawSucceeded":                s.rawOK,
		"rawFailed":                   s.rawFail,
		"rawLastSerial":               9,
		"rawLastResult":               -1,
		"rawLastError":                10035, // WSAEWOULDBLOCK: no data at that moment.
		"controlSeen":                 map[string]any{"QUR": 1, "QRV": 2, "QRC": 3, "QDP": 4},
		"controlConsumed":             s.control,
		"decompressed":                s.decompressed,
		"rejected":                    s.rejected,
		"type2Returned":               s.type2,
		"failedClose":                 0,
	}
}

func sampleEvent(seq, tick, scope uint64, sockets ...map[string]any) map[string]any {
	list := make([]any, 0, len(sockets))
	for _, socket := range sockets {
		list = append(list, socket)
	}
	return map[string]any{
		"event":                  "socket_observation_read",
		"pid":                    testPID,
		"created":                strconv.FormatUint(testCreated, 10),
		"observation":            seq,
		"status":                 "Ok",
		"win32Error":             0,
		"observerTickMs":         tick + 5,
		"processAlive":           true,
		"stopped":                false,
		"transportSnapshotValid": true,
		"sourceAgeMs":            10,
		"publicationAgeMs":       5,
		"sourceFresh":            true,
		"publicationFresh":       true,
		"sequence":               strconv.FormatUint(seq, 10),
		"sourceSampleTick":       strconv.FormatUint(tick, 10),
		"publishedTick":          strconv.FormatUint(tick+1, 10),
		"payloadValidation":      "ValidRSV2",
		"sequenceState":          "New",
		"isNewPublication":       true,
		"isNewSourceSample":      true,
		"countersPresented":      true,
		"scope":                  scope,
		"enabled":                true,
		"reportedIncomplete":     false,
		"incomplete":             false,
		"overflow":               false,
		"droppedContention":      0,
		"droppedFull":            0,
		"staleTokens":            0,
		"invalidInputs":          0,
		"lastCallSerial":         100,
		"lastSlotGeneration":     2,
		"sockets":                list,
	}
}

func wireLines(items ...any) []byte {
	var buf bytes.Buffer
	for _, item := range items {
		switch value := item.(type) {
		case map[string]any:
			encoded, err := json.Marshal(value)
			if err != nil {
				panic(err)
			}
			buf.Write(encoded)
		case string:
			buf.WriteString(value)
		default:
			panic("wireLines: unsupported item")
		}
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func rejectCount(rep NativeReceiveReport, reason NativeReject) int {
	for _, entry := range rep.Rejects {
		if entry.Reason == reason {
			return entry.Count
		}
	}
	return 0
}

func hasUnknown(rep NativeReceiveReport, unknown NativeUnknown) bool {
	for _, entry := range rep.Unknowns {
		if entry == unknown {
			return true
		}
	}
	return false
}

func hasLimitation(rep NativeReceiveReport, limitation NativeLimitation) bool {
	for _, entry := range rep.Limitations {
		if entry == limitation {
			return true
		}
	}
	return false
}

func deltaReasonCount(rep NativeReceiveReport, reason NativeDeltaReason) int {
	count := 0
	for _, socket := range rep.Sockets {
		for _, delta := range socket.Deltas {
			if delta.Reason == reason {
				count++
			}
		}
	}
	return count
}

func TestNativeReportComparableDeltas(t *testing.T) {
	first := testSock{slot: 0, id: "129735", gen: 1, rawOK: 10, rawFail: 1, type2: 8, decompressed: 8, control: 8}
	second := testSock{slot: 0, id: "129735", gen: 1, rawOK: 20, rawFail: 1, type2: 16, decompressed: 16, control: 16}
	third := testSock{slot: 0, id: "129735", gen: 1, rawOK: 35, rawFail: 3, type2: 30, decompressed: 28, control: 27, rejected: 1}
	data := wireLines(
		sampleEvent(1, 1000, 9, first.wire()),
		sampleEvent(2, 1500, 9, second.wire()),
		sampleEvent(3, 2000, 9, third.wire()),
	)
	rep := nativeReportFromOutput(data, testTarget())

	if rep.Status != NativeStatusObservedComparable {
		t.Fatalf("status = %q, want %q (unknowns=%v)", rep.Status, NativeStatusObservedComparable, rep.Unknowns)
	}
	if rep.EffectiveSamples != 3 || rep.Observations != 3 {
		t.Fatalf("effective=%d observations=%d, want 3/3", rep.EffectiveSamples, rep.Observations)
	}
	if rep.FirstObserverTickMs != 1005 || rep.LastObserverTickMs != 2005 || rep.ObserverSpanMs != 1000 {
		t.Fatalf("observer window = %d..%d span %d", rep.FirstObserverTickMs, rep.LastObserverTickMs, rep.ObserverSpanMs)
	}
	if rep.ObservedSpanMs != 1000 {
		t.Fatalf("producer sample span = %d, want 1000", rep.ObservedSpanMs)
	}
	if len(rep.Samples) != 3 || rep.Samples[0].Sequence != 1 || rep.Samples[2].Sequence != 3 {
		t.Fatalf("samples = %+v", rep.Samples)
	}
	if len(rep.Sockets) != 1 {
		t.Fatalf("sockets = %d, want 1", len(rep.Sockets))
	}
	sum := rep.Sockets[0]
	if sum.SocketTag != "s00-g1" || sum.Generation != 1 {
		t.Fatalf("socket tag = %q generation = %d", sum.SocketTag, sum.Generation)
	}
	if sum.LocalPort != 40001 || sum.PeerPort != 40002 || !sum.SocketTypeKnown || sum.SocketType != 2 {
		t.Fatalf("socket metadata = %+v", sum)
	}
	if sum.ComparableDeltas != 2 {
		t.Fatalf("comparable deltas = %d, want 2", sum.ComparableDeltas)
	}
	want := NativeCounterDelta{
		RawSucceeded:    25,
		RawFailed:       2,
		Type2Returned:   22,
		Rejected:        1,
		Decompressed:    20,
		ControlConsumed: 19,
	}
	if sum.KnownDeltaTotals.RawSucceeded != want.RawSucceeded ||
		sum.KnownDeltaTotals.RawFailed != want.RawFailed ||
		sum.KnownDeltaTotals.Type2Returned != want.Type2Returned ||
		sum.KnownDeltaTotals.Rejected != want.Rejected ||
		sum.KnownDeltaTotals.Decompressed != want.Decompressed ||
		sum.KnownDeltaTotals.ControlConsumed != want.ControlConsumed {
		t.Fatalf("delta totals = %+v, want %+v", sum.KnownDeltaTotals, want)
	}
	if sum.KnownDeltaTotals.APISucceeded[0] != 23 || sum.KnownDeltaTotals.APIEntered[0] != 25 {
		t.Fatalf("api delta totals = %+v", sum.KnownDeltaTotals)
	}
	if !sum.Latest.RawLast.Known || sum.Latest.RawLast.Serial != 9 ||
		sum.Latest.RawLast.Result != -1 || sum.Latest.RawLast.WSAError != 10035 {
		t.Fatalf("raw last = %+v", sum.Latest.RawLast)
	}
	if sum.LowerBound {
		t.Fatalf("unexpected lower-bound flag")
	}
	if sum.DeltaFromSourceTick != 1000 || sum.DeltaToSourceTick != 2000 || sum.DeltaSpanMs != 1000 {
		t.Fatalf("covered tick window = %d..%d span %d", sum.DeltaFromSourceTick, sum.DeltaToSourceTick, sum.DeltaSpanMs)
	}
	if len(sum.Deltas) != 2 || sum.Deltas[0].Reason != NativeDeltaComparable ||
		!sum.Deltas[0].Known || sum.Deltas[0].FromObserverTickMs != 1005 ||
		sum.Deltas[0].ToObserverTickMs != 1505 || sum.Deltas[0].ObserverSpanMs != 500 {
		t.Fatalf("delta detail = %+v", sum.Deltas)
	}
	if rep.WinsockReceiveCalls != NativeVerificationObservedReceiveCallCounters {
		t.Fatalf("winsock verification = %q", rep.WinsockReceiveCalls)
	}
	if rep.Type2ReturnedCalls != NativeVerificationObservedType2Returned {
		t.Fatalf("type2 verification = %q", rep.Type2ReturnedCalls)
	}
	if rep.GameLogicRemotePlayerDelivery != NativeVerificationUnknown ||
		rep.PeerTransmission != NativeVerificationUnknown ||
		rep.NetworkLoss != NativeVerificationUnknown {
		t.Fatalf("downstream claims must remain Unknown: %+v", rep)
	}
	for _, limitation := range []NativeLimitation{
		NativeLimitationReceiveCallsNotBytes,
		NativeLimitationType2SeparateLayer,
		NativeLimitationWouldBlockNotLoss,
		NativeLimitationZeroDoesNotExcludeTraffic,
	} {
		if !hasLimitation(rep, limitation) {
			t.Fatalf("missing limitation %q", limitation)
		}
	}
}

func TestNativeReportMissingChannel(t *testing.T) {
	sock := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	receive := sampleEvent(1, 1000, 9, sock.wire())
	receive["channel"] = "registration"
	registration := sampleEvent(2, 1100, 9, sock.wire())
	registration["event"] = "socket_registration_read"
	registration["channel"] = "registration"
	errorEvent := map[string]any{
		"event":           "reader_open_failed",
		"status":          "Win32Failure",
		"pid":             testPID,
		"win32Error":      2,
		"readerOpenStage": "OpenPublicationMutex",
	}
	accessDenied := map[string]any{
		"event":           "reader_open_failed",
		"status":          "Win32Failure",
		"pid":             testPID,
		"win32Error":      5,
		"readerOpenStage": "OpenReadOnlyMapping",
	}

	rep := nativeReportFromOutput(wireLines(receive, registration, errorEvent, errorEvent, accessDenied), testTarget())
	if rep.EffectiveSamples != 0 || rep.RejectedSamples != 1 {
		t.Fatalf("effective=%d rejected=%d, want 0/1", rep.EffectiveSamples, rep.RejectedSamples)
	}
	if got := rejectCount(rep, NativeRejectChannelMismatch); got != 1 {
		t.Fatalf("channel rejects = %d, want 1", got)
	}
	if rep.Status != NativeStatusUnknown {
		t.Fatalf("status = %q, want Unknown", rep.Status)
	}
	if !hasUnknown(rep, NativeUnknownNoFreshSample) {
		t.Fatalf("unknowns = %v", rep.Unknowns)
	}
	if !hasUnknown(rep, NativeUnknownHelperErrorEvent) {
		t.Fatalf("helper error event not classified: %v", rep.Unknowns)
	}
	if len(rep.HelperStatuses) != 1 || rep.HelperStatuses[0].Status != NativeHelperStatusWin32Failure {
		t.Fatalf("helper statuses = %+v", rep.HelperStatuses)
	}
	if len(rep.HelperFailures) != 2 {
		t.Fatalf("helper failures = %+v, want 2 distinct shapes", rep.HelperFailures)
	}
	firstFailure := rep.HelperFailures[0]
	if firstFailure.Event != NativeHelperEventReaderOpenFailed ||
		firstFailure.ReaderOpenStage != NativeReaderOpenStageOpenPublicationMutex ||
		!firstFailure.Win32ErrorKnown || firstFailure.Win32Error != 2 || firstFailure.Count != 2 {
		t.Fatalf("first failure = %+v", firstFailure)
	}
	secondFailure := rep.HelperFailures[1]
	if secondFailure.ReaderOpenStage != NativeReaderOpenStageOpenReadOnlyMapping ||
		!secondFailure.Win32ErrorKnown || secondFailure.Win32Error != 5 || secondFailure.Count != 1 {
		t.Fatalf("second failure = %+v", secondFailure)
	}
	if rep.WinsockReceiveCalls != NativeVerificationUnknown {
		t.Fatalf("winsock verification = %q, want Unknown", rep.WinsockReceiveCalls)
	}
}

func TestNativeReportStaleAndClosed(t *testing.T) {
	sock := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	stale := sampleEvent(1, 1000, 9, sock.wire())
	stale["sourceFresh"] = false
	deadafter := sampleEvent(2, 1100, 9, sock.wire())
	deadafter["processAlive"] = false
	closed := sampleEvent(3, 1200, 9, sock.wire())
	closed["stopped"] = true
	stoppedUnknown := sampleEvent(4, 1300, 9, sock.wire())
	stoppedUnknown["stopped"] = nil
	oldAge := sampleEvent(5, 1400, 9, sock.wire())
	oldAge["sourceAgeMs"] = nativeMaxSampleAgeMs + 1

	rep := nativeReportFromOutput(wireLines(stale, deadafter, closed, stoppedUnknown, oldAge), testTarget())
	if rep.EffectiveSamples != 0 {
		t.Fatalf("effective = %d, want 0", rep.EffectiveSamples)
	}
	for reason, want := range map[NativeReject]int{
		NativeRejectStale:           2,
		NativeRejectProcessNotAlive: 1,
		NativeRejectProducerClosed:  1,
		NativeRejectStoppedUnknown:  1,
	} {
		if got := rejectCount(rep, reason); got != want {
			t.Fatalf("reject %s = %d, want %d (all=%+v)", reason, got, want, rep.Rejects)
		}
	}
	if rep.Status != NativeStatusUnknown || rep.WinsockReceiveCalls != NativeVerificationUnknown {
		t.Fatalf("status=%q winsock=%q", rep.Status, rep.WinsockReceiveCalls)
	}
}

func TestNativeReportTargetMismatch(t *testing.T) {
	sock := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	wrongPID := sampleEvent(1, 1000, 9, sock.wire())
	wrongPID["pid"] = testPID + 1
	wrongCreated := sampleEvent(2, 1100, 9, sock.wire())
	wrongCreated["created"] = strconv.FormatUint(testCreated+1, 10)

	rep := nativeReportFromOutput(wireLines(wrongPID, wrongCreated), testTarget())
	if rep.EffectiveSamples != 0 {
		t.Fatalf("effective = %d, want 0", rep.EffectiveSamples)
	}
	if got := rejectCount(rep, NativeRejectTargetMismatch); got != 2 {
		t.Fatalf("target mismatch rejects = %d, want 2 (all=%+v)", got, rep.Rejects)
	}
	if len(rep.Sockets) != 0 {
		t.Fatalf("sockets = %+v, want none", rep.Sockets)
	}
}

func TestNativeReportSchema(t *testing.T) {
	sock := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	badSchema := sampleEvent(1, 1000, 9, sock.wire())
	badSchema["payloadValidation"] = "BadPayloadScope"
	registrationSchema := sampleEvent(2, 1100, 9, sock.wire())
	registrationSchema["payloadValidation"] = "ValidRSO2"
	badTransport := sampleEvent(3, 1200, 9, sock.wire())
	badTransport["transportSnapshotValid"] = false

	rep := nativeReportFromOutput(wireLines(badSchema, registrationSchema, badTransport), testTarget())
	if got := rejectCount(rep, NativeRejectSchema); got != 2 {
		t.Fatalf("schema rejects = %d, want 2 (all=%+v)", got, rep.Rejects)
	}
	if got := rejectCount(rep, NativeRejectTransportInvalid); got != 1 {
		t.Fatalf("transport rejects = %d, want 1", got)
	}
	if rep.EffectiveSamples != 0 || rep.Status != NativeStatusUnknown {
		t.Fatalf("effective=%d status=%q", rep.EffectiveSamples, rep.Status)
	}
}

func TestNativeReportDuplicateSequence(t *testing.T) {
	sock := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	base := sampleEvent(5, 2000, 9, sock.wire())
	duplicate := sampleEvent(5, 2000, 9, sock.wire())
	conflict := sampleEvent(5, 2001, 9, sock.wire())
	notNew := sampleEvent(6, 2000, 9, sock.wire())

	rep := nativeReportFromOutput(wireLines(base, duplicate, conflict, notNew), testTarget())
	if rep.EffectiveSamples != 1 || rep.DuplicateSamples != 1 {
		t.Fatalf("effective=%d duplicates=%d, want 1/1", rep.EffectiveSamples, rep.DuplicateSamples)
	}
	if rep.Status != NativeStatusSingleFreshSample {
		t.Fatalf("status = %q", rep.Status)
	}
	if got := rejectCount(rep, NativeRejectSequenceConflict); got != 1 {
		t.Fatalf("sequence conflict rejects = %d, want 1", got)
	}
	if got := rejectCount(rep, NativeRejectNotNewSourceSample); got != 1 {
		t.Fatalf("not-new rejects = %d, want 1", got)
	}
	if len(rep.Sockets) != 1 || rep.Sockets[0].ComparableDeltas != 0 {
		t.Fatalf("a duplicate must not create a delta: %+v", rep.Sockets)
	}
	if rep.WinsockReceiveCalls != NativeVerificationUnknown {
		t.Fatalf("winsock verification = %q, want Unknown with one sample", rep.WinsockReceiveCalls)
	}
}

func TestNativeReportGenerationScopeRegression(t *testing.T) {
	gen1 := func(raw, control uint64) testSock {
		return testSock{slot: 0, id: "129735", gen: 1, rawOK: raw, control: control, type2: control, decompressed: control}
	}
	gen2 := func(raw, control uint64) testSock {
		return testSock{slot: 0, id: "129735", gen: 2, rawOK: raw, control: control, type2: control, decompressed: control}
	}
	other := testSock{slot: 0, id: "777777", gen: 2, rawOK: 130, control: 130, type2: 130, decompressed: 130}

	data := wireLines(
		sampleEvent(1, 1000, 7, gen1(10, 10).wire()),
		sampleEvent(2, 1100, 7, gen1(4, 4).wire()), // regression, cannot subtract
		sampleEvent(3, 1200, 7, gen1(9, 9).wire()), // rebased: +5
		sampleEvent(4, 1300, 7, gen2(100, 100).wire()),
		sampleEvent(5, 1400, 8, gen2(110, 110).wire()), // scope change, cannot subtract
		sampleEvent(6, 1500, 8, gen2(120, 120).wire()), // +10
		sampleEvent(7, 1600, 8, other.wire()),          // same slot+gen, different socket identity
	)
	rep := nativeReportFromOutput(data, testTarget())

	if rep.EffectiveSamples != 7 {
		t.Fatalf("effective = %d, want 7", rep.EffectiveSamples)
	}
	if rep.ScopeChanges != 1 {
		t.Fatalf("scope changes = %d, want 1", rep.ScopeChanges)
	}
	if len(rep.Scopes) != 2 || rep.Scopes[0] != 7 || rep.Scopes[1] != 8 {
		t.Fatalf("scopes = %v, want [7 8]", rep.Scopes)
	}
	if rep.Status != NativeStatusObservedComparable {
		t.Fatalf("status = %q (unknowns=%v)", rep.Status, rep.Unknowns)
	}
	if len(rep.Sockets) != 2 {
		t.Fatalf("sockets = %d, want 2 (%+v)", len(rep.Sockets), rep.Sockets)
	}
	var total uint64
	for _, sum := range rep.Sockets {
		total += sum.KnownDeltaTotals.RawSucceeded
	}
	if total != 15 {
		t.Fatalf("known raw delta total = %d, want 15 (no cross-generation mixing)", total)
	}
	for reason, want := range map[NativeDeltaReason]int{
		NativeDeltaCounterRegression:     1,
		NativeDeltaGenerationChanged:     1,
		NativeDeltaScopeChanged:          1,
		NativeDeltaSocketIdentityChanged: 1,
		NativeDeltaComparable:            2,
	} {
		if got := deltaReasonCount(rep, reason); got != want {
			t.Fatalf("delta reason %s = %d, want %d", reason, got, want)
		}
	}
	for _, sum := range rep.Sockets {
		for _, delta := range sum.Deltas {
			if !delta.Known {
				if delta.Counters.RawSucceeded != 0 || delta.Counters.Type2Returned != 0 {
					t.Fatalf("non-comparable delta carries counters: %+v", delta)
				}
			}
		}
	}
}

func TestNativeReportIncompleteLowerBound(t *testing.T) {
	first := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	second := testSock{slot: 0, id: "1", gen: 1, rawOK: 15, control: 15, type2: 15, decompressed: 15}
	incomplete := sampleEvent(2, 1100, 9, second.wire())
	incomplete["incomplete"] = true
	incomplete["reportedIncomplete"] = true

	rep := nativeReportFromOutput(wireLines(sampleEvent(1, 1000, 9, first.wire()), incomplete), testTarget())
	if !rep.LowerBoundOnly {
		t.Fatalf("report must be marked lower-bound only")
	}
	if len(rep.Sockets) != 1 || rep.Sockets[0].KnownDeltaTotals.RawSucceeded != 5 {
		t.Fatalf("positive lower-bound delta missing: %+v", rep.Sockets)
	}
	if !rep.Sockets[0].LowerBound || !rep.Sockets[0].Deltas[0].LowerBound {
		t.Fatalf("delta must be marked lower-bound: %+v", rep.Sockets[0])
	}
	if rep.WinsockReceiveCalls != NativeVerificationObservedReceiveCallCounters {
		t.Fatalf("winsock verification = %q", rep.WinsockReceiveCalls)
	}
}

func TestNativeReportZeroDeltaAndWouldBlock(t *testing.T) {
	first := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 5, decompressed: 5}
	second := testSock{slot: 0, id: "1", gen: 1, rawOK: 10, control: 10, type2: 5, decompressed: 5}
	rep := nativeReportFromOutput(wireLines(
		sampleEvent(1, 1000, 9, first.wire()),
		sampleEvent(2, 1100, 9, second.wire()),
	), testTarget())

	if rep.Status != NativeStatusObservedComparable {
		t.Fatalf("status = %q", rep.Status)
	}
	if len(rep.Sockets) != 1 || rep.Sockets[0].KnownDeltaTotals.RawSucceeded != 0 {
		t.Fatalf("zero delta not reported as comparable: %+v", rep.Sockets)
	}
	sum := rep.Sockets[0]
	if sum.Latest.RawLast.WSAError != 10035 || !sum.Latest.RawLast.Known {
		t.Fatalf("raw WSA error not retained: %+v", sum.Latest.RawLast)
	}
	if rep.WinsockReceiveCalls != NativeVerificationObservedReceiveCallCounters {
		t.Fatalf("a zero counter delta is still only a call-counter observation")
	}
	if rep.GameLogicRemotePlayerDelivery != NativeVerificationUnknown || rep.NetworkLoss != NativeVerificationUnknown {
		t.Fatalf("zero delta must not become a game/network conclusion")
	}
	for _, limitation := range []NativeLimitation{
		NativeLimitationZeroDoesNotExcludeTraffic,
		NativeLimitationWouldBlockNotLoss,
		NativeLimitationReceiveCallsNotBytes,
	} {
		if !hasLimitation(rep, limitation) {
			t.Fatalf("missing limitation %q", limitation)
		}
	}
}

func TestNativeReportMaliciousTextAndUnknownFields(t *testing.T) {
	sock := testSock{slot: 0, id: `C:\Users\secret\socket-id`, gen: 1, rawOK: 10, control: 10, type2: 10, decompressed: 10}
	good := sampleEvent(1, 1000, 9, sock.wire())
	good["path"] = `C:\Users\secret\QQT.exe`
	good["account"] = "player@example.com"
	good["ip"] = "203.0.113.9"
	good["note"] = "SECRET-MARKER"
	rawSock := good["sockets"].([]any)[0].(map[string]any)
	rawSock["socketHandle"] = "0xDEADBEEF"
	rawSock["stderr"] = "SECRET-STDERR"
	rawSock["unexpected"] = map[string]any{"path": `C:\Users\secret\more`}

	data := wireLines(
		good,
		"not json at all SECRET-MARKER",
		`{"event":"socket_observation_read","pid":"SECRET-MARKER","sockets":[]}`,
		`{"event":"socket_observation_read","pid":4242,"created":"`+strconv.FormatUint(testCreated, 10)+`","sequence":"1e9"}`,
		map[string]any{
			"event":           "reader_open_failed",
			"status":          "Win32Failure",
			"win32Error":      2,
			"readerOpenStage": "SECRET-STAGE",
		},
	)
	rep := nativeReportFromOutput(data, testTarget())
	if rep.EffectiveSamples != 1 {
		t.Fatalf("effective = %d, want 1", rep.EffectiveSamples)
	}
	if rep.RejectedSamples != 3 {
		t.Fatalf("rejected = %d, want 3 (all=%+v)", rep.RejectedSamples, rep.Rejects)
	}
	encoded, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	for _, marker := range []string{
		"SECRET", "secret", "203.0.113.9", "0xDEADBEEF", "player@example.com",
		"practice-alpha", `QQT.exe`, "socket-id", "socketHandle", "SECRET-STAGE",
	} {
		if bytes.Contains(encoded, []byte(marker)) {
			t.Fatalf("report leaked %q: %s", marker, encoded)
		}
	}
	if len(rep.HelperFailures) != 1 || rep.HelperFailures[0].ReaderOpenStage != NativeReaderOpenStageUnknown {
		t.Fatalf("hostile stage must map to Unknown: %+v", rep.HelperFailures)
	}
	if rep.InstanceTag == "" || strings.Contains(rep.InstanceTag, "practice") {
		t.Fatalf("instance tag = %q", rep.InstanceTag)
	}
}

func TestNativeLimitedBuffer(t *testing.T) {
	buffer := &nativeBoundedBuffer{limit: 32}
	n, err := buffer.Write(bytes.Repeat([]byte("A"), 100))
	if err != nil || n != 100 {
		t.Fatalf("write = %d, %v", n, err)
	}
	if len(buffer.buf) != 32 || !buffer.overflow || buffer.total != 100 {
		t.Fatalf("bounded buffer = len %d overflow %v total %d", len(buffer.buf), buffer.overflow, buffer.total)
	}

	exact := &nativeBoundedBuffer{limit: 8}
	exact.Write([]byte("12345678"))
	if exact.overflow {
		t.Fatalf("exact-limit write must not overflow")
	}
	exact.Write([]byte("9"))
	if !exact.overflow || len(exact.buf) != 8 {
		t.Fatalf("one-byte overflow not detected: %+v", exact)
	}
}

func setNativeReaderHash(t *testing.T, value string) {
	t.Helper()
	old := NativeReaderSHA256
	NativeReaderSHA256 = value
	t.Cleanup(func() { NativeReaderSHA256 = old })
}

func TestNativeCollectRejectsMissingOrInvalidHash(t *testing.T) {
	setNativeReaderHash(t, "")
	rep := CollectNativeReceive(context.Background(), testTarget(), `C:\pkg\`+NativeHelperFileName, time.Second)
	if rep.Status != NativeStatusUnknown || !hasUnknown(rep, NativeUnknownHelperHashNotInjected) {
		t.Fatalf("missing hash: status=%q unknowns=%v", rep.Status, rep.Unknowns)
	}
	if rep.HelperHashVerified {
		t.Fatalf("helper hash must not be verified without injection")
	}

	setNativeReaderHash(t, "zz")
	rep = CollectNativeReceive(context.Background(), testTarget(), `C:\pkg\`+NativeHelperFileName, time.Second)
	if !hasUnknown(rep, NativeUnknownHelperHashInvalid) {
		t.Fatalf("invalid hash: %v", rep.Unknowns)
	}
}

func TestNativeCollectFailsClosedOnHelperMismatch(t *testing.T) {
	dir, err := os.MkdirTemp(".", "native-helper-guard-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatalf("absolute temp dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	content := []byte("not a PE image SECRET")
	helper := filepath.Join(dir, NativeHelperFileName)
	if err := os.WriteFile(helper, content, 0o600); err != nil {
		t.Fatalf("write helper: %v", err)
	}

	setNativeReaderHash(t, strings.Repeat("0", 64))
	rep := CollectNativeReceive(context.Background(), testTarget(), helper, time.Second)
	if rep.HelperHashVerified || !hasUnknown(rep, NativeUnknownHelperHashMismatch) {
		t.Fatalf("mismatch guard: verified=%v unknowns=%v", rep.HelperHashVerified, rep.Unknowns)
	}

	sum := sha256.Sum256(content)
	setNativeReaderHash(t, hex.EncodeToString(sum[:]))
	rep = CollectNativeReceive(context.Background(), testTarget(), helper, time.Second)
	if !rep.HelperHashVerified {
		t.Fatalf("matching hash not accepted: %v", rep.Unknowns)
	}
	if !hasUnknown(rep, NativeUnknownLaunchFailed) {
		t.Fatalf("non-PE helper must fail launch with an enumerated unknown: %v", rep.Unknowns)
	}

	other := filepath.Join(dir, "other.exe")
	if err := os.WriteFile(other, content, 0o600); err != nil {
		t.Fatalf("write other: %v", err)
	}
	rep = CollectNativeReceive(context.Background(), testTarget(), other, time.Second)
	if !hasUnknown(rep, NativeUnknownHelperPathRejected) {
		t.Fatalf("wrong helper name accepted: %v", rep.Unknowns)
	}

	rep = CollectNativeReceive(context.Background(), NativeTarget{PID: 0, Created: testCreated, Image: testTarget().Image}, helper, time.Second)
	if !hasUnknown(rep, NativeUnknownTargetRejected) {
		t.Fatalf("invalid target accepted: %v", rep.Unknowns)
	}

	rep = CollectNativeReceive(context.Background(), testTarget(), helper, 0)
	if !hasUnknown(rep, NativeUnknownDurationRejected) {
		t.Fatalf("zero duration accepted: %v", rep.Unknowns)
	}

	rep = CollectNativeReceive(context.Background(), NativeTarget{PID: testPID, Created: testCreated, Image: `relative\QQT.exe`}, helper, time.Second)
	if !hasUnknown(rep, NativeUnknownTargetRejected) {
		t.Fatalf("relative image accepted: %v", rep.Unknowns)
	}
}

func TestNativePrepareHelperPath(t *testing.T) {
	good := `C:\QQ堂\本地测试包\` + NativeHelperFileName
	if _, ok := nativePrepareHelperPath(good); !ok {
		t.Fatalf("valid helper path rejected")
	}
	for _, bad := range []string{
		``,
		NativeHelperFileName,
		`C:\QQ堂\other.exe`,
		`\\server\share\` + NativeHelperFileName,
		`\\?\C:\QQ堂\` + NativeHelperFileName,
		`C:\QQ堂\` + NativeHelperFileName + `:stream`,
	} {
		if _, ok := nativePrepareHelperPath(bad); ok {
			t.Fatalf("helper path %q accepted", bad)
		}
	}
}

// TestNativeCollectStartsVerifiedHelper is an integration check that the
// deny-write/delete file handle does not prevent CreateProcess from starting
// the actual compiled helper. The helper is pointed at a non-existent PID, so
// it emits only its enumerated process_pin_failed error and exits; no game is
// touched. If the helper has not been built next to the module, the test skips.
func TestNativeCollectStartsVerifiedHelper(t *testing.T) {
	helper, err := filepath.Abs(filepath.Join("..", NativeHelperFileName))
	if err != nil {
		t.Fatalf("absolute helper path: %v", err)
	}
	if _, err := os.Stat(helper); err != nil {
		t.Skipf("compiled helper not present: %v", err)
	}
	content, err := os.ReadFile(helper)
	if err != nil {
		t.Fatalf("read helper: %v", err)
	}
	sum := sha256.Sum256(content)
	setNativeReaderHash(t, hex.EncodeToString(sum[:]))

	target := NativeTarget{
		PID:      0xFFFFFFFF,
		Created:  1,
		Image:    `C:\QQT\QQT.exe`,
		Instance: "integration",
	}
	rep := CollectNativeReceive(context.Background(), target, helper, 700*time.Millisecond)
	if !rep.HelperHashVerified {
		t.Fatalf("helper hash not verified: %v", rep.Unknowns)
	}
	if hasUnknown(rep, NativeUnknownLaunchFailed) {
		t.Fatalf("verified helper could not be started while the deny-write handle was held: %v", rep.Unknowns)
	}
	if !rep.HelperExitKnown || rep.HelperExitCode == 0 {
		t.Fatalf("expected a non-zero helper exit for a missing target, got known=%v code=%d", rep.HelperExitKnown, rep.HelperExitCode)
	}
	if !hasUnknown(rep, NativeUnknownHelperErrorEvent) {
		t.Fatalf("missing-target helper error was not classified: %v", rep.Unknowns)
	}
	if rep.EffectiveSamples != 0 || rep.Status != NativeStatusUnknown {
		t.Fatalf("missing target must yield no samples, got status=%q samples=%d", rep.Status, rep.EffectiveSamples)
	}
}
