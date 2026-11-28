//go:build windows

// Package netdiag consumes the read-only QQT socket observation helper.
//
// This file is self-contained: every public type used by NativeReceiveReport is
// declared here so it can be merged into an existing netdiag package without
// name collisions. The helper (qqt-socket-observation-read.exe) is an ordinary
// read-only consumer of a shared-memory snapshot. This package never reads game
// memory, never hooks the game, never captures payloads, and never parses raw
// JSON into the report.
package netdiag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// NativeHelperFileName is the only executable this package is willing to run.
const NativeHelperFileName = "qqt-socket-observation-read.exe"

// NativeReaderSHA256 must be injected when the host Go executable is built:
//
//	go build -ldflags "-X qqtang/netdiag.NativeReaderSHA256=<sha256-of-helper>"
//
// The value is the lowercase or uppercase hex SHA-256 of the exact helper that
// ships in the package. CollectNativeReceive refuses to start the helper when it
// is empty, malformed, or does not match the file. The helper file is opened
// with CreateFile(FILE_SHARE_READ only) and held for the whole run so Windows
// denies concurrent writes and deletes while the hash is being used.
var NativeReaderSHA256 string

const (
	nativeMaxStdoutBytes    = 2 << 20 // 2 MiB
	nativeMaxStderrBytes    = 8 << 10 // 8 KiB
	nativeMaxHelperBytes    = 64 << 20
	nativeMaxLineBytes      = 256 << 10
	nativeMaxStreamLines    = 8192
	nativeMaxSamplesKept    = 16
	nativeMaxHelperFailures = 8
	nativeMaxDeltasKept     = 16
	nativeMaxScopesKept     = 8
	nativeMaxSampleAgeMs    = 5000
	nativePollMs            = 500
	nativeMaxAgeMs          = 5000
	nativeWaitMs            = 10
	nativeHelperTimeout     = 25 * time.Second
	nativeMinDuration       = 500 * time.Millisecond
	nativeMaxDuration       = 120 * time.Second
	nativeCreateNoWindow    = 0x08000000
	nativeSeqScanFlag       = 0x08000000
	nativeExpectedSockets   = 16
	nativeAPICount          = 4
)

// NativeTarget is the already-observed game process. Image must be the absolute
// executable path that the caller verified. Instance is an operator label that
// is hashed into an anonymous report tag and never stored verbatim.
type NativeTarget struct {
	PID      uint32
	Created  uint64
	Image    string
	Instance string
}

// NativeReceiveStatus describes what this invocation could prove.
type NativeReceiveStatus string

const (
	// NativeStatusUnknown means no fresh sample was accepted, or the helper
	// could not be verified/started, or the output was not trustworthy.
	NativeStatusUnknown NativeReceiveStatus = "Unknown"
	// NativeStatusSingleFreshSample means counters were observed once. There is
	// no comparable delta, so this run does not prove any new receive calls.
	NativeStatusSingleFreshSample NativeReceiveStatus = "SingleFreshSample"
	// NativeStatusNoComparableSamples means two or more fresh samples were seen
	// but no socket stayed within one scope and generation, or counters
	// regressed/reset, so no delta may be reported.
	NativeStatusNoComparableSamples NativeReceiveStatus = "NoComparableSamples"
	// NativeStatusObservedComparable means at least one known delta was computed
	// from two fresh samples of the same scope and socket generation.
	NativeStatusObservedComparable NativeReceiveStatus = "ObservedComparable"
)

// NativeVerification is deliberately coarse. "Observed" only ever refers to
// counters that moved between two verifiable samples, never to payloads or game
// logic.
type NativeVerification string

const (
	NativeVerificationUnknown NativeVerification = "Unknown"
	// NativeVerificationObservedReceiveCallCounters covers Winsock receive-call
	// counters (rawSucceeded/rawFailed and API entered/succeeded/failed).
	// rawSucceeded/API succeeded counts may include calls that returned 0
	// (TCP EOF or zero-length UDP), so this is not a byte count and does not
	// prove that an application payload arrived.
	NativeVerificationObservedReceiveCallCounters NativeVerification = "ObservedReceiveCallCounters"
	// NativeVerificationObservedType2Returned covers the separate Type2-return
	// counter. It is a distinct layer and still is not game-logic delivery.
	NativeVerificationObservedType2Returned NativeVerification = "ObservedType2ReturnedCounters"
)

// NativeUnknown is an enumerated reason why evidence is missing or untrusted.
// Raw errors, strings, JSON, stderr and paths are never placed in the report.
type NativeUnknown string

const (
	NativeUnknownHelperHashNotInjected NativeUnknown = "HelperHashNotInjected"
	NativeUnknownHelperHashInvalid     NativeUnknown = "HelperHashInvalid"
	NativeUnknownHelperPathRejected    NativeUnknown = "HelperPathRejected"
	NativeUnknownHelperOpenFailed      NativeUnknown = "HelperOpenFailed"
	NativeUnknownHelperHashMismatch    NativeUnknown = "HelperHashMismatch"
	NativeUnknownHelperTooLarge        NativeUnknown = "HelperTooLarge"
	NativeUnknownTargetRejected        NativeUnknown = "TargetRejected"
	NativeUnknownDurationRejected      NativeUnknown = "DurationRejected"
	NativeUnknownLaunchFailed          NativeUnknown = "LaunchFailed"
	NativeUnknownOutputTooLarge        NativeUnknown = "StdoutLimitExceeded"
	NativeUnknownOutputTruncated       NativeUnknown = "OutputLineLimitExceeded"
	NativeUnknownStderrTooLarge        NativeUnknown = "StderrLimitExceeded"
	NativeUnknownHelperErrorEvent      NativeUnknown = "HelperReportedError"
	NativeUnknownHelperExitCode        NativeUnknown = "HelperExitCode"
	NativeUnknownHelperRejected        NativeUnknown = "HelperRejectedObservation"
	NativeUnknownProducerStopped       NativeUnknown = "ProducerStopped"
	NativeUnknownContextDone           NativeUnknown = "ContextDone"
	NativeUnknownNoFreshSample         NativeUnknown = "NoFreshSample"
	NativeUnknownNoComparableSamples   NativeUnknown = "NoComparableSameScopeGenerationSamples"
)

// NativeReject is an enumerated reason why one observation line was not counted.
type NativeReject string

const (
	NativeRejectMalformed            NativeReject = "Malformed"
	NativeRejectChannelMismatch      NativeReject = "ChannelMismatch"
	NativeRejectTargetMismatch       NativeReject = "TargetPIDOrCreatedMismatch"
	NativeRejectTransportInvalid     NativeReject = "TransportSnapshotInvalid"
	NativeRejectSchema               NativeReject = "PayloadSchema"
	NativeRejectStale                NativeReject = "Stale"
	NativeRejectFreshnessUnknown     NativeReject = "FreshnessUnknown"
	NativeRejectProcessNotAlive      NativeReject = "ProcessNotAlive"
	NativeRejectProcessStateUnknown  NativeReject = "ProcessStateUnknown"
	NativeRejectProducerClosed       NativeReject = "ProducerClosed"
	NativeRejectStoppedUnknown       NativeReject = "StoppedUnknown"
	NativeRejectDisabled             NativeReject = "ObservationDisabled"
	NativeRejectCountersNotPresented NativeReject = "CountersNotPresented"
	NativeRejectCounterPayload       NativeReject = "CounterPayloadInvalid"
	NativeRejectDuplicate            NativeReject = "DuplicateSequence"
	NativeRejectSequenceConflict     NativeReject = "SequenceConflict"
	NativeRejectSequenceRegression   NativeReject = "SequenceOrTickRegression"
	NativeRejectNotNewSourceSample   NativeReject = "NotNewSourceSample"
	NativeRejectSocketLimits         NativeReject = "SocketCountOutOfRange"
	NativeRejectLineLimit            NativeReject = "LineLimit"
)

// NativeDeltaReason explains each per-socket comparison.
type NativeDeltaReason string

const (
	NativeDeltaComparable            NativeDeltaReason = "Comparable"
	NativeDeltaScopeChanged          NativeDeltaReason = "ScopeChanged"
	NativeDeltaGenerationChanged     NativeDeltaReason = "SocketGenerationChanged"
	NativeDeltaSocketIdentityChanged NativeDeltaReason = "SocketIdentityChanged"
	NativeDeltaCounterRegression     NativeDeltaReason = "CounterRegression"
)

