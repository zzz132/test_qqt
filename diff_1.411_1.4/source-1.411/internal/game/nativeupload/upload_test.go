package nativeupload

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func testScope() Scope {
	return Scope{UIN: 10001, Session: [16]byte{1}, ConnectionGeneration: 3, GameID: 11, StageGameID: 12, MapID: 1601, StageEpoch: 4, Source: [16]byte{2}, SourceEpoch: 7, Stream: [16]byte{3}, Revision: [16]byte{4}, Perspective: [16]byte{5}, NativeEpoch: 99, NativeGameID: 23, NativeMapID: 1601, ItemSeed: 81, PlayerID: 1}
}
func testMAC(direction Direction, h, b []byte) ([32]byte, error) {
	var tag [32]byte
	domain := "QQTang native archive upload command v1\x00"
	if direction == ServerToClient {
		domain = "QQTang native archive upload notice v1\x00"
	} else if direction != ClientToServer {
		return tag, ErrAuth
	}
	mac := hmac.New(sha256.New, bytes.Repeat([]byte{0xa5}, 32))
	mac.Write([]byte(domain))
	identity := testScope().Session
	mac.Write(identity[:])
	mac.Write(h)
	mac.Write(b)
	copy(tag[:], mac.Sum(nil))
	return tag, nil
}
func encodeTest(t *testing.T, h Header, b []byte) []byte {
	t.Helper()
	w, e := Encode(h, b, ClientToServer, testMAC)
	if e != nil {
		t.Fatal(e)
	}
	return w
}

type testSink struct {
	root           string
	writes         atomic.Int32
	enter, release chan struct{}
	once           sync.Once
	failure        error
	mutate         bool
}

