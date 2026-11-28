package contests

import (
	"fmt"
	"strings"
	"time"
)

// ReplayEvidenceRequirement is a server-owned choice frozen by StartContest.
// Never derive it from a UI complete flag, a late capability announcement, or
// whichever replay file happens to be available when a leaderboard is read.
type ReplayEvidenceRequirement string

const (
	ReplayEvidenceLegacy        ReplayEvidenceRequirement = "legacy"
	ReplayEvidenceNativeMatchV1 ReplayEvidenceRequirement = "native-match-data-v1"
	NativeMatchEvidenceSourceV1                           = "native-match-data-v1"
)

// FreezeReplayEvidenceRequirement preserves the empty historical encoding.
// On error it returns the unknown input, NOT the empty/legacy value: callers
// accidentally ignoring the error still cannot downgrade it at evaluation.
func FreezeReplayEvidenceRequirement(raw ReplayEvidenceRequirement) (ReplayEvidenceRequirement, error) {
	switch raw {
	case "", ReplayEvidenceLegacy, ReplayEvidenceNativeMatchV1:
		return raw, nil
	default:
		return raw, fmt.Errorf("unknown replay evidence requirement")
	}
}

type NativeEvidenceSourceState string
type NativeEvidencePlaybackState string
type NativeEvidenceVerificationState string

const (
	NativeSourceMissing          NativeEvidenceSourceState       = "missing"
	NativeSourceUploading        NativeEvidenceSourceState       = "uploading"
	NativeSourceUploaded         NativeEvidenceSourceState       = "uploaded"
	NativeSourceFailed           NativeEvidenceSourceState       = "failed"
	NativePlaybackUnavailable    NativeEvidencePlaybackState     = "unavailable"
	NativePlaybackReady          NativeEvidencePlaybackState     = "playable"
	NativeVerificationUnverified NativeEvidenceVerificationState = "unverified"
	NativeVerificationRunning    NativeEvidenceVerificationState = "verifying"
	NativeVerificationPartial    NativeEvidenceVerificationState = "partial"
	NativeVerificationFailed     NativeEvidenceVerificationState = "failed"
	NativeVerificationComplete   NativeEvidenceVerificationState = "complete-verified"
)

// NativeRunBinding is a value snapshot of the immutable score identity. The
// optional combat tier is copied by value, and times use canonical UTC strings
// so a timezone/monotonic-clock representation cannot change identity. Viewer
// flags, nickname, selected rank and file availability are not score identity.
type NativeRunBinding struct {
	Requirement                                ReplayEvidenceRequirement
	ID                                         string
	UIN, MapID, CurrentMapID                   uint32
	Kind                                       Kind
	RuleVersion, Status, AttemptDay, ResultDay string
	StartedUTC, FinishedUTC                    string
	ElapsedMS, RecordingMS                     uint32
	ClearedStages                              uint16
	Damage                                     uint64
	CombatTierKnown                            bool
	CombatTier                                 byte
	CombatHP, CombatPoints                     uint32
	CombatRole                                 byte
	InformationComplete                        bool
}

func SnapshotNativeRunBinding(result Result) (NativeRunBinding, error) {
	b := NativeRunBinding{
		Requirement: result.ReplayRequirement,
		ID:          result.ID, UIN: result.UIN, MapID: result.MapID, CurrentMapID: result.CurrentMapID,
		Kind: result.Kind, RuleVersion: result.RuleVersion, Status: result.Status,
		AttemptDay: result.AttemptDay, ResultDay: result.ResultDay,
		StartedUTC:  result.StartedAt.UTC().Format(time.RFC3339Nano),
		FinishedUTC: result.FinishedAt.UTC().Format(time.RFC3339Nano),
		ElapsedMS:   result.ElapsedMS, RecordingMS: result.RecordingMS,
		ClearedStages: result.ClearedStages, Damage: result.Damage,
		CombatHP: result.CombatHP, CombatPoints: result.CombatPoints, CombatRole: result.CombatRole,
		InformationComplete: result.InformationComplete,
	}
	if result.CombatTier != nil {
		b.CombatTierKnown, b.CombatTier = true, *result.CombatTier
	}
	if err := validateNativeRunBinding(b); err != nil {
		return NativeRunBinding{}, err
	}
	return b, nil
}

