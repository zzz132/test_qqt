package peer

import (
	"errors"
	"testing"
)

// This unit-test double counts calls while delegating to the existing fixture.
// It is not a production RestoreProof and supplies no native restoration evidence.
type webNetworkDGenerationProof struct {
	nativeRestoreFixture
	calls int
}

func (p *webNetworkDGenerationProof) VerifiedNativeBaseline(s Stream, cut Boundary) bool {
	p.calls++
	return p.nativeRestoreFixture.VerifiedNativeBaseline(s, cut)
}

// A failure may occur before either side has supplied the first boundary.
// Recovery must still require a nonzero canonical sequence generation.
func TestPeerRouteResumeRelayRequiresInitialSequenceGeneration(t *testing.T) {
	s := testStream()
	route, err := NewRoute(s)
	if err != nil {
		t.Fatal(err)
	}
	if err := route.Probe(s, 1); err != nil {
		t.Fatal(err)
	}
	if err := route.Fault(s, 1, "probe failed before prepare"); err != nil {
		t.Fatal(err)
	}
	state, generation, boundary, reason := route.Status()

	otherStream := s
	otherStream.UIN++
	otherStream.Identity[0]++
	other, err := NewRoute(otherStream)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Probe(otherStream, 9); err != nil {
		t.Fatal(err)
	}
	otherState, otherGeneration, otherBoundary, otherReason := other.Status()

	proof := &webNetworkDGenerationProof{nativeRestoreFixture: nativeRestoreFixture{true}}
	if err := route.ResumeRelay(s, 2, Boundary{}, 0, proof); !errors.Is(err, ErrBaseline) {
		t.Fatalf("zero sequence generation accepted before first prepare: %v", err)
	}
	if proof.calls != 0 {
		t.Fatalf("invalid generation reached restoration proof: calls=%d", proof.calls)
	}
	if gotState, gotGeneration, gotBoundary, gotReason := route.Status(); gotState != state ||
		gotGeneration != generation || gotBoundary != boundary || gotReason != reason {
		t.Fatalf("rejected recovery mutated route: state=%v generation=%d boundary=%+v reason=%q",
			gotState, gotGeneration, gotBoundary, gotReason)
	}
	if route.AcceptGeneration(s, 1) || route.AcceptGeneration(s, 2) {
		t.Fatal("rejected recovery re-enabled data")
	}

	// Advancing the route generation does not require advancing the canonical
	// sequence generation of the retained stream.
	cut := Boundary{SequenceGeneration: 1}
	if err := route.ResumeRelay(s, 2, cut, 0, proof); err != nil {
		t.Fatalf("valid initial generation rejected: %v", err)
	}
	if proof.calls != 1 {
		t.Fatalf("valid boundary proof calls=%d", proof.calls)
	}
	if gotState, gotGeneration, gotBoundary, gotReason := route.Status(); gotState != Relay ||
		gotGeneration != 2 || gotBoundary != cut || gotReason != "" {
		t.Fatalf("valid recovery did not preserve the boundary: state=%v generation=%d boundary=%+v reason=%q",
			gotState, gotGeneration, gotBoundary, gotReason)
	}
	if route.AcceptGeneration(s, 1) || !route.AcceptGeneration(s, 2) {
		t.Fatal("valid recovery did not retire the old route generation")
	}
	if gotState, gotGeneration, gotBoundary, gotReason := other.Status(); gotState != otherState ||
		gotGeneration != otherGeneration || gotBoundary != otherBoundary || gotReason != otherReason {
		t.Fatalf("unrelated receiver changed: state=%v generation=%d boundary=%+v reason=%q",
			gotState, gotGeneration, gotBoundary, gotReason)
	}
}