func (s *testSink) Store(ctx context.Context, h Header, b []byte, tag [32]byte) error {
	if s.enter != nil {
		s.once.Do(func() { close(s.enter); <-s.release })
	}
	if s.mutate {
		b[0] ^= 1
	}
	if s.failure != nil {
		return s.failure
	}
	header := headerBytes(h)
	raw := append(append(append([]byte(nil), header[:]...), b...), tag[:]...)
	path := filepath.Join(s.root, string(rune('a'+h.Index))+".chunk")
	if old, e := os.ReadFile(path); e == nil {
		if !bytes.Equal(old, raw) {
			return ErrConflict
		}
		return nil
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	e = writeAll(f, raw)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	actual, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	if !bytes.Equal(actual, raw) {
		return ErrConflict
	}
	s.writes.Add(1)
	return nil
}

type fixture struct {
	a       *Assembler
	scope   Scope
	decl    Header
	begin   []byte
	payload []byte
	sink    *testSink
	now     atomic.Int64
	pool    *Pool
}

func newFixture(t *testing.T, n int) *fixture {
	t.Helper()
	f := &fixture{scope: testScope(), payload: bytes.Repeat([]byte{0x79}, n), sink: &testSink{root: t.TempDir()}}
	f.now.Store(time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC).UnixNano())
	f.decl = Header{Kind: Begin, Scope: f.scope, ChunkSize: MaxChunk, Count: uint32((n + MaxChunk - 1) / MaxChunk), Total: uint64(n), Digest: sha256.Sum256(f.payload)}
	f.begin = encodeTest(t, f.decl, nil)
	var e error
	f.pool, e = NewPool(8*1024*1024, 3)
	if e != nil {
		t.Fatal(e)
	}
	f.a, e = New(f.scope, f.begin, testMAC, func() time.Time { return time.Unix(0, f.now.Load()) }, f.sink, f.pool)
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func (f *fixture) chunk(t *testing.T, index uint32) []byte {
	t.Helper()
	h := f.decl
	h.Kind = Chunk
	h.Index = index
	start := int(index) * MaxChunk
	end := min(start+MaxChunk, len(f.payload))
	return encodeTest(t, h, f.payload[start:end])
}
func (f *fixture) finish(t *testing.T) []byte {
	h := f.decl
	h.Kind = Finish
	h.Index = h.Count
	return encodeTest(t, h, nil)
}

func TestArchiveReorderDuplicateAndAuthenticatedAck(t *testing.T) {
	f := newFixture(t, 2*MaxChunk+4097)
	if _, e := f.a.EncodeAck(Ack{Status: ArchiveReceived, Index: f.decl.Count, Digest: f.decl.Digest}); !errors.Is(e, ErrProtocol) {
		t.Fatal("forged finish ACK", e)
	}
	last := f.chunk(t, 2)
	original := append([]byte(nil), last...)
	for range 2 {
		ack, e := f.a.Handle(t.Context(), f.scope, last)
		if e != nil || ack.Status != Pending || f.sink.writes.Load() != 0 {
			t.Fatal(ack, e)
		}
	}
	last[HeaderSize] ^= 1 // accepted bytes must be owned, not aliased to ingress
	for _, i := range []uint32{0, 1} {
		if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, i)); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			missing, e := f.a.Handle(t.Context(), f.scope, f.finish(t))
			if !errors.Is(e, ErrMissing) || missing.Next != 1 {
				t.Fatal(missing, e)
			}
			wire, e := f.a.EncodeAck(missing)
			if e != nil {
				t.Fatal(e)
			}
			decoded, e := Decode(wire, f.scope, ServerToClient, testMAC)
			if e != nil || decoded.Header.Next != 1 || decoded.Header.Status != Pending {
				t.Fatal("durable-prefix NACK lost on wire", decoded, e)
			}
		}
	}
	ack, e := f.a.Handle(t.Context(), f.scope, f.finish(t))
	if e != nil || ack.Status != ArchiveReceived || ack.NativeDataComplete {
		t.Fatal(ack, e)
	}
	wire, e := f.a.EncodeAck(ack)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Decode(wire, f.scope, ClientToServer, testMAC); !errors.Is(e, ErrAuth) {
		t.Fatal("ACK reflected into request domain", e)
	}
	if decoded, e := Decode(wire, f.scope, ServerToClient, testMAC); e != nil || decoded.Header.Status != ArchiveReceived {
		t.Fatal(decoded, e)
	}
	if ack, e = f.a.Handle(t.Context(), f.scope, original); e != nil || ack.Status != Durable || f.sink.writes.Load() != 3 {
		t.Fatal("retry wrote again", ack, e)
	}
	var got []byte
	for i := uint32(0); i < f.decl.Count; i++ {
		raw, e := os.ReadFile(filepath.Join(f.sink.root, string(rune('a'+i))+".chunk"))
		if e != nil {
			t.Fatal(e)
		}
		frame, e := Decode(raw, f.scope, ClientToServer, testMAC)
		if e != nil {
			t.Fatal(e)
		}
		got = append(got, frame.Body...)
	}
	if !bytes.Equal(got, f.payload) {
		t.Fatal("reorder changed source archive bytes")
	}
}

func TestAuthenticatedConflictStickyButBadMACDoesNotPoison(t *testing.T) {
	for _, hashLie := range []bool{false, true} {
		f := newFixture(t, MaxChunk+20)
		first := f.chunk(t, 0)
		if _, e := f.a.Handle(t.Context(), f.scope, first); e != nil {
			t.Fatal(e)
		}
		changed := append([]byte(nil), first...)
		changed[HeaderSize] ^= 1
		if !hashLie {
			d := sha256.Sum256(changed[HeaderSize : len(changed)-TagSize])
			copy(changed[176:208], d[:])
		}
		tag, _ := testMAC(ClientToServer, changed[:HeaderSize], changed[HeaderSize:len(changed)-TagSize])
		copy(changed[len(changed)-TagSize:], tag[:])
		if _, e := f.a.Handle(t.Context(), f.scope, changed); !errors.Is(e, ErrConflict) {
			t.Fatal(e)
		}
		if _, e := f.a.Handle(t.Context(), f.scope, first); !errors.Is(e, ErrConflict) {
			t.Fatal("conflict washed away", e)
		}
		old, _ := os.ReadFile(filepath.Join(f.sink.root, "a.chunk"))
		if !bytes.Equal(old, first) {
			t.Fatal("immutable stored chunk overwritten")
		}
	}
	f := newFixture(t, 8)
	wire := f.chunk(t, 0)
	bad := append([]byte(nil), wire...)
	bad[len(bad)-1] ^= 1
	if _, e := f.a.Handle(t.Context(), f.scope, bad); !errors.Is(e, ErrAuth) {
		t.Fatal(e)
	}
	if _, e := f.a.Handle(t.Context(), f.scope, wire); e != nil {
		t.Fatal(e)
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.finish(t)); e != nil {
		t.Fatal("unauthenticated packet poisoned valid stream", e)
	}
}