// NativeLimitation is a fixed statement of what the report cannot prove. These
// are code constants, not free text from the helper or the operator.
type NativeLimitation string

const (
	NativeLimitationReceiveCallsNotBytes      NativeLimitation = "ReceiveCallCountersNotBytes_SucceededMayIncludeZeroReturn"
	NativeLimitationType2SeparateLayer        NativeLimitation = "Type2ReturnedIsAnIndependentLayer_NotGameLogic"
	NativeLimitationZeroDoesNotExcludeTraffic NativeLimitation = "ZeroOrUnchangedCountersDoNotProvePeerDidNotSendOrNoPacketLoss"
	NativeLimitationWouldBlockNotLoss         NativeLimitation = "WSAEWOULDBLOCK10035IsNonBlockingNoData_NotPacketLoss"
	NativeLimitationIncompleteLowerBound      NativeLimitation = "IncompleteOverflowCountersMakePositiveDeltasLowerBoundsOnly"
	NativeLimitationCumulativeScope           NativeLimitation = "CountersCumulativePerProducerScopeAndSocketGeneration"
	NativeLimitationNoPayloadOrIdentity       NativeLimitation = "NoPayloadIPAccountOrSocketHandleCollected"
	NativeLimitationAnonymousIDs              NativeLimitation = "SocketAndInstanceTagsAreAnonymous"
	NativeLimitationExplicitTargetOnly        NativeLimitation = "OnlyTheExplicitPIDCreationAndImageTargetIsObserved"
	NativeLimitationNoRawReaderText           NativeLimitation = "RawReaderJSONStderrAndPathsAreNotRetained"
	NativeLimitationDurationClamped           NativeLimitation = "RequestedDurationWasClampedToHelperBounds"
)

// NativeHelperStatus is the whitelisted transport status emitted by the reader.
type NativeHelperStatus string

const (
	NativeHelperStatusOk                NativeHelperStatus = "Ok"
	NativeHelperStatusDisabled          NativeHelperStatus = "Disabled"
	NativeHelperStatusClosed            NativeHelperStatus = "Closed"
	NativeHelperStatusInvalidArgument   NativeHelperStatus = "InvalidArgument"
	NativeHelperStatusWin32Failure      NativeHelperStatus = "Win32Failure"
	NativeHelperStatusNameOccupied      NativeHelperStatus = "NameOccupied"
	NativeHelperStatusIdentityMismatch  NativeHelperStatus = "IdentityMismatch"
	NativeHelperStatusImageMismatch     NativeHelperStatus = "ImageMismatch"
	NativeHelperStatusBusy              NativeHelperStatus = "Busy"
	NativeHelperStatusAbandoned         NativeHelperStatus = "Abandoned"
	NativeHelperStatusBadSchema         NativeHelperStatus = "BadSchema"
	NativeHelperStatusBadLength         NativeHelperStatus = "BadLength"
	NativeHelperStatusNotReady          NativeHelperStatus = "NotReady"
	NativeHelperStatusBadTimestamp      NativeHelperStatus = "BadTimestamp"
	NativeHelperStatusProducerExited    NativeHelperStatus = "ProducerExited"
	NativeHelperStatusStopped           NativeHelperStatus = "Stopped"
	NativeHelperStatusStale             NativeHelperStatus = "Stale"
	NativeHelperStatusSequenceExhausted NativeHelperStatus = "SequenceExhausted"
	NativeHelperStatusUnrecognized      NativeHelperStatus = "Unrecognized"
)

// NativeHelperEvent is the whitelisted set of helper error events. The raw
// event string is never copied into the report.
type NativeHelperEvent string

const (
	NativeHelperEventArgumentsRejected NativeHelperEvent = "arguments_rejected"
	NativeHelperEventProcessPinFailed  NativeHelperEvent = "process_pin_failed"
	NativeHelperEventIdentityFailed    NativeHelperEvent = "identity_failed"
	NativeHelperEventIdentityRejected  NativeHelperEvent = "identity_rejected"
	NativeHelperEventImageFailed       NativeHelperEvent = "image_failed"
	NativeHelperEventImageRejected     NativeHelperEvent = "image_rejected"
	NativeHelperEventReaderOpenFailed  NativeHelperEvent = "reader_open_failed"
	NativeHelperEventLegacyOpenFailed  NativeHelperEvent = "reader_legacy_open_failed"
	NativeHelperEventProcessWaitFailed NativeHelperEvent = "process_wait_failed"
)

// NativeReaderOpenStage mirrors the reader's OpenStageName whitelist. Unknown
// input (including absent/null or a hostile string) maps to Unknown.
type NativeReaderOpenStage string

const (
	NativeReaderOpenStageUnknown              NativeReaderOpenStage = "Unknown"
	NativeReaderOpenStageNotAttempted         NativeReaderOpenStage = "NotAttempted"
	NativeReaderOpenStageArguments            NativeReaderOpenStage = "Arguments"
	NativeReaderOpenStageOpenProcess          NativeReaderOpenStage = "OpenProcess"
	NativeReaderOpenStageProcessIdentity      NativeReaderOpenStage = "ProcessIdentity"
	NativeReaderOpenStageMatchCreation        NativeReaderOpenStage = "MatchCreation"
	NativeReaderOpenStageQueryProcessImage    NativeReaderOpenStage = "QueryProcessImage"
	NativeReaderOpenStageMatchProcessImage    NativeReaderOpenStage = "MatchProcessImage"
	NativeReaderOpenStageOpenPublicationMutex NativeReaderOpenStage = "OpenPublicationMutex"
	NativeReaderOpenStageOpenCloseEvent       NativeReaderOpenStage = "OpenCloseEvent"
	NativeReaderOpenStageOpenReadOnlyMapping  NativeReaderOpenStage = "OpenReadOnlyMapping"
	NativeReaderOpenStageMapReadOnlyView      NativeReaderOpenStage = "MapReadOnlyView"
	NativeReaderOpenStageReady                NativeReaderOpenStage = "Ready"
)

// NativeHelperFailure is one distinct helper error shape. Win32Error is the
// numeric win32Error field from the reader (for example 2 = ERROR_FILE_NOT_FOUND,
// 5 = ERROR_ACCESS_DENIED); it is present only when the helper emitted a value.
// Only enums and numbers are retained, never raw strings.
type NativeHelperFailure struct {
	Event           NativeHelperEvent
	Status          NativeHelperStatus
	ReaderOpenStage NativeReaderOpenStage
	Win32Error      uint32
	Win32ErrorKnown bool
	Count           int
}

// NativeRawLastReceive mirrors the reader's rawLast* fields for one socket.
// The reader publishes no rawLastWin32 field. WSAError is the reader's
// rawLastError value; it is meaningful only when Known is true (rawLastSerial
// was non-zero). A value of 10035 (WSAEWOULDBLOCK) means a non-blocking receive
// found no data at that moment, not packet loss.
type NativeRawLastReceive struct {
	Known    bool
	Serial   uint64
	Result   int32
	WSAError int32
}

// NativeSocketCounters are the whitelisted per-socket cumulative counters.
// They are cumulative within the producer scope and socket generation.
type NativeSocketCounters struct {
	RawSucceeded    uint64
	RawFailed       uint64
	APIEntered      [nativeAPICount]uint64 // RecvFrom, Recv, MfcRecvFrom, MfcRecv
	APISucceeded    [nativeAPICount]uint64
	APIFailed       [nativeAPICount]uint64
	Type2Returned   uint64
	Rejected        uint64
	Decompressed    uint64
	ControlConsumed uint64
	FailedClose     uint64
	ControlSeen     [4]uint64 // QUR, QRV, QRC, QDP
	RawLast         NativeRawLastReceive
}

// NativeCounterDelta is the subtraction of two comparable fresh samples.
type NativeCounterDelta struct {
	RawSucceeded    uint64
	RawFailed       uint64
	APIEntered      [nativeAPICount]uint64
	APISucceeded    [nativeAPICount]uint64
	APIFailed       [nativeAPICount]uint64
	Type2Returned   uint64
	Rejected        uint64
	Decompressed    uint64
	ControlConsumed uint64
	FailedClose     uint64
	ControlSeen     [4]uint64
}

