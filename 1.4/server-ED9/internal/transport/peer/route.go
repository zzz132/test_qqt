package peer

import (
	"errors"
	"sync"
)

type RouteState uint8

const (
	Relay RouteState = iota
	Probing
	Ready
	Direct
	Recovering
)

var ErrBaseline = errors.New("complete native baseline or retained receiver proof required")

// Boundary describes one canonical stream cut shared by both routes. Native
// ACK and outer counters must be taken from the actual original receiver and
// server sequence allocator, rather than independently reinitializing them.
type Boundary struct {
	Instance                                uint64
	NativePacket, NativeACK, CanonicalOuter uint32
	SequenceGeneration                      uint64
}

// RestoreProof has deliberately no production implementation in this package.
// A socket recreated from coordinates is insufficient. The integrator must
// prove restoration of players, monsters, bombs and stage initialization using
// the original native receiver before allowing DIRECT or replacing its stream.
type RestoreProof interface {
	VerifiedNativeBaseline(Stream, Boundary) bool
}

// Route owns exactly one directed peer link. Replacing another peer endpoint
// cannot change its generation, state, sequence boundary or recovery progress.
type Route struct {
	mu         sync.Mutex
	stream     Stream
	state      RouteState
	generation uint64
	boundary   Boundary
	prepared   [2]bool
	committed  [2]bool
	reason     string
}

func NewRoute(stream Stream) (*Route, error) {
	if !stream.Valid() {
		return nil, ErrBinding
	}
	return &Route{stream: stream, state: Relay}, nil
}

func (r *Route) Probe(stream Stream, generation uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream != r.stream || generation <= r.generation || r.state != Relay {
		return ErrBinding
	}
	r.generation = generation
	r.state = Probing
	r.prepared, r.committed = [2]bool{}, [2]bool{}
	return nil
}

func (r *Route) Prepare(stream Stream, generation uint64, side int, cut Boundary, auditHighWater uint64, proof RestoreProof) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream != r.stream || generation != r.generation || side < 0 || side > 1 || r.state != Probing && r.state != Ready {
		return ErrBinding
	}
	if !boundaryPreservesProgress(r.boundary, cut) || auditHighWater < cut.Instance || proof == nil || !proof.VerifiedNativeBaseline(stream, cut) {
		return ErrBaseline
	}
	if r.prepared[0] || r.prepared[1] {
		if cut != r.boundary {
			return ErrConflict
		}
	} else {
		r.boundary = cut
	}
	r.prepared[side] = true
	if r.prepared[0] && r.prepared[1] {
		r.state = Ready
	}
	return nil
}

func (r *Route) Commit(stream Stream, generation uint64, side int, cut Boundary) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream != r.stream || generation != r.generation || side < 0 || side > 1 || r.state != Ready && r.state != Direct || cut != r.boundary {
		return ErrBinding
	}
	r.committed[side] = true
	if r.committed[0] && r.committed[1] {
		r.state = Direct
	}
	return nil
}

// Fault does not reset any high water or remove uncommitted audit inputs.
// Generation advances during negotiation; late packets cannot revive a route.
func (r *Route) Fault(stream Stream, generation uint64, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream != r.stream || generation == 0 || generation != r.generation || reason == "" {
		return ErrBinding
	}
	r.state, r.reason = Recovering, reason
	r.prepared, r.committed = [2]bool{}, [2]bool{}
	return nil
}

func (r *Route) ResumeRelay(stream Stream, generation uint64, cut Boundary, auditHighWater uint64, proof RestoreProof) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if stream != r.stream || generation <= r.generation || r.state != Recovering {
		return ErrBinding
	}
	if !boundaryPreservesProgress(r.boundary, cut) ||
		auditHighWater < cut.Instance || proof == nil || !proof.VerifiedNativeBaseline(stream, cut) {
		return ErrBaseline
	}
	r.generation, r.boundary = generation, cut
	r.state, r.reason = Relay, ""
	return nil
}

func (r *Route) AcceptGeneration(stream Stream, generation uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return generation != 0 && stream == r.stream && generation == r.generation && r.state != Recovering
}

// A new negotiation cannot roll back the receiver cut retained across fallback.
// Only the first verified baseline has no prior DWORD counters to compare.
// Later counters may wrap forwards, but cannot jump back or by half the range.
func boundaryPreservesProgress(previous, next Boundary) bool {
	if next.SequenceGeneration == 0 || next.Instance < previous.Instance || next.SequenceGeneration < previous.SequenceGeneration {
		return false
	}
	return previous.SequenceGeneration == 0 ||
		int32(next.NativePacket-previous.NativePacket) >= 0 &&
			int32(next.NativeACK-previous.NativeACK) >= 0 &&
			int32(next.CanonicalOuter-previous.CanonicalOuter) >= 0
}

func (r *Route) Status() (RouteState, uint64, Boundary, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, r.generation, r.boundary, r.reason
}