type countedReader struct {
	r io.Reader
	n int
}

func (r *countedReader) Read(b []byte) (int, error) { n, e := r.r.Read(b); r.n += n; return n, e }
func TestHeaderLimitsBeforeBodyReadOrMAC(t *testing.T) {
	f := newFixture(t, 8)
	for _, change := range []func([]byte){
		func(b []byte) { binary.BigEndian.PutUint32(b[8:12], ^uint32(0)) },
		func(b []byte) { binary.BigEndian.PutUint64(b[168:176], ^uint64(0)) },
		func(b []byte) { binary.BigEndian.PutUint32(b[160:164], MaxChunks+1) },
		func(b []byte) { binary.BigEndian.PutUint32(b[164:168], MaxChunk+1) },
		func(b []byte) { b[6] = 1 }, // no compression supported, no inflater invoked
		func(b []byte) { clear(b[16:32]) },
	} {
		header := append([]byte(nil), f.begin[:HeaderSize]...)
		change(header)
		reader := &countedReader{r: bytes.NewReader(append(header, bytes.Repeat([]byte{9}, MaxChunk)...))}
		called := false
		mac := func(d Direction, h, b []byte) ([32]byte, error) { called = true; return testMAC(d, h, b) }
		if _, e := ReadFrame(reader, make([]byte, MaxFrame), f.scope, ClientToServer, mac); e == nil || reader.n != HeaderSize || called {
			t.Fatal("oversized declaration reached body/auth", reader.n, called, e)
		}
	}
}

func TestScopeSeparationMissingPiecesAndIndependentEndKinds(t *testing.T) {
	f := newFixture(t, 5*MaxChunk+8)
	for _, change := range []func(*Scope){func(s *Scope) { s.UIN++ }, func(s *Scope) { s.Session[0]++ }, func(s *Scope) { s.ConnectionGeneration++ }, func(s *Scope) { s.StageGameID++ }, func(s *Scope) { s.StageEpoch++ }, func(s *Scope) { s.Source[0]++ }, func(s *Scope) { s.Revision[0]++ }, func(s *Scope) { s.NativeEpoch++ }} {
		other := f.scope
		change(&other)
		h := f.decl
		h.Scope = other
		h.Kind = Chunk
		wire := encodeTest(t, h, f.payload[:MaxChunk])
		if _, e := f.a.Handle(t.Context(), f.scope, wire); !errors.Is(e, ErrScope) {
			t.Fatal(e)
		}
		if _, e := f.a.Handle(t.Context(), other, wire); !errors.Is(e, ErrScope) {
			t.Fatal("new context silently relabelled old owner", e)
		}
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 4)); !errors.Is(e, ErrWindow) {
		t.Fatal(e)
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.finish(t)); !errors.Is(e, ErrMissing) {
		t.Fatal(e)
	}
	for _, kind := range []Kind{SourceEnd, ApplyEnd} {
		h := f.decl
		h.Kind = kind
		wire := encodeTest(t, h, []byte("unverified opaque end"))
		frame, e := Decode(wire, f.scope, ClientToServer, testMAC)
		if e != nil || frame.Header.Kind != kind {
			t.Fatal(e)
		}
		if _, e = f.a.Handle(t.Context(), f.scope, wire); !errors.Is(e, ErrEvidence) {
			t.Fatal("tail assertion became proof", e)
		}
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 0)); e != nil {
		t.Fatal("unrelated scope/end rejection poisoned valid input", e)
	}
	f.a.Close(ErrClosed)
	other := f.scope
	other.Revision[0]++
	if _, e := f.a.Handle(t.Context(), other, f.begin); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 1)); !errors.Is(e, ErrClosed) {
		t.Fatal("closed stream reopened", e)
	}
}