// NativeSampleSummary is a bounded, non-payload description of one accepted
// fresh observation.
type NativeSampleSummary struct {
	Sequence         uint64
	SourceSampleTick uint64
	PublishedTick    uint64
	ObserverTickMs   uint64
	Scope            uint64
	SourceAgeMs      uint64
	PublicationAgeMs uint64
	Incomplete       bool
}

// NativeSocketDelta is one comparison. When Known is false the counters are
// zero and must not be interpreted as "no traffic".
type NativeSocketDelta struct {
	// From* values are recorded so a non-comparable delta cannot silently look
	// like a same-generation comparison.
	FromSequence       uint64
	FromGeneration     uint64
	FromScope          uint64
	ToSequence         uint64
	FromSourceTick     uint64
	ToSourceTick       uint64
	FromObserverTickMs uint64
	ToObserverTickMs   uint64
	ObserverSpanMs     uint64
	ElapsedMs          uint64
	Scope              uint64
	Generation         uint64
	Known              bool
	LowerBound         bool
	Reason             NativeDeltaReason
	Counters           NativeCounterDelta
}

// NativeSocketSummary is the anonymous per-socket view.
type NativeSocketSummary struct {
	SocketTag           string // sNN-gG: slot and socket generation, never a handle
	Generation          uint64
	LocalPort           int // -1 when unknown
	PeerPort            int // -1 when unknown
	SocketType          int32
	SocketTypeKnown     bool
	Active              bool
	FreshObservations   int
	Latest              NativeSocketCounters
	ComparableDeltas    int
	KnownDeltaTotals    NativeCounterDelta
	DeltaFromSequence   uint64
	DeltaToSequence     uint64
	DeltaFromSourceTick uint64
	DeltaToSourceTick   uint64
	DeltaFromObserverMs uint64
	DeltaToObserverMs   uint64
	DeltaSpanMs         uint64
	LowerBound          bool
	Deltas              []NativeSocketDelta // bounded detail, first deltas in the window
	DeltasOmitted       int
}

// NativeRejectCount and NativeStatusCount are sorted summaries.
type NativeRejectCount struct {
	Reason NativeReject
	Count  int
}

type NativeStatusCount struct {
	Status NativeHelperStatus
	Count  int
}

// NativeReceiveReport is the only value returned by CollectNativeReceive. It
// contains counters, ports, anonymous tags, enumerated reasons and times only.
// It never contains raw reader text, stderr, payloads, IPs, accounts, socket
// handles or paths.
type NativeReceiveReport struct {
	Status        NativeReceiveStatus
	InstanceTag   string
	TargetPID     uint32
	TargetCreated uint64

	HelperHashVerified bool
	HelperExitCode     int
	HelperExitKnown    bool

	Observations          int
	EffectiveSamples      int
	DuplicateSamples      int
	RejectedSamples       int
	Rejects               []NativeRejectCount
	Unknowns              []NativeUnknown
	HelperStatuses        []NativeStatusCount
	HelperFailures        []NativeHelperFailure
	HelperFailuresOmitted int

	FirstSequence       uint64
	LastSequence        uint64
	FirstObserverTickMs uint64
	LastObserverTickMs  uint64
	ObserverSpanMs      uint64
	ObservedSpanMs      uint64 // producer sample-tick span
	Scopes              []uint64
	ScopeChanges        int
	LowerBoundOnly      bool
	Samples             []NativeSampleSummary

	// WinsockReceiveCalls covers receive-call counters only. It is not a byte
	// count and does not prove payload delivery. Type2ReturnedCalls is another
	// independent counter layer. GameLogicRemotePlayerDelivery is always
	// Unknown for this reader.
	WinsockReceiveCalls           NativeVerification
	Type2ReturnedCalls            NativeVerification
	GameLogicRemotePlayerDelivery NativeVerification
	PeerTransmission              NativeVerification
	NetworkLoss                   NativeVerification

	Sockets     []NativeSocketSummary
	Limitations []NativeLimitation
}

// CollectNativeReceive runs the fixed read-only helper for target and returns a
// bounded report. It never returns a raw error; every failure is an enumerated
// NativeUnknown. It never launches a shell.
func CollectNativeReceive(ctx context.Context, target NativeTarget, helperPath string, duration time.Duration) NativeReceiveReport {
	rep := nativeBaseReport(target)

	if target.PID == 0 || target.Created == 0 || !nativeAbsoluteImage(target.Image) {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownTargetRejected)
		return nativeFinalizeReport(rep)
	}
	if duration <= 0 {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownDurationRejected)
		return nativeFinalizeReport(rep)
	}
	if duration > nativeMaxDuration {
		duration = nativeMaxDuration
		rep.Limitations = append(rep.Limitations, NativeLimitationDurationClamped)
	}
	if duration < nativeMinDuration {
		duration = nativeMinDuration
		rep.Limitations = append(rep.Limitations, NativeLimitationDurationClamped)
	}

	expected, ok := nativeExpectedReaderHash()
	if !ok {
		if strings.TrimSpace(NativeReaderSHA256) == "" {
			rep.Unknowns = append(rep.Unknowns, NativeUnknownHelperHashNotInjected)
		} else {
			rep.Unknowns = append(rep.Unknowns, NativeUnknownHelperHashInvalid)
		}
		return nativeFinalizeReport(rep)
	}

	clean, ok := nativePrepareHelperPath(helperPath)
	if !ok {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownHelperPathRejected)
		return nativeFinalizeReport(rep)
	}
	helper, unknown := nativeOpenHelper(clean)
	if unknown != "" {
		rep.Unknowns = append(rep.Unknowns, unknown)
		return nativeFinalizeReport(rep)
	}
	defer helper.Close() // Deny-write/delete share mode lasts until this point.

	sum, unknown := nativeHashOpenHelper(helper)
	if unknown != "" {
		rep.Unknowns = append(rep.Unknowns, unknown)
		return nativeFinalizeReport(rep)
	}
	if !bytes.Equal(sum, expected) {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownHelperHashMismatch)
		return nativeFinalizeReport(rep)
	}
	rep.HelperHashVerified = true

	run := nativeRunReader(ctx, clean, target, duration)
	rep.HelperExitCode = run.exitCode
	rep.HelperExitKnown = run.exitKnown
	rep.Unknowns = append(rep.Unknowns, run.unknowns...)
	if run.fatal != "" {
		rep.Unknowns = append(rep.Unknowns, run.fatal)
		return nativeFinalizeReport(rep)
	}

	parsed := nativeParseReceiveStream(run.stdout, target)
	parsed.finish(&rep)
	if parsed.res.lineLimitHit {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownOutputTruncated)
	}
	rep.Unknowns = append(rep.Unknowns, nativeClassifyExit(run, rep.EffectiveSamples)...)
	return nativeFinalizeReport(rep)
}

func nativeClassifyExit(run nativeRunResult, effective int) []NativeUnknown {
	if !run.exitKnown {
		return nil
	}
	switch run.exitCode {
	case 0:
		return nil
	case 3:
		return []NativeUnknown{NativeUnknownNoFreshSample}
	case 4:
		return []NativeUnknown{NativeUnknownHelperRejected}
	case 5:
		return []NativeUnknown{NativeUnknownProducerStopped}
	default:
		return []NativeUnknown{NativeUnknownHelperExitCode}
	}
}

func nativeAbsoluteImage(image string) bool {
	if image == "" || strings.ContainsRune(image, 0) || !filepath.IsAbs(image) {
		return false
	}
	if strings.HasPrefix(image, `\\`) {
		return false
	}
	vol := filepath.VolumeName(image)
	return len(vol) == 2 && vol[1] == ':'
}

func nativeBaseReport(target NativeTarget) NativeReceiveReport {
	return NativeReceiveReport{
		Status:                        NativeStatusUnknown,
		InstanceTag:                   nativeInstanceTag(target),
		TargetPID:                     target.PID,
		TargetCreated:                 target.Created,
		WinsockReceiveCalls:           NativeVerificationUnknown,
		Type2ReturnedCalls:            NativeVerificationUnknown,
		GameLogicRemotePlayerDelivery: NativeVerificationUnknown,
		PeerTransmission:              NativeVerificationUnknown,
		NetworkLoss:                   NativeVerificationUnknown,
		Limitations:                   nativeBaseLimitations(),
	}
}

