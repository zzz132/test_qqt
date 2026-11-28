package contests

import (
	"context"
	"errors"
	"io"
	"time"

	"qqtang/internal/game/qbv"
	"qqtang/internal/protocol/game"
)

const NativeDataFormat = "native-journal-v1"

var (
	ErrNativeDataClosed     = errors.New("native data journal closed")
	ErrNativeDataCapacity   = errors.New("native data journal capacity exceeded")
	ErrNativeDataIncomplete = errors.New("native data capture incomplete")
	ErrNativeDataConflict   = errors.New("native data identity or seal conflict")
)

// StageGameID is the actual published wire-stage ID. The recorder never
// predicts it from GameID, map sequence, or the last stage's ID.
type NativeDataStageKey struct {
	GameID, StageGameID uint32
	Epoch               uint64
	RoomID              uint16
	MapID               uint32
}

type NativeDataPlayer struct {
	UIN      uint32
	PlayerID uint16
	RoleID   byte
	TeamID   uint16
}

type NativeDataResource struct {
	Name   string
	SHA256 string
}

type NativeDataExtension struct {
	Schema uint32
	Wire   []byte
}

type NativeDataStageInit struct {
	Key            NativeDataStageKey
	SourceRevision string
	Resources      []NativeDataResource
	Roster         []NativeDataPlayer
	GameBeginWire  []byte
	// Server-only selected HP is excluded from GameBeginData's JSON/wire.
	// Retain its exact witness separately; the PVE verifier checks coverage.
	ServerCombat              []game.AdventureCombatSelection
	InitialExtensions         []NativeDataExtension
	InitialExtensionsCaptured bool
	StartedAt                 time.Time
	PerspectiveID             string
	SourceInventoryWitness    []byte
}

// AcceptedWire is the full accepted packet/payload at the owner hook's
// observation boundary. Metadata never replaces Wire. Child sequence numbers
// are not a unique event key and are never used to discard records.
type NativeDataAcceptedWire struct {
	ArrivalOrdinal            uint64
	WireBoundary              string
	InputOuterSequence        uint32
	HasInputOuterSequence     bool
	ForwardedOuterSequence    uint32
	HasForwardedOuterSequence bool
	HasSingleChildMetadata    bool
	UIN                       uint32
	PlayerID                  uint16
	Transport                 string
	PackageTime, PackageIndex uint32
	ChildIndex                uint32
	Wire                      []byte
}

// Index identifies an uploaded native envelope, separately from transport
// arrival, source allocation, actual native ApplySequence, and journal ordinal.
// UIN/PlayerID identify the selected capturing perspective, not the event's
// local/NPC/peer/server producer; SourceEnvelope preserves that richer witness.
// CaptureSessionID is the stream identity; CaptureID is the source event ID.
// Kind is header/bootstrap/event/source-evidence/not-applied/end. End counters
// and CaptureClosed alone do not prove source/consumer closure.
type NativeDataCapture struct {
	Kind                            string
	CaptureSessionID                string
	CaptureID                       string
	PerspectiveID                   string
	ApplyID                         string
	ApplySequence                   uint64
	HasApplySequence                bool
	ApplyWitness                    []byte
	SourceEnvelope                  []byte
	UIN                             uint32
	PlayerID                        uint16
	Index                           uint64
	Schema, TimeMS                  uint32
	Sequence, GameTime, Flag        uint32
	Body                            []byte
	ObservedRecords, DroppedRecords uint64
	CaptureClosed                   bool
	SourceEndWitness                []byte
	ApplyEndWitness                 []byte
}

type NativeDataTerminal struct {
	Outcome string
	Missing []string
}

type NativeDataStageReport struct {
	Format                  string
	RunID                   string
	Key                     NativeDataStageKey
	State                   string
	Outcome                 string
	DataFile                string
	DataSHA256              string
	LastRecordSHA256        string
	DataBytes               int64
	AcceptedRecords         uint64
	WrittenRecords          uint64
	RejectedRecords         uint64
	AcceptedWireRecords     uint64
	NativeRecords           uint64
	JournalComplete         bool
	NativeDataComplete      bool
	Missing                 []string
	FirstError              string
	NativeVerificationError string
	LaterErrors             []string
	OmittedLaterErrors      uint64
	TailFile                string
	TailSHA256              string
	TailBytes               int64
	TailRecords             uint64
	TailFirstOrdinal        uint64
	TailWireRecords         uint64
	TailNativeRecords       uint64
	PendingRecords          uint64
	PendingBytes            int64
}

type NativeDataRecord struct {
	Ordinal uint64
	Lane    string
	Value   []byte
}

// VerifyNative must prove native initialization, coverage, origin/roster,
// resources and all dispatched schemas for this exact stage and data hash.
// The structural QBV check alone is insufficient. A nil verifier always keeps
// NativeDataComplete false. No network/client assertion installs a verifier.
// Original-codec preflight must require return==0 and exact payload re-encode;
// it must not bless ret>=0, padded legacy fields, or container validity alone.
// Opaque witness bytes are untrusted until this verifier checks their binding.
type NativeDataVerifier func(context.Context, NativeDataStageReport, NativeDataStageInit, qbv.Recording) error

type NativeDataOptions struct {
	QueueDepth     int
	MaxRecordBytes int
	MaxStageBytes  int64
	MaxRecords     uint64
	MaxStages      uint32
	VerifyNative   NativeDataVerifier
	openFile       func(string) (nativeDataFile, error)
}

type nativeDataFile interface {
	io.WriteCloser
	Sync() error
}

type NativeDataReadResult struct {
	Records          []NativeDataRecord
	Bytes            int64
	SHA256           string
	LastRecordSHA256 string
}