func TestExactRetainedBudgetAndRefusalBeforeLargeAllocation(t *testing.T) {
	f := newFixture(t, 8)
	fixed := int64(unsafe.Sizeof(Pool{}))
	pool, e := NewPool(fixed+2*OwnedBytes()-1, 2)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = New(f.scope, f.begin, testMAC, time.Now, f.sink, pool); e != nil {
		t.Fatal(e)
	}
	used, count := pool.Usage()
	if used != fixed+OwnedBytes() || count != 1 || OwnedBytes() <= Window*MaxChunk+MaxChunk {
		t.Fatal("payload-only accounting", used, count, OwnedBytes())
	}
	other := f.scope
	other.Stream[0]++
	h := f.decl
	h.Scope = other
	wire := encodeTest(t, h, nil)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 100 {
		if _, e = New(other, wire, testMAC, time.Now, f.sink, pool); !errors.Is(e, ErrLimit) {
			t.Fatal(e)
		}
	}
	runtime.ReadMemStats(&after)
	if after.TotalAlloc-before.TotalAlloc > 100*8192 {
		t.Fatal("rejected reservations allocated large backing", after.TotalAlloc-before.TotalAlloc)
	}
	if now, n := pool.Usage(); now != used || n != count {
		t.Fatal("rejected input changed ownership", now, n)
	}
	if _, e = New(f.scope, f.begin, testMAC, time.Now, f.sink, pool); !errors.Is(e, ErrConflict) {
		t.Fatal("second assembler owned same stream", e)
	}
	t.Logf("accounted pool=%d assembler=%d reorder=%d hash-reserve=1024; ingress/serialized-ACK/sink/crypto-GC are separate caller domains", fixed, OwnedBytes(), Window*MaxChunk)
}

func TestSlowSinkCancellationAndExactRecovery(t *testing.T) {
	f := newFixture(t, MaxChunk+8)
	f.sink.enter = make(chan struct{})
	f.sink.release = make(chan struct{})
	f.sink.failure = errors.New("actual synthetic sink failure")
	f.sink.mutate = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	wire := f.chunk(t, 0)
	original := append([]byte(nil), wire...)
	done := make(chan error, 1)
	go func() { _, e := f.a.Handle(ctx, f.scope, wire); done <- e }()
	select {
	case <-f.sink.enter:
	case <-time.After(time.Second):
		t.Fatal("sink not entered")
	}
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 1)); !errors.Is(e, ErrBusy) {
		t.Fatal("slow sink did not reject new input promptly", e)
	}
	if _, e := f.a.ExportRecovery(io.Discard); !errors.Is(e, ErrBusy) {
		t.Fatal(e)
	}
	cancel()
	f.a.Close(context.Canceled)
	wire[HeaderSize] ^= 1
	close(f.sink.release)
	if e := <-done; e == nil {
		t.Fatal("failed write acknowledged")
	}
	var recovery bytes.Buffer
	info, e := f.a.ExportRecovery(&recovery)
	if e != nil || info.Pending != 1 || info.DurablePrefix != 0 || !errors.Is(info.FirstError, context.Canceled) {
		t.Fatal(info, e)
	}
	want := append(append([]byte(nil), f.begin...), original...)
	if !bytes.Equal(recovery.Bytes(), want) {
		t.Fatal("failed sink/caller mutation erased owned recovery input")
	}
	if _, e = f.a.Handle(t.Context(), f.scope, original); e == nil {
		t.Fatal("closed failure upgraded")
	}
}

func TestExpiryDoesNotExtendOnRetry(t *testing.T) {
	f := newFixture(t, 8)
	f.now.Add(int64(10 * time.Minute))
	if _, e := f.a.Handle(t.Context(), f.scope, f.chunk(t, 0)); !errors.Is(e, ErrClosed) {
		t.Fatal(e)
	}
	if f.sink.writes.Load() != 0 {
		t.Fatal("expired input written")
	}
}