func validateNativeRunBinding(b NativeRunBinding) error {
	if b.Requirement != ReplayEvidenceNativeMatchV1 || b.RuleVersion == "" {
		return fmt.Errorf("native proof requires a frozen native requirement/rule")
	}
	start, e1 := time.Parse(time.RFC3339Nano, b.StartedUTC)
	finish, e2 := time.Parse(time.RFC3339Nano, b.FinishedUTC)
	if e1 != nil || e2 != nil || start.IsZero() || finish.IsZero() || finish.Before(start) ||
		start.UTC().Format(time.RFC3339Nano) != b.StartedUTC || finish.UTC().Format(time.RFC3339Nano) != b.FinishedUTC {
		return fmt.Errorf("native proof requires canonical immutable final times")
	}
	switch b.Status {
	case "cleared", "failed", "quit", "timeout", "interrupted":
	default:
		return fmt.Errorf("native proof requires a final outcome")
	}
	r := Result{ID: b.ID, UIN: b.UIN, Kind: b.Kind, MapID: b.MapID, StartedAt: start,
		CombatHP: b.CombatHP, CombatPoints: b.CombatPoints, CombatRole: b.CombatRole}
	if b.CombatTierKnown {
		tier := b.CombatTier
		r.CombatTier = &tier
	}
	if err := r.Validate(); err != nil {
		return fmt.Errorf("invalid native score binding: %w", err)
	}
	return nil
}

// NativeEvidenceReport MUST be constructed only by the independent native
// verifier or its trusted repository after reading the actual source. It is
// not a packet/UI DTO. Complete means that verifier checked the native source
// contract, all required event/snapshot coverage, gaps, terminal and binding;
// a playable QSC2/geometry/legacy server-data-v1 file cannot establish it.
//
// This policy does NOT implement that verifier. These enums are not signatures
// or authentication. Calling this constructor with client-supplied assertions
// would violate the trust boundary, even when all fields are well formed.
type NativeEvidenceReport struct {
	Run                           NativeRunBinding
	SourceVersion, ManifestSHA256 string
	Source                        NativeEvidenceSourceState
	Playback                      NativeEvidencePlaybackState
	Verification                  NativeEvidenceVerificationState
}

// BoundNativeEvidence is an immutable-by-API, process-local verifier result.
// Its zero value is unusable. Persistence must load a trusted report and bind
// it again; never deserialize this object from a client or cached UI receipt.
type BoundNativeEvidence struct {
	run                           NativeRunBinding
	sourceVersion, manifestSHA256 string
	source                        NativeEvidenceSourceState
	playback                      NativeEvidencePlaybackState
	verification                  NativeEvidenceVerificationState
	bound                         bool
}

func (*BoundNativeEvidence) UnmarshalJSON([]byte) error {
	return fmt.Errorf("native evidence is accepted only from trusted verifier/repository")
}

