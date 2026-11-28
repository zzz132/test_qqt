package nativeupload

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"testing"
)

func TestSessionMACIndependentVectorAndRevocation(t *testing.T) {
	f := newFixture(t, 8)
	wire := f.chunk(t, 0)
	const expected = "c0397f90e27ab0d7c7e9c39cc6ff7818054ae68cecd44849d4b3a51a09991b53"
	if hex.EncodeToString(wire[len(wire)-TagSize:]) != expected {
		t.Fatal("independent Python HMAC vector mismatch")
	}
	if _, e := Decode(wire, f.scope, ClientToServer, nil); !errors.Is(e, ErrAuth) {
		t.Fatal("nil authenticator defaulted to trusted", e)
	}
	revoked := func(Direction, []byte, []byte) ([32]byte, error) { return [32]byte{}, ErrAuth }
	if _, e := Decode(wire, f.scope, ClientToServer, revoked); !errors.Is(e, ErrAuth) {
		t.Fatal(e)
	}
	old := append([]byte(nil), wire...)
	oldTag, _ := hex.DecodeString("4a8e28c359a0853abdef26c3f130be592f0fe21212e7eea3dff5cfb3dcbe5512")
	copy(old[len(old)-TagSize:], oldTag)
	if _, e := Decode(old, f.scope, ClientToServer, testMAC); !errors.Is(e, ErrAuth) {
		t.Fatal("old KDF/domain fallback accepted", e)
	}
	ack, e := f.a.Handle(t.Context(), f.scope, wire)
	if e != nil {
		t.Fatal(e)
	}
	ack.NativeDataComplete = true
	if _, e = f.a.EncodeAck(ack); !errors.Is(e, ErrProtocol) {
		t.Fatal("native proof flag serialized into ACK", e)
	}
}

func TestPrivateSessionValidatorDoesNotNeedClientSignerOrKeyGetter(t *testing.T) {
	f := newFixture(t, 8)
	pool, e := NewPool(2*1024*1024, 1)
	if e != nil {
		t.Fatal(e)
	}
	upChecks, downSigns := 0, 0
	verify := func(d Direction, h, b []byte, tag [32]byte) error {
		if d != ClientToServer {
			t.Fatal("wrong verification domain")
		}
		upChecks++
		return MACValidator(testMAC)(d, h, b, tag)
	}
	sign := func(d Direction, h, b []byte) ([32]byte, error) {
		if d != ServerToClient {
			t.Fatal("assembler requested client signing capability")
		}
		downSigns++
		return testMAC(d, h, b)
	}
	a, e := NewWithValidator(f.scope, f.begin, verify, sign, f.a.clock, &testSink{root: t.TempDir()}, pool)
	if e != nil {
		t.Fatal(e)
	}
	ack, e := a.Handle(t.Context(), f.scope, f.chunk(t, 0))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.EncodeAck(ack); e != nil {
		t.Fatal(e)
	}
	if upChecks != 2 || downSigns != 1 {
		t.Fatal(upChecks, downSigns)
	}
}

type shortRecoveryWriter struct{}

func (shortRecoveryWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestMissingArchiveHashAndRecoveryExportDoNotUpgradeOrRelease(t *testing.T) {
	f := newFixture(t, MaxChunk+8)
	last := f.chunk(t, 1)
	if _, e := f.a.Handle(t.Context(), f.scope, last); e != nil {
		t.Fatal(e)
	}
	used, count := f.pool.Usage()
	if _, e := f.a.ExportRecovery(shortRecoveryWriter{}); !errors.Is(e, io.ErrShortWrite) {
		t.Fatal(e)
	}
	var saved bytes.Buffer
	info, e := f.a.ExportRecovery(&saved)
	if e != nil || info.Pending != 1 || info.DurablePrefix != 0 {
		t.Fatal(info, e)
	}
	want := append(append([]byte(nil), f.begin...), last...)
	if !bytes.Equal(saved.Bytes(), want) {
		t.Fatal("short export consumed pending bytes")
	}
	if u, c := f.pool.Usage(); u != used || c != count {
		t.Fatal("unverified export released ownership")
	}
	if _, e = f.a.Handle(t.Context(), f.scope, f.finish(t)); !errors.Is(e, ErrMissing) {
		t.Fatal(e)
	}
	// Re-sign changed bytes with the legitimate test key and correct per-chunk
	// SHA, keeping the original whole-file declaration. Full-hash failure is real.
	frame, e := Decode(f.chunk(t, 0), f.scope, ClientToServer, testMAC)
	if e != nil {
		t.Fatal(e)
	}
	changed := append([]byte(nil), frame.Body...)
	changed[0] ^= 1
	bad := encodeTest(t, frame.Header, changed)
	if _, e = f.a.Handle(t.Context(), f.scope, bad); e != nil {
		t.Fatal(e)
	}
	if _, e = f.a.Handle(t.Context(), f.scope, f.finish(t)); !errors.Is(e, ErrConflict) {
		t.Fatal("whole-file hash mismatch passed finish", e)
	}
	if _, e = f.a.Handle(t.Context(), f.scope, f.finish(t)); !errors.Is(e, ErrConflict) {
		t.Fatal("finish reset sticky failure", e)
	}
}

func TestClosedRevisionCannotOverwriteOldArtifacts(t *testing.T) {
	f := newFixture(t, 8)
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 0)); e != nil {
		t.Fatal(e)
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.finish(t)); e != nil {
		t.Fatal(e)
	}
	f.a.Close(ErrClosed)
	other := f.scope
	other.Revision[0]++
	h := f.decl
	h.Scope = other
	begin := encodeTest(t, h, nil)
	if _, e := f.a.Handle(t.Context(), other, begin); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e := New(f.scope, f.begin, testMAC, f.a.clock, f.sink, f.pool); !errors.Is(e, ErrConflict) {
		t.Fatal("same immutable registration reopened", e)
	}
	// A separately approved revision uses its own caller-provided archive sink.
	newSink := &testSink{root: t.TempDir()}
	next, e := New(other, begin, testMAC, f.a.clock, newSink, f.pool)
	if e != nil {
		t.Fatal(e)
	}
	h.Kind = Chunk
	if _, e = next.Handle(context.Background(), other, encodeTest(t, h, f.payload)); e != nil {
		t.Fatal(e)
	}
	if f.sink.writes.Load() != 1 || newSink.writes.Load() != 1 {
		t.Fatal("revision overwrote or appended to original sink")
	}
}

type testPanicSink struct{ cause error }

func (s testPanicSink) Store(context.Context, Header, []byte, [32]byte) error { panic(s.cause) }

func TestSinkPanicCannotStrandAcceptedOwnedData(t *testing.T) {
	f := newFixture(t, 8)
	cause := errors.New("synthetic sink panic cause")
	f.a.sink = testPanicSink{cause: cause}
	wire := f.chunk(t, 0)
	ack, e := f.a.Handle(t.Context(), f.scope, wire)
	if !errors.Is(e, ErrSinkPanic) || !errors.Is(e, cause) || ack.Status != Pending || ack.NativeDataComplete {
		t.Fatal(ack, e)
	}
	var saved bytes.Buffer
	info, e := f.a.ExportRecovery(&saved)
	if e != nil || info.Pending != 1 || !errors.Is(info.FirstError, cause) || !bytes.Equal(saved.Bytes(), append(append([]byte(nil), f.begin...), wire...)) {
		t.Fatal("panic erased or stranded recovery", info, e)
	}
}
