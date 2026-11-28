package peer

import (
	"errors"
	"testing"
)

func qqt2ReprobedRoute(t *testing.T, cut Boundary) (*Route, Stream) {
	t.Helper()
	s := testStream()
	r, err := NewRoute(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Probe(s, 1); err != nil {
		t.Fatal(err)
	}
	// Only the test has a proof. This does not supply production restoration.
	for side := range 2 {
		if err = r.Prepare(s, 1, side, cut, cut.Instance, nativeRestoreFixture{true}); err != nil {
			t.Fatal(err)
		}
	}
	for side := range 2 {
		if err = r.Commit(s, 1, side, cut); err != nil {
			t.Fatal(err)
		}
	}
	if err = r.Fault(s, 1, "test link interrupted"); err != nil {
		t.Fatal(err)
	}
	if err = r.ResumeRelay(s, 2, cut, cut.Instance, nativeRestoreFixture{true}); err != nil {
		t.Fatal(err)
	}
	if err = r.Probe(s, 3); err != nil {
		t.Fatal(err)
	}
	return r, s
}

func TestPeerRouteQQT2ReprobeCannotRollbackReceiverBoundary(t *testing.T) {
	cut := Boundary{Instance: 50, NativePacket: 60, NativeACK: 40, CanonicalOuter: 100, SequenceGeneration: 9}
	for _, field := range []string{"instance", "native_packet", "native_ack", "canonical_outer", "sequence_generation", "zero_sequence_generation", "ambiguous_half_range"} {
		t.Run(field, func(t *testing.T) {
			r, s := qqt2ReprobedRoute(t, cut)
			stale := cut
			switch field {
			case "instance":
				stale.Instance--
			case "native_packet":
				stale.NativePacket--
			case "native_ack":
				stale.NativeACK--
			case "canonical_outer":
				stale.CanonicalOuter--
			case "sequence_generation":
				stale.SequenceGeneration--
			case "zero_sequence_generation":
				stale.SequenceGeneration = 0
			case "ambiguous_half_range":
				stale.CanonicalOuter += 1 << 31
			}
			if err := r.Prepare(s, 3, 0, stale, cut.Instance, nativeRestoreFixture{true}); !errors.Is(err, ErrBaseline) {
				t.Fatalf("reprobe accepted backward %s boundary: %v", field, err)
			}
			if state, generation, actual, _ := r.Status(); state != Probing || generation != 3 || actual != cut {
				t.Fatalf("rejected preparation changed route: %v %d %+v", state, generation, actual)
			}
			for side := range 2 {
				if err := r.Prepare(s, 3, side, cut, cut.Instance, nativeRestoreFixture{true}); err != nil {
					t.Fatalf("valid retained boundary rejected: %v", err)
				}
			}
		})
	}
}

func TestPeerRouteQQT2InitialBoundaryAndCounterWrap(t *testing.T) {
	// An initial native receiver may already have high DWORD counters. Once
	// retained, ordinary modulo-32-bit forward wrap must remain possible.
	cut := Boundary{Instance: 50, NativePacket: 0xfffffffd, NativeACK: 0xfffffffc, CanonicalOuter: 0xfffffffe, SequenceGeneration: 9}
	r, s := qqt2ReprobedRoute(t, cut)
	next := Boundary{Instance: 55, NativePacket: 2, NativeACK: 1, CanonicalOuter: 3, SequenceGeneration: 9}
	for side := range 2 {
		if err := r.Prepare(s, 3, side, next, next.Instance, nativeRestoreFixture{true}); err != nil {
			t.Fatal("forward wrap rejected", err)
		}
	}
	if err := r.Commit(s, 3, 0, next); err != nil {
		t.Fatal(err)
	}
	if state, _, _, _ := r.Status(); state != Ready {
		t.Fatal("one-sided commit changed route", state)
	}
	if err := r.Commit(s, 3, 1, next); err != nil {
		t.Fatal(err)
	}
	if err := r.Fault(s, 3, "test after wrap"); err != nil {
		t.Fatal(err)
	}
	next.Instance++
	next.NativePacket++
	next.NativeACK++
	next.CanonicalOuter++
	if err := r.ResumeRelay(s, 4, next, next.Instance, nativeRestoreFixture{true}); err != nil {
		t.Fatal("forward recovery rejected", err)
	}
}

func TestPeerRouteQQT2UnnegotiatedGenerationIsNotAccepted(t *testing.T) {
	s := testStream()
	r, err := NewRoute(s)
	if err != nil {
		t.Fatal(err)
	}
	if r.AcceptGeneration(s, 0) {
		t.Fatal("generation zero accepted before any negotiation")
	}
	if err := r.Fault(s, 0, "unnegotiated input"); !errors.Is(err, ErrBinding) {
		t.Fatalf("unnegotiated fault changed route: %v", err)
	}
	if state, generation, _, _ := r.Status(); state != Relay || generation != 0 {
		t.Fatal("fresh relay changed", state, generation)
	}
}