func canonicalEvidenceDigest(value string) bool {
	if len(value) != 64 || strings.Trim(value, "0") == "" {
		return false
	}
	for _, r := range value {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

func BindNativeEvidenceFromTrustedReport(report NativeEvidenceReport) (BoundNativeEvidence, error) {
	if err := validateNativeRunBinding(report.Run); err != nil {
		return BoundNativeEvidence{}, err
	}
	if report.SourceVersion != NativeMatchEvidenceSourceV1 || !canonicalEvidenceDigest(report.ManifestSHA256) {
		return BoundNativeEvidence{}, fmt.Errorf("native proof source version/digest invalid")
	}
	switch report.Source {
	case NativeSourceMissing, NativeSourceUploading, NativeSourceUploaded, NativeSourceFailed:
	default:
		return BoundNativeEvidence{}, fmt.Errorf("native proof source state unknown")
	}
	switch report.Playback {
	case NativePlaybackUnavailable, NativePlaybackReady:
	default:
		return BoundNativeEvidence{}, fmt.Errorf("native proof playback state unknown")
	}
	switch report.Verification {
	case NativeVerificationUnverified, NativeVerificationRunning, NativeVerificationPartial, NativeVerificationFailed, NativeVerificationComplete:
	default:
		return BoundNativeEvidence{}, fmt.Errorf("native proof verification state unknown")
	}
	if report.Verification == NativeVerificationComplete && report.Source != NativeSourceUploaded {
		return BoundNativeEvidence{}, fmt.Errorf("complete native proof requires uploaded source")
	}
	return BoundNativeEvidence{run: report.Run, sourceVersion: report.SourceVersion, manifestSHA256: report.ManifestSHA256,
		source: report.Source, playback: report.Playback, verification: report.Verification, bound: true}, nil
}

// ReplayRunIdentity is the server-owned identity frozen at creation, after
// server day/combat normalization. Unlike a final score, it exists before a
// recording can fail. No field is obtained from the mutable Result under review.
type ReplayRunIdentity struct {
	ID                                  string
	UIN, MapID                          uint32
	Kind                                Kind
	RuleVersion, AttemptDay, StartedUTC string
	CombatTierKnown                     bool
	CombatTier                          byte
	CombatHP, CombatPoints              uint32
	CombatRole                          byte
}

func replayRunIdentity(result Result) ReplayRunIdentity {
	run := ReplayRunIdentity{ID: result.ID, UIN: result.UIN, MapID: result.MapID, Kind: result.Kind,
		RuleVersion: result.RuleVersion, AttemptDay: result.AttemptDay,
		StartedUTC: result.StartedAt.UTC().Format(time.RFC3339Nano),
		CombatHP:   result.CombatHP, CombatPoints: result.CombatPoints, CombatRole: result.CombatRole}
	if result.CombatTier != nil {
		run.CombatTierKnown, run.CombatTier = true, *result.CombatTier
	}
	return run
}

func validateReplayRunIdentity(run ReplayRunIdentity, requirement ReplayEvidenceRequirement) error {
	start, err := time.Parse(time.RFC3339Nano, run.StartedUTC)
	if err != nil || start.IsZero() || start.UTC().Format(time.RFC3339Nano) != run.StartedUTC {
		return fmt.Errorf("frozen run requires canonical start time")
	}
	if requirement == ReplayEvidenceNativeMatchV1 && run.RuleVersion == "" {
		return fmt.Errorf("frozen native run requires rule version")
	}
	r := Result{ID: run.ID, UIN: run.UIN, MapID: run.MapID, Kind: run.Kind, StartedAt: start,
		CombatHP: run.CombatHP, CombatPoints: run.CombatPoints, CombatRole: run.CombatRole}
	if run.CombatTierKnown {
		tier := run.CombatTier
		r.CombatTier = &tier
	}
	return r.Validate()
}

// NativeEvidenceExpectation MUST come from the independent immutable run
// repository/creation record, NOT from the Result, native report or UI currently
// being evaluated. Requirement and Run are checked BEFORE legacy/native dispatch.
// Its zero value is missing trusted context, not proof that a run is historical.
// A repository may supply empty Requirement for a genuine old run, but must
// independently establish that run identity and original absence of the field.
//
// ManifestSHA256 is the separately sealed native manifest identity; leave it
// empty for legacy. The native verifier must also bind this manifest to the
// server's game/stage/seed observations. These public fields are a trusted
// process-local API contract, not authentication or a client request DTO.
type NativeEvidenceExpectation struct {
	Requirement    ReplayEvidenceRequirement
	Run            ReplayRunIdentity
	ManifestSHA256 string
}

type ReplayEvidenceDecision struct {
	Requirement              ReplayEvidenceRequirement
	LegacyRules              bool
	Source                   NativeEvidenceSourceState
	Playback                 NativeEvidencePlaybackState
	Verification             NativeEvidenceVerificationState
	RequirementSatisfied     bool
	AllowRanking             bool
	ScoreReviewState, Reason string
}

// EvaluateReplayEvidence is an additional policy gate, not a leaderboard or
// native verifier. Legacy delegates unchanged: callers MUST still apply every
// existing score/first-place/file/reward rule. Native has no video/data flag or
// lower-rank exemption; only a bound complete native proof can satisfy it.
// No callers are connected by this candidate.
func EvaluateReplayEvidence(result Result, expected NativeEvidenceExpectation, evidence *BoundNativeEvidence) ReplayEvidenceDecision {
	d := ReplayEvidenceDecision{Requirement: expected.Requirement, Source: NativeSourceMissing,
		Playback: NativePlaybackUnavailable, Verification: NativeVerificationUnverified, ScoreReviewState: "blocked"}
	if _, err := FreezeReplayEvidenceRequirement(expected.Requirement); err != nil {
		d.Reason = "unknown_frozen_requirement"
		return d
	}
	if err := validateReplayRunIdentity(expected.Run, expected.Requirement); err != nil {
		d.Reason = "invalid_frozen_run"
		return d
	}
	if _, err := FreezeReplayEvidenceRequirement(result.ReplayRequirement); err != nil {
		d.Reason = "unknown_requirement"
		return d
	}
	if result.ReplayRequirement != expected.Requirement {
		d.Reason = "frozen_requirement_mismatch"
		return d
	}
	if replayRunIdentity(result) != expected.Run {
		d.Reason = "frozen_run_binding_mismatch"
		return d
	}
	if expected.Requirement == "" || expected.Requirement == ReplayEvidenceLegacy {
		if expected.ManifestSHA256 != "" || evidence != nil && evidence.bound {
			d.Reason = "legacy_native_context_conflict"
			return d
		}
		d.LegacyRules, d.RequirementSatisfied, d.AllowRanking = true, true, true
		d.ScoreReviewState, d.Reason = "legacy_rules", "delegate_unchanged_legacy_rules"
		return d
	}
	binding, err := SnapshotNativeRunBinding(result)
	if err != nil {
		d.Reason = "invalid_immutable_run"
		return d
	}
	if !canonicalEvidenceDigest(expected.ManifestSHA256) {
		d.Reason = "invalid_expected_manifest"
		return d
	}
	if evidence == nil || !evidence.bound {
		d.Reason = "missing_trusted_native_proof"
		return d
	}
	if evidence.sourceVersion != NativeMatchEvidenceSourceV1 {
		d.Reason = "wrong_source_version"
		return d
	}
	if evidence.run != binding {
		d.Reason = "immutable_run_binding_mismatch"
		return d
	}
	if !canonicalEvidenceDigest(evidence.manifestSHA256) || evidence.manifestSHA256 != expected.ManifestSHA256 {
		d.Reason = "manifest_binding_mismatch"
		return d
	}
	d.Source, d.Playback, d.Verification = evidence.source, evidence.playback, evidence.verification
	if evidence.source != NativeSourceUploaded {
		d.Reason = "native_source_not_uploaded"
		return d
	}
	if evidence.verification != NativeVerificationComplete {
		d.Reason = "native_proof_not_complete"
		return d
	}
	d.RequirementSatisfied = true
	if !result.InformationComplete {
		d.ScoreReviewState, d.Reason = "audit_incomplete", "score_audit_incomplete"
		return d
	}
	if _, ok := HistoricalScoreKey(result); !ok {
		d.ScoreReviewState, d.Reason = "ineligible_score", "score_conditions_not_met"
		return d
	}
	d.AllowRanking, d.ScoreReviewState, d.Reason = true, "eligible", "bound_complete_native_proof"
	return d
}
