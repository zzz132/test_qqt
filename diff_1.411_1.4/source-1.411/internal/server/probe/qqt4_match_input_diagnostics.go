package probe

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

type qqt4MatchInputKind uint8

const (
	qqt4NextMapInput qqt4MatchInputKind = iota
	qqt4GameOverInput
	qqt4AdventureDeathInput
	qqt2FastGameplayInput
	qqt2FastEnvelopeInput
	nativeMovementShapeInput
	qqt4WaitingRoomInput
	qqt4PeerSceneLeaveInput
	qqt4ReliableGameEventInput
	petrificationSkillInput
	qqt4MatchInputKindCount
	qqt4MatchInputLogWindow = 10 * time.Second
)

// Wrap only the owned input boundaries. This label is an input rejection, not
// a cheating verdict or a moderation instruction.
type qqt4MatchInputRejection struct {
	kind  qqt4MatchInputKind
	cause error
}

func (rejection *qqt4MatchInputRejection) Error() string { return rejection.cause.Error() }
func (rejection *qqt4MatchInputRejection) Unwrap() error { return rejection.cause }

type qqt4MatchInputRejectionBucket struct {
	last  time.Time
	count uint64
}

// One fixed bucket per dispatcher, per Server. No packet, address or account
// creates a map entry, background job or retained frame. Emit at most once per
// kind per ten seconds, reporting rejects since the previous emission. The
// final suppressed tail is retained until another rejection arrives.
type qqt4MatchInputRejectionDiagnostics struct {
	mu      sync.Mutex
	buckets [qqt4MatchInputKindCount]qqt4MatchInputRejectionBucket
}

func (diagnostics *qqt4MatchInputRejectionDiagnostics) take(kind qqt4MatchInputKind, now time.Time) (uint64, bool) {
	diagnostics.mu.Lock()
	defer diagnostics.mu.Unlock()
	bucket := &diagnostics.buckets[kind]
	if bucket.count != ^uint64(0) {
		bucket.count++
	}
	if !bucket.last.IsZero() && now.Sub(bucket.last) < qqt4MatchInputLogWindow {
		return 0, false
	}
	count := bucket.count
	bucket.count = 0
	bucket.last = now
	return count, true
}

// The shared dispatch owner supplies its Server's fixed diagnostics field.
// Keeping the storage argument explicit lets the owned source be compiled and
// verified without editing server.go in another window's function range.
func (server *Server) logQQT4MatchInputRejection(diagnostics *qqt4MatchInputRejectionDiagnostics, cause error, sample logEvent) bool {
	var rejection *qqt4MatchInputRejection
	if !errors.As(cause, &rejection) || rejection.kind >= qqt4MatchInputKindCount {
		return false
	}
	count, emit := diagnostics.take(rejection.kind, time.Now())
	if emit {
		sample.Event = "match_input_rejected_summary"
		sample.AggregateScope = "all_senders_in_rejection_bucket"
		sample.Result = fmt.Sprintf("kind_%d_rejections_%d", rejection.kind, count)
		server.log(sample)
	}
	return true
}