func nativeBaseLimitations() []NativeLimitation {
	return []NativeLimitation{
		NativeLimitationReceiveCallsNotBytes,
		NativeLimitationType2SeparateLayer,
		NativeLimitationZeroDoesNotExcludeTraffic,
		NativeLimitationWouldBlockNotLoss,
		NativeLimitationIncompleteLowerBound,
		NativeLimitationCumulativeScope,
		NativeLimitationNoPayloadOrIdentity,
		NativeLimitationAnonymousIDs,
		NativeLimitationExplicitTargetOnly,
		NativeLimitationNoRawReaderText,
	}
}

func nativeInstanceTag(target NativeTarget) string {
	h := sha256.New()
	io.WriteString(h, "qqt-netdiag-instance\x00")
	io.WriteString(h, target.Instance)
	var buf [8]byte
	binary.LittleEndian.PutUint32(buf[:4], target.PID)
	h.Write(buf[:4])
	binary.LittleEndian.PutUint64(buf[:], target.Created)
	h.Write(buf[:])
	sum := h.Sum(nil)
	return "inst-" + hex.EncodeToString(sum[:6])
}

func nativeOptionTag(slot uint32, generation uint64) string {
	return fmt.Sprintf("s%02d-g%d", slot, generation)
}

func nativeSlotKey(slot uint32) string {
	return fmt.Sprintf("s%02d", slot)
}

func nativeExpectedReaderHash() ([]byte, bool) {
	raw := strings.TrimSpace(NativeReaderSHA256)
	if len(raw) != 2*sha256.Size {
		return nil, false
	}
	sum, err := hex.DecodeString(raw)
	if err != nil || len(sum) != sha256.Size {
		return nil, false
	}
	return sum, true
}

// nativePrepareHelperPath accepts only an absolute local drive path whose base
// name is exactly NativeHelperFileName. UNC, device, extended-length and
// alternate-data-stream spellings are rejected.
func nativePrepareHelperPath(path string) (string, bool) {
	path = strings.TrimSpace(path)
	if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return "", false
	}
	if strings.HasPrefix(path, `\\`) {
		return "", false
	}
	clean := filepath.Clean(path)
	vol := filepath.VolumeName(clean)
	if len(vol) != 2 || vol[1] != ':' || strings.Count(clean, ":") != 1 {
		return "", false
	}
	if !strings.EqualFold(filepath.Base(clean), NativeHelperFileName) {
		return "", false
	}
	return clean, true
}

func nativeOpenHelper(path string) (*os.File, NativeUnknown) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, NativeUnknownHelperPathRejected
	}
	// FILE_SHARE_READ only: other opens of this file cannot write or delete it
	// until helper.Close(), which keeps the verified bytes bound to this run.
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL|nativeSeqScanFlag, 0)
	if err != nil {
		return nil, NativeUnknownHelperOpenFailed
	}
	f := os.NewFile(uintptr(h), NativeHelperFileName)
	if f == nil {
		syscall.CloseHandle(h)
		return nil, NativeUnknownHelperOpenFailed
	}
	return f, ""
}

func nativeHashOpenHelper(f *os.File) ([]byte, NativeUnknown) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, NativeUnknownHelperOpenFailed
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, nativeMaxHelperBytes+1))
	if err != nil {
		return nil, NativeUnknownHelperOpenFailed
	}
	if n > nativeMaxHelperBytes {
		return nil, NativeUnknownHelperTooLarge
	}
	return h.Sum(nil), ""
}

type nativeBoundedBuffer struct {
	buf      []byte
	limit    int
	total    int64
	overflow bool
}

func (b *nativeBoundedBuffer) Write(p []byte) (int, error) {
	b.total += int64(len(p))
	if len(b.buf) < b.limit {
		remain := b.limit - len(b.buf)
		if remain > len(p) {
			remain = len(p)
		}
		b.buf = append(b.buf, p[:remain]...)
	}
	if b.total > int64(b.limit) {
		b.overflow = true
	}
	return len(p), nil
}

type nativeRunResult struct {
	stdout    []byte
	exitCode  int
	exitKnown bool
	fatal     NativeUnknown
	unknowns  []NativeUnknown
}

func nativeRunReader(parent context.Context, helperPath string, target NativeTarget, duration time.Duration) nativeRunResult {
	if parent == nil {
		parent = context.Background()
	}
	runCtx, cancel := context.WithTimeout(parent, duration+nativeHelperTimeout)
	defer cancel()

	args := []string{
		"--pid", strconv.FormatUint(uint64(target.PID), 10),
		"--created", strconv.FormatUint(target.Created, 10),
		"--image", target.Image,
		"--channel", "receive",
		"--duration-ms", strconv.FormatInt(duration.Milliseconds(), 10),
		"--poll-ms", strconv.Itoa(nativePollMs),
		"--max-age-ms", strconv.Itoa(nativeMaxAgeMs),
		"--wait-ms", strconv.Itoa(nativeWaitMs),
	}
	// exec.Command is used directly (never a shell). The helper is a fixed,
	// hash-verified executable in the package.
	cmd := exec.CommandContext(runCtx, helperPath, args...)
	cmd.Dir = filepath.Dir(helperPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: nativeCreateNoWindow,
	}
	cmd.WaitDelay = 5 * time.Second

	out := &nativeBoundedBuffer{limit: nativeMaxStdoutBytes}
	errOut := &nativeBoundedBuffer{limit: nativeMaxStderrBytes}
	cmd.Stdout = out
	cmd.Stderr = errOut

	if err := cmd.Start(); err != nil {
		res := nativeRunResult{}
		if runCtx.Err() != nil || parent.Err() != nil {
			res.fatal = NativeUnknownContextDone
		} else {
			res.fatal = NativeUnknownLaunchFailed
		}
		return res
	}
	_ = cmd.Wait()

	res := nativeRunResult{stdout: out.buf}
	if cmd.ProcessState != nil {
		res.exitKnown = true
		res.exitCode = cmd.ProcessState.ExitCode()
	}
	if errOut.overflow {
		res.unknowns = append(res.unknowns, NativeUnknownStderrTooLarge)
	}
	if out.overflow {
		res.fatal = NativeUnknownOutputTooLarge
		res.stdout = nil
	}
	if runCtx.Err() == context.DeadlineExceeded && parent.Err() == nil {
		res.fatal = NativeUnknownContextDone
	} else if parent.Err() != nil {
		res.fatal = NativeUnknownContextDone
	}
	return res
}

// ---- Wire decoding: whitelisted fields only -------------------------------

type nativeWireUint64 uint64

func (v *nativeWireUint64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" {
		return errors.New("missing unsigned value")
	}
	if s[0] == '"' {
		var text string
		if err := json.Unmarshal(b, &text); err != nil {
			return err
		}
		s = text
	}
	if s == "" || len(s) > 20 {
		return errors.New("unsigned value out of range")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return errors.New("not an unsigned decimal")
		}
	}
	parsed, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return err
	}
	*v = nativeWireUint64(parsed)
	return nil
}

type nativeWireControl struct {
	QUR *uint64 `json:"QUR"`
	QRV *uint64 `json:"QRV"`
	QRC *uint64 `json:"QRC"`
	QDP *uint64 `json:"QDP"`
}

type nativeWireAPI struct {
	API       string  `json:"api"`
	Entered   *uint64 `json:"entered"`
	Succeeded *uint64 `json:"succeeded"`
	Failed    *uint64 `json:"failed"`
}

