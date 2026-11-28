package peer

import (
	"errors"
	"testing"
)

// Test-only proof. Production deliberately has no fake coordinate snapshot.
type nativeRestoreFixture struct{ valid bool }

func (p nativeRestoreFixture) VerifiedNativeBaseline(Stream, Boundary) bool { return p.valid }

func TestPeerRouteBilateralBoundaryAndRecoveryGates(t *testing.T) {
	s := testStream()
	route, _ := NewRoute(s)
	cut := Boundary{Instance: 50, NativePacket: 60, NativeACK: 40, CanonicalOuter: 100, SequenceGeneration: 1}
	if err := route.Probe(s, 1); err != nil {
		t.Fatal(err)
	}
	for _, proof := range []RestoreProof{nil, nativeRestoreFixture{false}} {
		if err := route.Prepare(s, 1, 0, cut, 50, proof); !errors.Is(err, ErrBaseline) {
			t.Fatal(err)
		}
	}
	if err := route.Prepare(s, 1, 0, cut, 49, nativeRestoreFixture{true}); !errors.Is(err, ErrBaseline) {
		t.Fatal("audit gap ignored", err)
	}
	if err := route.Prepare(s, 1, 0, cut, 50, nativeRestoreFixture{true}); err != nil {
		t.Fatal(err)
	}
	if state, _, _, _ := route.Status(); state != Probing {
		t.Fatal("one-sided prepare", state)
	}
	changed := cut
	changed.NativeACK++
	if err := route.Prepare(s, 1, 1, changed, 50, nativeRestoreFixture{true}); !errors.Is(err, ErrConflict) {
		t.Fatal("different boundary accepted", err)
	}
	if err := route.Prepare(s, 1, 1, cut, 50, nativeRestoreFixture{true}); err != nil {
		t.Fatal(err)
	}
	if err := route.Commit(s, 1, 0, cut); err != nil {
		t.Fatal(err)
	}
	if state, _, _, _ := route.Status(); state != Ready {
		t.Fatal("one-sided commit", state)
	}
	if err := route.Commit(s, 1, 1, cut); err != nil {
		t.Fatal(err)
	}
	if state, _, _, _ := route.Status(); state != Direct {
		t.Fatal(state)
	}
	if err := route.Fault(s, 1, "NAT endpoint changed"); err != nil {
		t.Fatal(err)
	}
	if route.AcceptGeneration(s, 1) {
		t.Fatal("recovering route revived by late data")
	}
	if err := route.ResumeRelay(s, 2, cut, 50, nil); !errors.Is(err, ErrBaseline) {
		t.Fatal("missing receiver allowed", err)
	}
	for _, field := range []string{"outer", "native", "ack", "sequence"} {
		changed = cut
		switch field {
		case "outer":
			changed.CanonicalOuter = 99
			changed.SequenceGeneration = 2
		case "native":
			changed.NativePacket--
		case "ack":
			changed.NativeACK--
		case "sequence":
			changed.SequenceGeneration = 0
		}
		if err := route.ResumeRelay(s, 2, changed, 50, nativeRestoreFixture{true}); !errors.Is(err, ErrBaseline) {
			t.Fatal(field, err)
		}
	}
	if err := route.ResumeRelay(s, 2, cut, 50, nativeRestoreFixture{true}); err != nil {
		t.Fatal(err)
	}
	if state, gen, actual, reason := route.Status(); state != Relay || gen != 2 || actual != cut || reason != "" {
		t.Fatal(state, gen, actual, reason)
	}
	if route.AcceptGeneration(s, 1) || !route.AcceptGeneration(s, 2) {
		t.Fatal("old generation accepted")
	}
}

func TestPeerRouteIndependentPeerAndNewReceiverRequireBaseline(t *testing.T) {
	s := testStream()
	first, _ := NewRoute(s)
	other := s
	other.UIN++
	other.Identity[0]++
	second, _ := NewRoute(other)
	first.Probe(s, 7)
	second.Probe(other, 8)
	if err := first.Fault(s, 7, "socket recreated"); err != nil {
		t.Fatal(err)
	}
	if state, generation, _, reason := second.Status(); state != Probing || generation != 8 || reason != "" {
		t.Fatal("healthy peer changed", state, generation, reason)
	}
	for _, reason := range []string{"host migration", "reconnect", "stage change", "socket recreation"} {
		fresh := s
		fresh.Epoch++
		if err := first.ResumeRelay(fresh, 9, Boundary{}, 0, nativeRestoreFixture{true}); !errors.Is(err, ErrBinding) {
			t.Fatal(reason, err)
		}
	}
}
