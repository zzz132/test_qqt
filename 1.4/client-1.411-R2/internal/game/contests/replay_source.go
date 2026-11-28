package contests

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// A finished run can have two independent recording classes: the original
// contest archive and the server-data sidecar. Playback must open exactly the
// class whose digest it validated; mixing one class's SHA with the other
// class's file silently replaces the original picture with a schematic.
type ReplaySource string

const (
	ReplaySourceArchive    ReplaySource = "archive"
	ReplaySourceServerData ReplaySource = "server-data"
)

const (
	ReplayFailureMissing     = "missing"
	ReplayFailureCorrupt     = "corrupt"
	ReplayFailureIncomplete  = "incomplete"
	ReplayFailurePermission  = "permission"
	ReplayFailureUnavailable = "unavailable"
)

// ReplayFailure records why one class could not be opened. Missing and damaged
// files may fall back to the other complete class; permission and transient
// storage failures are reported and never treated as damage.
type ReplayFailure struct {
	Source ReplaySource
	Reason string
	Err    error
}

func (f *ReplayFailure) Error() string {
	return fmt.Sprintf("%s replay %s: %v", f.Source, f.Reason, f.Err)
}

func (f *ReplayFailure) Unwrap() error { return f.Err }

// ReplaySelectionError carries every class that was attempted, so callers can
// distinguish a missing original from a permission failure or from two damaged
// recordings instead of returning one generic "unavailable".
type ReplaySelectionError struct {
	Failures []*ReplayFailure
}

func (e *ReplaySelectionError) Error() string {
	parts := make([]string, 0, len(e.Failures))
	for _, failure := range e.Failures {
		parts = append(parts, failure.Error())
	}
	if len(parts) == 0 {
		return "no complete replay evidence"
	}
	return strings.Join(parts, "; ")
}

func (e *ReplaySelectionError) Unwrap() []error {
	errs := make([]error, 0, len(e.Failures))
	for _, failure := range e.Failures {
		errs = append(errs, failure)
	}
	return errs
}

// ArchiveReplayClaimed is true only when the durable result says the original
// recording is complete and carries a syntactically valid digest.
func (r Result) ArchiveReplayClaimed() bool {
	return r.VideoComplete && validReplaySHA(r.ArchiveSHA256)
}

// ServerDataReplayClaimed is the same claim check for the sidecar.
func (r Result) ServerDataReplayClaimed() bool {
	return r.ServerDataComplete && validReplaySHA(r.ServerDataSHA256)
}

func replayRecordingMS(result Result) uint32 {
	if result.RecordingMS != 0 {
		return result.RecordingMS
	}
	return result.ElapsedMS
}

// ReplayCandidates returns the classes that may be opened, in priority order.
// When both classes are claimed complete, the original archive is tried first
// and the schematic server-data replay is only a labelled fallback. A legacy
// partial archive remains playable while no complete class exists.
func ReplayCandidates(result Result) []ReplaySource {
	var sources []ReplaySource
	if result.ArchiveReplayClaimed() {
		sources = append(sources, ReplaySourceArchive)
	}
	if result.ServerDataReplayClaimed() {
		sources = append(sources, ReplaySourceServerData)
	}
	if len(sources) == 0 && validReplaySHA(result.ArchiveSHA256) {
		sources = append(sources, ReplaySourceArchive)
	}
	return sources
}

// ReplaySourceSHA returns the digest that belongs to the named class. Callers
// must pass exactly this value to the matching opener.
func ReplaySourceSHA(result Result, source ReplaySource) string {
	if source == ReplaySourceServerData {
		return result.ServerDataSHA256
	}
	return result.ArchiveSHA256
}

func replayFailure(source ReplaySource, reason string, err error) *ReplayFailure {
	return &ReplayFailure{Source: source, Reason: reason, Err: err}
}

func classifyReplayFailure(source ReplaySource, err error) *ReplayFailure {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return replayFailure(source, ReplayFailurePermission, err)
	case errors.Is(err, fs.ErrNotExist):
		return replayFailure(source, ReplayFailureMissing, err)
	default:
		var pathError *fs.PathError
		if errors.As(err, &pathError) {
			// A sharing violation, exhausted handles or storage failure does
			// not prove that the original recording is damaged.
			return replayFailure(source, ReplayFailureUnavailable, err)
		}
		return replayFailure(source, ReplayFailureCorrupt, err)
	}
}

// OpenReplaySourceContext opens one class using that class's own expected
// digest. It deliberately has no cross-class fallback so a caller cannot
// validate one recording and then stream another.
func OpenReplaySourceContext(ctx context.Context, root string, result Result, source ReplaySource) (*Replay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch source {
	case ReplaySourceServerData:
		if !result.ServerDataReplayClaimed() || !result.InformationComplete {
			return nil, replayFailure(source, ReplayFailureIncomplete, fmt.Errorf("server data claim missing"))
		}
		replay, err := OpenServerDataReplayContext(ctx, root, result)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, classifyReplayFailure(source, err)
		}
		return replay, nil
	case ReplaySourceArchive:
		if !validReplaySHA(result.ArchiveSHA256) {
			return nil, replayFailure(source, ReplayFailureIncomplete, fmt.Errorf("original recording checksum missing"))
		}
		replay, err := OpenReplayContext(ctx, root, result.ID, result.ArchiveSHA256)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, classifyReplayFailure(source, err)
		}
		if result.ArchiveReplayClaimed() && !replay.CompleteVideo(replayRecordingMS(result)) {
			_ = replay.Close()
			return nil, replayFailure(source, ReplayFailureIncomplete, fmt.Errorf("original recording does not cover the recorded clock"))
		}
		return replay, nil
	default:
		return nil, fmt.Errorf("unknown replay source %q", source)
	}
}

// ReplaySelection binds the open file, its source class and the digest that was
// verified for it. Fallbacks lists skipped classes and their reasons so the
// server can log why a schematic replay replaced the original.
type ReplaySelection struct {
	Replay    *Replay
	Source    ReplaySource
	SHA256    string
	Fallbacks []*ReplayFailure
}

// SelectReplayContext opens the highest-priority usable class. The original
// archive is preferred whenever both classes are complete. Missing, damaged or
// incomplete classes fall back to the server-data sidecar, which remains
// explicitly a schematic. Permission failures, unavailable storage and
// cancellation stop instead of being silently converted into a "complete" replay.
func SelectReplayContext(ctx context.Context, root string, result Result) (*ReplaySelection, error) {
	candidates := ReplayCandidates(result)
	if len(candidates) == 0 {
		return nil, &ReplaySelectionError{}
	}
	failures := make([]*ReplayFailure, 0, len(candidates))
	for _, source := range candidates {
		replay, err := OpenReplaySourceContext(ctx, root, result, source)
		if err == nil {
			return &ReplaySelection{Replay: replay, Source: source, SHA256: ReplaySourceSHA(result, source), Fallbacks: failures}, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var failure *ReplayFailure
		if !errors.As(err, &failure) {
			return nil, err
		}
		failures = append(failures, failure)
		if failure.Reason != ReplayFailureMissing && failure.Reason != ReplayFailureCorrupt && failure.Reason != ReplayFailureIncomplete {
			return nil, &ReplaySelectionError{Failures: failures}
		}
	}
	return nil, &ReplaySelectionError{Failures: failures}
}