type nativeWireSocket struct {
	Slot            *uint32            `json:"slot"`
	Socket          *string            `json:"socket"` // opaque binding key; hashed, never exported
	Generation      *uint64            `json:"generation"`
	Active          *bool              `json:"active"`
	MetadataMask    *uint32            `json:"metadataKnownMask"`
	LocalPort       *uint32            `json:"localPort"`
	PeerPort        *uint32            `json:"peerPort"`
	SocketType      *int32             `json:"socketType"`
	APIs            []nativeWireAPI    `json:"apis"`
	RawSucceeded    *uint64            `json:"rawSucceeded"`
	RawFailed       *uint64            `json:"rawFailed"`
	RawLastSerial   *uint64            `json:"rawLastSerial"`
	RawLastResult   *int32             `json:"rawLastResult"`
	RawLastError    *int32             `json:"rawLastError"`
	ControlSeen     *nativeWireControl `json:"controlSeen"`
	ControlConsumed *uint64            `json:"controlConsumed"`
	Decompressed    *uint64            `json:"decompressed"`
	Rejected        *uint64            `json:"rejected"`
	Type2Returned   *uint64            `json:"type2Returned"`
	FailedClose     *uint64            `json:"failedClose"`
}

type nativeWireEvent struct {
	Event                  string             `json:"event"`
	Channel                string             `json:"channel"`
	PID                    uint32             `json:"pid"`
	Created                *nativeWireUint64  `json:"created"`
	Observation            *uint64            `json:"observation"`
	Status                 string             `json:"status"`
	Win32Error             *uint32            `json:"win32Error"`
	ReaderOpenStage        *string            `json:"readerOpenStage"`
	ObserverTickMs         *uint64            `json:"observerTickMs"`
	ProcessAlive           *bool              `json:"processAlive"`
	Stopped                *bool              `json:"stopped"`
	TransportSnapshotValid bool               `json:"transportSnapshotValid"`
	SourceAgeMs            *uint64            `json:"sourceAgeMs"`
	PublicationAgeMs       *uint64            `json:"publicationAgeMs"`
	SourceFresh            *bool              `json:"sourceFresh"`
	PublicationFresh       *bool              `json:"publicationFresh"`
	Sequence               *nativeWireUint64  `json:"sequence"`
	SourceSampleTick       *nativeWireUint64  `json:"sourceSampleTick"`
	PublishedTick          *nativeWireUint64  `json:"publishedTick"`
	PayloadValidation      string             `json:"payloadValidation"`
	SequenceState          string             `json:"sequenceState"`
	IsNewPublication       *bool              `json:"isNewPublication"`
	IsNewSourceSample      *bool              `json:"isNewSourceSample"`
	CountersPresented      *bool              `json:"countersPresented"`
	Scope                  *uint64            `json:"scope"`
	Enabled                *bool              `json:"enabled"`
	ReportedIncomplete     *bool              `json:"reportedIncomplete"`
	Incomplete             *bool              `json:"incomplete"`
	Overflow               *bool              `json:"overflow"`
	DroppedContention      *uint64            `json:"droppedContention"`
	DroppedFull            *uint64            `json:"droppedFull"`
	StaleTokens            *uint64            `json:"staleTokens"`
	InvalidInputs          *uint64            `json:"invalidInputs"`
	Sockets                []nativeWireSocket `json:"sockets"`
	ExitCode               *int               `json:"exitCode"` // reader_complete only
}

// ---- Parsing --------------------------------------------------------------

type nativeParser struct {
	target NativeTarget
	res    nativeParseResult

	prevSequence uint64
	haveSequence bool
	prevTick     uint64
	haveTick     bool
	prevScope    uint64
	haveScope    bool
	baselines    map[string]nativeBaseline
}

type nativeBaseline struct {
	scope      uint64
	generation uint64
	socketHash string
	counters   NativeSocketCounters
	sequence   uint64
	tick       uint64
	observerMs uint64
}

type nativeParseResult struct {
	observations    int
	effective       int
	duplicates      int
	rejected        int
	rejects         map[NativeReject]int
	unknowns        []NativeUnknown
	statuses        map[NativeHelperStatus]int
	failures        []NativeHelperFailure
	failureIndex    map[nativeHelperFailureKey]int
	failuresOmitted int
	scopes          []uint64
	scopeChanges    int
	lowerBound      bool
	samples         []NativeSampleSummary
	sockets         map[string]*NativeSocketSummary
	order           []string

	haveTicks    bool
	firstTick    uint64
	lastTick     uint64
	firstSeq     uint64
	lastSeq      uint64
	firstObsMs   uint64
	lastObsMs    uint64
	lineLimitHit bool
}

func nativeReportFromOutput(data []byte, target NativeTarget) NativeReceiveReport {
	rep := nativeBaseReport(target)
	parsed := nativeParseReceiveStream(data, target)
	parsed.finish(&rep)
	if parsed.res.lineLimitHit {
		rep.Unknowns = append(rep.Unknowns, NativeUnknownOutputTruncated)
	}
	return nativeFinalizeReport(rep)
}

func nativeParseReceiveStream(data []byte, target NativeTarget) *nativeParser {
	p := &nativeParser{
		target:    target,
		baselines: map[string]nativeBaseline{},
	}
	p.res.rejects = map[NativeReject]int{}
	p.res.statuses = map[NativeHelperStatus]int{}
	p.res.failureIndex = map[nativeHelperFailureKey]int{}
	p.res.sockets = map[string]*NativeSocketSummary{}

	lines := 0
	for len(data) > 0 {
		if lines >= nativeMaxStreamLines {
			p.res.lineLimitHit = true
			break
		}
		lines++
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i], data[i+1:]
		} else {
			line, data = data, nil
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if len(line) > nativeMaxLineBytes {
			p.reject(NativeRejectLineLimit)
			continue
		}
		var ev nativeWireEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			p.reject(NativeRejectMalformed)
			continue
		}
		p.event(&ev)
	}
	return p
}

func (p *nativeParser) event(ev *nativeWireEvent) {
	switch ev.Event {
	case "socket_observation_read":
		p.res.observations++
		p.observation(ev)
	case "reader_attached", "reader_complete":
		// Attachment/complete markers carry no counters.
	default:
		if event, ok := nativeHelperEvent(ev.Event); ok {
			p.res.unknowns = append(p.res.unknowns, NativeUnknownHelperErrorEvent)
			p.res.statuses[nativeHelperStatus(ev.Status)]++
			p.recordHelperFailure(event, ev)
		}
		// Unknown or hostile events are ignored, never retained.
	}
}

type nativeHelperFailureKey struct {
	event      NativeHelperEvent
	status     NativeHelperStatus
	stage      NativeReaderOpenStage
	win32Known bool
	win32      uint32
}

func (p *nativeParser) recordHelperFailure(event NativeHelperEvent, ev *nativeWireEvent) {
	failure := NativeHelperFailure{
		Event:           event,
		Status:          nativeHelperStatus(ev.Status),
		ReaderOpenStage: nativeReaderOpenStage(ev.ReaderOpenStage),
	}
	if ev.Win32Error != nil {
		failure.Win32Error = *ev.Win32Error
		failure.Win32ErrorKnown = true
	}
	key := nativeHelperFailureKey{
		event:      failure.Event,
		status:     failure.Status,
		stage:      failure.ReaderOpenStage,
		win32Known: failure.Win32ErrorKnown,
		win32:      failure.Win32Error,
	}
	if index, found := p.res.failureIndex[key]; found {
		p.res.failures[index].Count++
		return
	}
	if len(p.res.failures) >= nativeMaxHelperFailures {
		p.res.failuresOmitted++
		return
	}
	failure.Count = 1
	p.res.failureIndex[key] = len(p.res.failures)
	p.res.failures = append(p.res.failures, failure)
}

func nativeHelperEvent(value string) (NativeHelperEvent, bool) {
	switch NativeHelperEvent(value) {
	case NativeHelperEventArgumentsRejected, NativeHelperEventProcessPinFailed,
		NativeHelperEventIdentityFailed, NativeHelperEventIdentityRejected,
		NativeHelperEventImageFailed, NativeHelperEventImageRejected,
		NativeHelperEventReaderOpenFailed, NativeHelperEventLegacyOpenFailed,
		NativeHelperEventProcessWaitFailed:
		return NativeHelperEvent(value), true
	default:
		return "", false
	}
}

func nativeReaderOpenStage(value *string) NativeReaderOpenStage {
	if value == nil {
		return NativeReaderOpenStageUnknown
	}
	switch NativeReaderOpenStage(*value) {
	case NativeReaderOpenStageNotAttempted, NativeReaderOpenStageArguments,
		NativeReaderOpenStageOpenProcess, NativeReaderOpenStageProcessIdentity,
		NativeReaderOpenStageMatchCreation, NativeReaderOpenStageQueryProcessImage,
		NativeReaderOpenStageMatchProcessImage, NativeReaderOpenStageOpenPublicationMutex,
		NativeReaderOpenStageOpenCloseEvent, NativeReaderOpenStageOpenReadOnlyMapping,
		NativeReaderOpenStageMapReadOnlyView, NativeReaderOpenStageReady:
		return NativeReaderOpenStage(*value)
	default:
		return NativeReaderOpenStageUnknown
	}
}

func (p *nativeParser) observation(ev *nativeWireEvent) {
	if ev.Channel != "" && ev.Channel != "receive" {
		p.reject(NativeRejectChannelMismatch)
		return
	}
	if ev.PID != p.target.PID || ev.Created == nil || uint64(*ev.Created) != p.target.Created {
		p.reject(NativeRejectTargetMismatch)
		return
	}
	if ev.Sequence == nil || ev.SourceSampleTick == nil || ev.PublishedTick == nil ||
		ev.Scope == nil || *ev.Scope == 0 || ev.ObserverTickMs == nil {
		p.reject(NativeRejectMalformed)
		return
	}
	seq := uint64(*ev.Sequence)
	tick := uint64(*ev.SourceSampleTick)
	published := uint64(*ev.PublishedTick)
	observerMs := *ev.ObserverTickMs
	if published < tick || observerMs == 0 {
		p.reject(NativeRejectMalformed)
		return
	}

	// Duplicates are recognised before usability gates so that a repeated
	// publication is never counted as a new sample and never becomes a delta.
	if p.haveSequence {
		if seq == p.prevSequence {
			if p.haveTick && tick == p.prevTick {
				p.res.duplicates++
			} else {
				p.reject(NativeRejectSequenceConflict)
			}
			return
		}
		if seq < p.prevSequence {
			p.reject(NativeRejectSequenceRegression)
			return
		}
	}
	if p.haveTick {
		if tick == p.prevTick {
			p.reject(NativeRejectNotNewSourceSample)
			return
		}
		if tick < p.prevTick {
			p.reject(NativeRejectSequenceRegression)
			return
		}
	}

	if ev.PayloadValidation != "ValidRSV2" && ev.PayloadValidation != "ValidRSV1" {
		p.reject(NativeRejectSchema)
		return
	}
	if !ev.TransportSnapshotValid {
		p.reject(NativeRejectTransportInvalid)
		return
	}
	if ev.SourceFresh == nil || ev.PublicationFresh == nil ||
		ev.SourceAgeMs == nil || ev.PublicationAgeMs == nil {
		p.reject(NativeRejectFreshnessUnknown)
		return
	}
	if !*ev.SourceFresh || !*ev.PublicationFresh ||
		*ev.SourceAgeMs > nativeMaxSampleAgeMs || *ev.PublicationAgeMs > nativeMaxSampleAgeMs {
		p.reject(NativeRejectStale)
		return
	}
	if ev.ProcessAlive == nil {
		p.reject(NativeRejectProcessStateUnknown)
		return
	}
	if !*ev.ProcessAlive {
		p.reject(NativeRejectProcessNotAlive)
		return
	}
	if ev.Stopped == nil {
		p.reject(NativeRejectStoppedUnknown)
		return
	}
	if *ev.Stopped {
		p.reject(NativeRejectProducerClosed)
		return
	}
	if ev.Enabled == nil || !*ev.Enabled {
		p.reject(NativeRejectDisabled)
		return
	}
	if ev.CountersPresented == nil || !*ev.CountersPresented {
		p.reject(NativeRejectCountersNotPresented)
		return
	}
	if ev.IsNewPublication == nil || !*ev.IsNewPublication ||
		ev.IsNewSourceSample == nil || !*ev.IsNewSourceSample {
		p.reject(NativeRejectNotNewSourceSample)
		return
	}
	if ev.Incomplete == nil || ev.Overflow == nil || ev.ReportedIncomplete == nil ||
		ev.DroppedContention == nil || ev.DroppedFull == nil ||
		ev.StaleTokens == nil || ev.InvalidInputs == nil {
		p.reject(NativeRejectMalformed)
		return
	}
	if len(ev.Sockets) > nativeExpectedSockets {
		p.reject(NativeRejectSocketLimits)
		return
	}

	rows := make([]nativeSocketRow, 0, len(ev.Sockets))
	for i := range ev.Sockets {
		row, ok := nativeNormalizeSocket(&ev.Sockets[i])
		if !ok {
			p.reject(NativeRejectCounterPayload)
			return
		}
		rows = append(rows, row)
	}

	incomplete := *ev.Incomplete || *ev.Overflow ||
		*ev.DroppedContention != 0 || *ev.DroppedFull != 0 ||
		*ev.StaleTokens != 0 || *ev.InvalidInputs != 0
	if incomplete {
		p.res.lowerBound = true
	}

	scope := *ev.Scope
	p.res.effective++
	p.res.samples = appendBoundedSample(p.res.samples, NativeSampleSummary{
		Sequence:         seq,
		SourceSampleTick: tick,
		PublishedTick:    published,
		ObserverTickMs:   observerMs,
		Scope:            scope,
		SourceAgeMs:      *ev.SourceAgeMs,
		PublicationAgeMs: *ev.PublicationAgeMs,
		Incomplete:       incomplete,
	})
	if !p.haveScope {
		p.res.scopes = appendBoundedScope(p.res.scopes, scope)
	} else if scope != p.prevScope {
		p.res.scopeChanges++
		p.res.scopes = appendBoundedScope(p.res.scopes, scope)
	}
	for i := range rows {
		p.applyRow(scope, seq, tick, observerMs, incomplete, rows[i])
	}
	if !p.res.haveTicks {
		p.res.haveTicks = true
		p.res.firstTick = tick
		p.res.firstSeq = seq
		p.res.firstObsMs = observerMs
	}
	p.res.lastTick = tick
	p.res.lastSeq = seq
	p.res.lastObsMs = observerMs

	p.prevSequence, p.haveSequence = seq, true
	p.prevTick, p.haveTick = tick, true
	p.prevScope, p.haveScope = scope, true
}

type nativeSocketRow struct {
	slot            uint32
	hash            string
	generation      uint64
	active          bool
	localPort       int
	peerPort        int
	socketType      int32
	socketTypeKnown bool
	counters        NativeSocketCounters
}

func nativeNormalizeSocket(row *nativeWireSocket) (nativeSocketRow, bool) {
	var out nativeSocketRow
	if row.Slot == nil || *row.Slot >= nativeExpectedSockets {
		return out, false
	}
	if row.Socket == nil || *row.Socket == "" || len(*row.Socket) > 128 ||
		strings.ContainsRune(*row.Socket, 0) {
		return out, false
	}
	if row.Generation == nil || *row.Generation == 0 || row.Active == nil ||
		row.MetadataMask == nil || *row.MetadataMask&^uint32(7) != 0 {
		return out, false
	}
	mask := *row.MetadataMask
	if (mask&1 != 0) != (row.LocalPort != nil) ||
		(mask&2 != 0) != (row.PeerPort != nil) ||
		(mask&4 != 0) != (row.SocketType != nil) {
		return out, false
	}
	if row.LocalPort != nil && *row.LocalPort > 65535 {
		return out, false
	}
	if row.PeerPort != nil && *row.PeerPort > 65535 {
		return out, false
	}
	if len(row.APIs) != nativeAPICount {
		return out, false
	}
	names := [nativeAPICount]string{"RecvFrom", "Recv", "MfcRecvFrom", "MfcRecv"}
	var c NativeSocketCounters
	if !nativeTakeU64(row.RawSucceeded, &c.RawSucceeded) ||
		!nativeTakeU64(row.RawFailed, &c.RawFailed) ||
		!nativeTakeU64(row.Type2Returned, &c.Type2Returned) ||
		!nativeTakeU64(row.Rejected, &c.Rejected) ||
		!nativeTakeU64(row.Decompressed, &c.Decompressed) ||
		!nativeTakeU64(row.ControlConsumed, &c.ControlConsumed) ||
		!nativeTakeU64(row.FailedClose, &c.FailedClose) ||
		!nativeTakeU64(row.RawLastSerial, &c.RawLast.Serial) {
		return out, false
	}
	for i := 0; i < nativeAPICount; i++ {
		api := &row.APIs[i]
		if api.API != names[i] ||
			!nativeTakeU64(api.Entered, &c.APIEntered[i]) ||
			!nativeTakeU64(api.Succeeded, &c.APISucceeded[i]) ||
			!nativeTakeU64(api.Failed, &c.APIFailed[i]) {
			return out, false
		}
	}
	if row.ControlSeen == nil ||
		!nativeTakeU64(row.ControlSeen.QUR, &c.ControlSeen[0]) ||
		!nativeTakeU64(row.ControlSeen.QRV, &c.ControlSeen[1]) ||
		!nativeTakeU64(row.ControlSeen.QRC, &c.ControlSeen[2]) ||
		!nativeTakeU64(row.ControlSeen.QDP, &c.ControlSeen[3]) {
		return out, false
	}
	if c.RawLast.Serial != 0 {
		if row.RawLastResult == nil || row.RawLastError == nil {
			return out, false
		}
		c.RawLast.Known = true
		c.RawLast.Result = *row.RawLastResult
		c.RawLast.WSAError = *row.RawLastError
	}

	out = nativeSocketRow{
		slot:            *row.Slot,
		hash:            nativeSocketBinding(*row.Slot, *row.Socket),
		generation:      *row.Generation,
		active:          *row.Active,
		localPort:       -1,
		peerPort:        -1,
		socketTypeKnown: row.SocketType != nil,
		counters:        c,
	}
	if row.LocalPort != nil {
		out.localPort = int(*row.LocalPort)
	}
	if row.PeerPort != nil {
		out.peerPort = int(*row.PeerPort)
	}
	if row.SocketType != nil {
		out.socketType = *row.SocketType
	}
	return out, true
}

func nativeTakeU64(src *uint64, dst *uint64) bool {
	if src == nil {
		return false
	}
	*dst = *src
	return true
}

func nativeSocketBinding(slot uint32, id string) string {
	h := sha256.New()
	io.WriteString(h, "qqt-netdiag-socket\x00")
	io.WriteString(h, id)
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], slot)
	h.Write(b[:])
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func (p *nativeParser) applyRow(scope, seq, tick uint64, observerMs uint64, incomplete bool, row nativeSocketRow) {
	tag := nativeOptionTag(row.slot, row.generation)
	sum := p.res.sockets[tag]
	if sum == nil {
		sum = &NativeSocketSummary{
			SocketTag:  tag,
			Generation: row.generation,
			LocalPort:  -1,
			PeerPort:   -1,
			Deltas:     []NativeSocketDelta{},
		}
		p.res.sockets[tag] = sum
		p.res.order = append(p.res.order, tag)
	}
	sum.FreshObservations++
	sum.Active = row.active
	if row.localPort >= 0 {
		sum.LocalPort = row.localPort
	}
	if row.peerPort >= 0 {
		sum.PeerPort = row.peerPort
	}
	if row.socketTypeKnown {
		sum.SocketType = row.socketType
		sum.SocketTypeKnown = true
	}
	sum.Latest = row.counters

	if baseline, ok := p.baselines[nativeSlotKey(row.slot)]; ok {
		switch {
		case baseline.scope != scope:
			p.addDelta(sum, baseline, row, scope, seq, tick, observerMs, NativeDeltaScopeChanged, false, incomplete, NativeCounterDelta{})
		case baseline.generation != row.generation:
			p.addDelta(sum, baseline, row, scope, seq, tick, observerMs, NativeDeltaGenerationChanged, false, incomplete, NativeCounterDelta{})
		case baseline.socketHash != row.hash:
			p.addDelta(sum, baseline, row, scope, seq, tick, observerMs, NativeDeltaSocketIdentityChanged, false, incomplete, NativeCounterDelta{})
		case nativeCountersRegressed(baseline.counters, row.counters):
			p.addDelta(sum, baseline, row, scope, seq, tick, observerMs, NativeDeltaCounterRegression, false, incomplete, NativeCounterDelta{})
		default:
			delta := nativeSubtract(baseline.counters, row.counters)
			p.addDelta(sum, baseline, row, scope, seq, tick, observerMs, NativeDeltaComparable, true, incomplete, delta)
		}
	}
	p.baselines[nativeSlotKey(row.slot)] = nativeBaseline{
		scope:      scope,
		generation: row.generation,
		socketHash: row.hash,
		counters:   row.counters,
		sequence:   seq,
		tick:       tick,
		observerMs: observerMs,
	}
}

func (p *nativeParser) addDelta(sum *NativeSocketSummary, base nativeBaseline, row nativeSocketRow,
	scope, seq, tick, observerMs uint64, reason NativeDeltaReason, known, lowerBound bool, delta NativeCounterDelta) {

	d := NativeSocketDelta{
		FromSequence:       base.sequence,
		FromGeneration:     base.generation,
		FromScope:          base.scope,
		ToSequence:         seq,
		FromSourceTick:     base.tick,
		ToSourceTick:       tick,
		FromObserverTickMs: base.observerMs,
		ToObserverTickMs:   observerMs,
		Scope:              scope,
		Generation:         row.generation,
		Known:              known,
		LowerBound:         known && lowerBound,
		Reason:             reason,
		Counters:           delta,
	}
	if tick >= base.tick {
		d.ElapsedMs = tick - base.tick
	}
	if observerMs >= base.observerMs {
		d.ObserverSpanMs = observerMs - base.observerMs
	}
	if known {
		sum.ComparableDeltas++
		sum.KnownDeltaTotals = nativeAddDeltaCounters(sum.KnownDeltaTotals, delta)
		sum.DeltaToSequence = seq
		sum.DeltaToSourceTick = tick
		sum.DeltaToObserverMs = observerMs
		if sum.ComparableDeltas == 1 {
			sum.DeltaFromSequence = base.sequence
			sum.DeltaFromSourceTick = base.tick
			sum.DeltaFromObserverMs = base.observerMs
		}
		if sum.DeltaToSourceTick >= sum.DeltaFromSourceTick {
			sum.DeltaSpanMs = sum.DeltaToSourceTick - sum.DeltaFromSourceTick
		}
		if lowerBound {
			sum.LowerBound = true
		}
	}
	if len(sum.Deltas) < nativeMaxDeltasKept {
		sum.Deltas = append(sum.Deltas, d)
	} else {
		sum.DeltasOmitted++
	}
}

func nativeCountersRegressed(prev, cur NativeSocketCounters) bool {
	if cur.RawSucceeded < prev.RawSucceeded || cur.RawFailed < prev.RawFailed ||
		cur.Type2Returned < prev.Type2Returned || cur.Rejected < prev.Rejected ||
		cur.Decompressed < prev.Decompressed || cur.ControlConsumed < prev.ControlConsumed ||
		cur.FailedClose < prev.FailedClose {
		return true
	}
	for i := 0; i < nativeAPICount; i++ {
		if cur.APIEntered[i] < prev.APIEntered[i] ||
			cur.APISucceeded[i] < prev.APISucceeded[i] ||
			cur.APIFailed[i] < prev.APIFailed[i] {
			return true
		}
	}
	for i := 0; i < 4; i++ {
		if cur.ControlSeen[i] < prev.ControlSeen[i] {
			return true
		}
	}
	return false
}

func nativeSubtract(prev, cur NativeSocketCounters) NativeCounterDelta {
	var d NativeCounterDelta
	d.RawSucceeded = cur.RawSucceeded - prev.RawSucceeded
	d.RawFailed = cur.RawFailed - prev.RawFailed
	d.Type2Returned = cur.Type2Returned - prev.Type2Returned
	d.Rejected = cur.Rejected - prev.Rejected
	d.Decompressed = cur.Decompressed - prev.Decompressed
	d.ControlConsumed = cur.ControlConsumed - prev.ControlConsumed
	d.FailedClose = cur.FailedClose - prev.FailedClose
	for i := 0; i < nativeAPICount; i++ {
		d.APIEntered[i] = cur.APIEntered[i] - prev.APIEntered[i]
		d.APISucceeded[i] = cur.APISucceeded[i] - prev.APISucceeded[i]
		d.APIFailed[i] = cur.APIFailed[i] - prev.APIFailed[i]
	}
	for i := 0; i < 4; i++ {
		d.ControlSeen[i] = cur.ControlSeen[i] - prev.ControlSeen[i]
	}
	return d
}

func nativeAddDeltaCounters(a, b NativeCounterDelta) NativeCounterDelta {
	var out NativeCounterDelta
	out.RawSucceeded = a.RawSucceeded + b.RawSucceeded
	out.RawFailed = a.RawFailed + b.RawFailed
	out.Type2Returned = a.Type2Returned + b.Type2Returned
	out.Rejected = a.Rejected + b.Rejected
	out.Decompressed = a.Decompressed + b.Decompressed
	out.ControlConsumed = a.ControlConsumed + b.ControlConsumed
	out.FailedClose = a.FailedClose + b.FailedClose
	for i := 0; i < nativeAPICount; i++ {
		out.APIEntered[i] = a.APIEntered[i] + b.APIEntered[i]
		out.APISucceeded[i] = a.APISucceeded[i] + b.APISucceeded[i]
		out.APIFailed[i] = a.APIFailed[i] + b.APIFailed[i]
	}
	for i := 0; i < 4; i++ {
		out.ControlSeen[i] = a.ControlSeen[i] + b.ControlSeen[i]
	}
	return out
}

func (p *nativeParser) finish(rep *NativeReceiveReport) {
	rep.Observations = p.res.observations
	rep.EffectiveSamples = p.res.effective
	rep.DuplicateSamples = p.res.duplicates
	rep.RejectedSamples = p.res.rejected
	rep.Scopes = p.res.scopes
	rep.ScopeChanges = p.res.scopeChanges
	rep.LowerBoundOnly = p.res.lowerBound
	rep.Samples = p.res.samples
	if p.res.haveTicks {
		rep.FirstSequence = p.res.firstSeq
		rep.LastSequence = p.res.lastSeq
		rep.FirstObserverTickMs = p.res.firstObsMs
		rep.LastObserverTickMs = p.res.lastObsMs
		if p.res.lastObsMs >= p.res.firstObsMs {
			rep.ObserverSpanMs = p.res.lastObsMs - p.res.firstObsMs
		}
		if p.res.lastTick >= p.res.firstTick {
			rep.ObservedSpanMs = p.res.lastTick - p.res.firstTick
		}
	}
	for _, tag := range p.res.order {
		if sum := p.res.sockets[tag]; sum != nil {
			rep.Sockets = append(rep.Sockets, *sum)
		}
	}
	rep.Unknowns = append(rep.Unknowns, p.res.unknowns...)
	knownDelta := false
	for i := range rep.Sockets {
		if rep.Sockets[i].ComparableDeltas > 0 {
			knownDelta = true
		}
	}
	switch {
	case rep.EffectiveSamples == 0:
		rep.Status = NativeStatusUnknown
		rep.Unknowns = append(rep.Unknowns, NativeUnknownNoFreshSample)
	case rep.EffectiveSamples == 1:
		rep.Status = NativeStatusSingleFreshSample
	case !knownDelta:
		rep.Status = NativeStatusNoComparableSamples
		rep.Unknowns = append(rep.Unknowns, NativeUnknownNoComparableSamples)
	default:
		rep.Status = NativeStatusObservedComparable
	}
	if knownDelta {
		rep.WinsockReceiveCalls = NativeVerificationObservedReceiveCallCounters
		rep.Type2ReturnedCalls = NativeVerificationObservedType2Returned
	}

	reasons := make([]NativeReject, 0, len(p.res.rejects))
	for reason := range p.res.rejects {
		reasons = append(reasons, reason)
	}
	sort.Slice(reasons, func(i, j int) bool { return reasons[i] < reasons[j] })
	for _, reason := range reasons {
		rep.Rejects = append(rep.Rejects, NativeRejectCount{Reason: reason, Count: p.res.rejects[reason]})
	}
	statuses := make([]NativeHelperStatus, 0, len(p.res.statuses))
	for status := range p.res.statuses {
		statuses = append(statuses, status)
	}
	sort.Slice(statuses, func(i, j int) bool { return statuses[i] < statuses[j] })
	for _, status := range statuses {
		rep.HelperStatuses = append(rep.HelperStatuses, NativeStatusCount{Status: status, Count: p.res.statuses[status]})
	}
	rep.HelperFailures = append(rep.HelperFailures, p.res.failures...)
	rep.HelperFailuresOmitted = p.res.failuresOmitted
	sort.Slice(rep.HelperFailures, func(i, j int) bool {
		a, b := rep.HelperFailures[i], rep.HelperFailures[j]
		if a.Event != b.Event {
			return a.Event < b.Event
		}
		if a.Status != b.Status {
			return a.Status < b.Status
		}
		if a.ReaderOpenStage != b.ReaderOpenStage {
			return a.ReaderOpenStage < b.ReaderOpenStage
		}
		if a.Win32ErrorKnown != b.Win32ErrorKnown {
			return !a.Win32ErrorKnown
		}
		return a.Win32Error < b.Win32Error
	})
}

func (p *nativeParser) reject(reason NativeReject) {
	p.res.rejected++
	p.res.rejects[reason]++
}

func appendBoundedSample(list []NativeSampleSummary, sample NativeSampleSummary) []NativeSampleSummary {
	if len(list) < nativeMaxSamplesKept {
		return append(list, sample)
	}
	return list
}

func appendBoundedScope(list []uint64, scope uint64) []uint64 {
	if len(list) >= nativeMaxScopesKept {
		return list
	}
	for _, existing := range list {
		if existing == scope {
			return list
		}
	}
	return append(list, scope)
}

func nativeHelperStatus(value string) NativeHelperStatus {
	switch NativeHelperStatus(value) {
	case NativeHelperStatusOk, NativeHelperStatusDisabled, NativeHelperStatusClosed,
		NativeHelperStatusInvalidArgument, NativeHelperStatusWin32Failure,
		NativeHelperStatusNameOccupied, NativeHelperStatusIdentityMismatch,
		NativeHelperStatusImageMismatch, NativeHelperStatusBusy,
		NativeHelperStatusAbandoned, NativeHelperStatusBadSchema,
		NativeHelperStatusBadLength, NativeHelperStatusNotReady,
		NativeHelperStatusBadTimestamp, NativeHelperStatusProducerExited,
		NativeHelperStatusStopped, NativeHelperStatusStale,
		NativeHelperStatusSequenceExhausted:
		return NativeHelperStatus(value)
	default:
		return NativeHelperStatusUnrecognized
	}
}

func nativeFinalizeReport(rep NativeReceiveReport) NativeReceiveReport {
	rep.Unknowns = nativeDedupeUnknowns(rep.Unknowns)
	rep.Limitations = nativeDedupeLimitations(rep.Limitations)
	sort.Slice(rep.Sockets, func(i, j int) bool { return rep.Sockets[i].SocketTag < rep.Sockets[j].SocketTag })
	if rep.Rejects == nil {
		rep.Rejects = []NativeRejectCount{}
	}
	if rep.Unknowns == nil {
		rep.Unknowns = []NativeUnknown{}
	}
	if rep.Samples == nil {
		rep.Samples = []NativeSampleSummary{}
	}
	if rep.Scopes == nil {
		rep.Scopes = []uint64{}
	}
	if rep.Sockets == nil {
		rep.Sockets = []NativeSocketSummary{}
	}
	if rep.Limitations == nil {
		rep.Limitations = []NativeLimitation{}
	}
	if rep.HelperStatuses == nil {
		rep.HelperStatuses = []NativeStatusCount{}
	}
	if rep.HelperFailures == nil {
		rep.HelperFailures = []NativeHelperFailure{}
	}
	for i := range rep.Sockets {
		if rep.Sockets[i].Deltas == nil {
			rep.Sockets[i].Deltas = []NativeSocketDelta{}
		}
	}
	return rep
}

func nativeDedupeUnknowns(in []NativeUnknown) []NativeUnknown {
	seen := map[NativeUnknown]bool{}
	out := make([]NativeUnknown, 0, len(in))
	for _, value := range in {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func nativeDedupeLimitations(in []NativeLimitation) []NativeLimitation {
	seen := map[NativeLimitation]bool{}
	out := make([]NativeLimitation, 0, len(in))
	for _, value := range in {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
