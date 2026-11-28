package nativeupload

import (
	"context"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"sync"
	"time"
	"unsafe"
)

// Pool is accounting only, with no workers, run registry or filesystem owner.
// A caller must reserve its ENTIRE limit from the existing owner budget. Slots
// include completed retry state for this finite registration lifetime; there is
// deliberately no unsafe release/reset of pending or immutable stream keys.
type Pool struct {
	mu          sync.Mutex
	limit, used int64
	max, count  int
	keys        [64]Scope
}

func NewPool(limit int64, maxStreams int) (*Pool, error) {
	fixed := int64(unsafe.Sizeof(Pool{}))
	if maxStreams < 1 || maxStreams > 64 || limit < fixed || limit > 8*1024*1024 {
		return nil, ErrLimit
	}
	return &Pool{limit: limit, used: fixed, max: maxStreams}, nil
}

func (p *Pool) reserve(scope Scope, bytes int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := 0; i < p.count; i++ {
		if p.keys[i] == scope {
			return ErrConflict
		}
	}
	if bytes < 0 || p.count == p.max || bytes > p.limit-p.used {
		return ErrLimit
	}
	p.keys[p.count] = scope
	p.count++
	p.used += bytes
	return nil
}

func (p *Pool) Usage() (int64, int) { p.mu.Lock(); defer p.mu.Unlock(); return p.used, p.count }

// Store must return nil ONLY after the caller's existing archive sink has
// durably persisted and verified these exact bytes. Queue admission is Pending,
// not a durable receipt. Body is borrowed only during this call; no retention.
// The adapter must enforce the SAME 512MiB root reservation, not a new directory.
type Sink interface {
	Store(context.Context, Header, []byte, [32]byte) error
}

type fingerprint struct {
	digest        [32]byte
	length        uint32
	seen, durable bool
}
type slot struct {
	header Header
	tag    [32]byte
	used   bool
}

type Assembler struct {
	mu                     sync.Mutex
	declaration            Header
	declarationTag         [32]byte
	mac                    MAC
	verify                 Validator
	clock                  func() time.Time
	expires                time.Time
	sink                   Sink
	pool                   *Pool
	backing                []byte
	facts                  [MaxChunks]fingerprint
	slots                  [Window]slot
	storeScratch           [MaxChunk]byte
	rolling                hash.Hash
	next                   uint32
	busy, closed, finished bool
	first                  error
}

// OwnedBytes includes metadata, all retry fingerprints, reorder backing,
// pending ACKs, fixed sink-copy scratch and conservative SHA state reserve.
// The caller separately owns its bounded ingress buffer, callback closures,
// sink, Go allocator/GC, stacks and crypto transient allocations; this is not RSS.
func OwnedBytes() int64 { return int64(unsafe.Sizeof(Assembler{})) + Window*MaxChunk + 1024 }

func New(scope Scope, begin []byte, mac MAC, clock func() time.Time, sink Sink, pool *Pool) (*Assembler, error) {
	return NewWithValidator(scope, begin, MACValidator(mac), mac, clock, sink, pool)
}

func NewWithValidator(scope Scope, begin []byte, verify Validator, signAck MAC, clock func() time.Time, sink Sink, pool *Pool) (*Assembler, error) {
	f, err := DecodeWithValidator(begin, scope, ClientToServer, verify)
	if err != nil {
		return nil, err
	}
	if f.Header.Kind != Begin || clock == nil || sink == nil || pool == nil {
		return nil, ErrProtocol
	}
	if signAck == nil {
		return nil, ErrAuth
	}
	if err = pool.reserve(scope, OwnedBytes()); err != nil {
		return nil, err
	}
	var tag [32]byte
	copy(tag[:], begin[len(begin)-TagSize:])
	return &Assembler{declaration: f.Header, declarationTag: tag, mac: signAck, verify: verify, clock: clock, expires: clock().Add(10 * time.Minute), sink: sink, pool: pool, backing: make([]byte, Window*MaxChunk), rolling: sha256.New()}, nil
}

type Ack struct {
	Status             Status
	Index, Next        uint32
	Digest             [32]byte
	NativeDataComplete bool
}

func (a *Assembler) fail(err error) {
	if a.first == nil {
		a.first = err
	}
	a.closed = true
}
func sameDeclaration(x, y Header) bool {
	return x.Scope == y.Scope && x.Count == y.Count && x.ChunkSize == y.ChunkSize && x.Total == y.Total
}

// Handle never holds its state mutex during sink IO. A concurrent input sees
// Busy and is explicitly not accepted; no extra worker or unbounded queue exists.
func (a *Assembler) Handle(ctx context.Context, current Scope, wire []byte) (Ack, error) {
	if err := ctx.Err(); err != nil {
		return Ack{}, err
	}
	if current != a.declaration.Scope {
		return Ack{}, ErrScope
	}
	f, err := DecodeWithValidator(wire, current, ClientToServer, a.verify)
	if err != nil {
		if err == ErrConflict {
			a.mu.Lock()
			a.fail(err)
			a.mu.Unlock()
		}
		return Ack{}, err
	}
	h := f.Header
	a.mu.Lock()
	if a.busy {
		next := a.next
		a.mu.Unlock()
		return Ack{Status: Retry, Index: h.Index, Next: next, Digest: h.Digest}, ErrBusy
	}
	if !a.clock().Before(a.expires) {
		a.fail(ErrClosed)
	}
	if a.closed {
		err := a.first
		if err == nil {
			err = ErrClosed
		}
		next := a.next
		a.mu.Unlock()
		return Ack{Status: ClosedStatus, Next: next}, err
	}
	if !sameDeclaration(h, a.declaration) {
		a.fail(ErrConflict)
		a.mu.Unlock()
		return Ack{Status: ConflictStatus}, ErrConflict
	}
	if h.Kind == SourceEnd || h.Kind == ApplyEnd {
		a.mu.Unlock()
		return Ack{}, ErrEvidence
	} // exact decoded evidence remains caller-owned; not accepted/ACKed
	if h.Kind == Begin {
		if h.Digest != a.declaration.Digest {
			a.fail(ErrConflict)
			a.mu.Unlock()
			return Ack{}, ErrConflict
		}
		next := a.next
		a.mu.Unlock()
		return Ack{Status: Pending, Next: next, Digest: a.declaration.Digest}, nil
	}
	if h.Kind == Finish {
		if h.Digest != a.declaration.Digest {
			a.fail(ErrConflict)
			a.mu.Unlock()
			return Ack{}, ErrConflict
		}
		if a.next != h.Count {
			next := a.next
			a.mu.Unlock()
			return Ack{Status: Pending, Index: h.Count, Next: next, Digest: a.declaration.Digest}, ErrMissing
		}
		var actual [32]byte
		copy(actual[:], a.rolling.Sum(nil))
		if actual != h.Digest {
			a.fail(ErrConflict)
			a.mu.Unlock()
			return Ack{}, ErrConflict
		}
		a.finished = true
		a.mu.Unlock()
		return Ack{Status: ArchiveReceived, Index: h.Count, Next: h.Count, Digest: actual}, nil
	}
	if h.Kind != Chunk {
		a.mu.Unlock()
		return Ack{}, ErrProtocol
	}
	previous := a.facts[h.Index]
	if previous.seen {
		if previous.digest != h.Digest || previous.length != h.BodyLength {
			a.fail(ErrConflict)
			a.mu.Unlock()
			return Ack{Status: ConflictStatus}, ErrConflict
		}
		status := Pending
		if previous.durable {
			status = Durable
		}
		next := a.next
		a.mu.Unlock()
		return Ack{Status: status, Index: h.Index, Next: next, Digest: h.Digest}, nil
	}
	if a.finished {
		a.mu.Unlock()
		return Ack{}, ErrClosed
	}
	if h.Index < a.next || uint64(h.Index) >= uint64(a.next)+Window {
		next := a.next
		a.mu.Unlock()
		return Ack{Status: Retry, Index: h.Index, Next: next, Digest: h.Digest}, ErrWindow
	}
	i := int(h.Index % Window)
	if a.slots[i].used {
		a.fail(ErrConflict)
		a.mu.Unlock()
		return Ack{}, ErrConflict
	}
	copy(a.backing[i*MaxChunk:i*MaxChunk+len(f.Body)], f.Body)
	var tag [32]byte
	copy(tag[:], wire[len(wire)-TagSize:])
	a.slots[i] = slot{header: h, tag: tag, used: true}
	a.facts[h.Index] = fingerprint{digest: h.Digest, length: h.BodyLength, seen: true}
	a.busy = true
	for a.next < h.Count && a.slots[a.next%Window].used {
		s := a.slots[a.next%Window]
		n := int(s.header.BodyLength)
		start := int(a.next%Window) * MaxChunk
		copy(a.storeScratch[:n], a.backing[start:start+n])
		a.mu.Unlock()
		err = storeSafely(a.sink, ctx, s.header, a.storeScratch[:n:n], s.tag)
		if err == nil && sha256.Sum256(a.storeScratch[:n]) != s.header.Digest {
			err = ErrConflict
		}
		if err == nil {
			err = ctx.Err()
		}
		a.mu.Lock()
		if err == nil && !a.clock().Before(a.expires) {
			err = ErrClosed
		}
		if err != nil {
			a.fail(err)
			a.busy = false
			next := a.next
			a.mu.Unlock()
			return Ack{Status: Pending, Index: h.Index, Next: next, Digest: h.Digest}, err
		}
		// Source-byte order only, never original native application order.
		a.rolling.Write(a.backing[start : start+n])
		clear(a.backing[start : start+n])
		a.slots[a.next%Window] = slot{}
		a.facts[a.next].durable = true
		a.next++
		if a.closed {
			break
		}
	}
	a.busy = false
	status := Pending
	if a.facts[h.Index].durable {
		status = Durable
	}
	next := a.next
	a.mu.Unlock()
	return Ack{Status: status, Index: h.Index, Next: next, Digest: h.Digest}, nil
}

func (a *Assembler) Close(reason error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if reason == nil {
		reason = ErrClosed
	}
	a.fail(reason)
}

// ExportRecovery never releases ownership or produces a durable/native ACK.
// It streams the declaration and accepted not-yet-durable exact wire chunks.
// A failed sink may already have persisted some bytes; those chunks stay here
// for the caller's idempotent durable sink, with the original scope/digests.
type Recovery struct {
	Scope                  Scope
	DurablePrefix, Pending uint32
	FirstError             error
}

func (a *Assembler) ExportRecovery(w io.Writer) (Recovery, error) {
	a.mu.Lock()
	if a.busy {
		a.mu.Unlock()
		return Recovery{}, ErrBusy
	}
	a.busy = true
	next, count := a.next, a.declaration.Count
	header := headerBytes(a.declaration)
	info := Recovery{Scope: a.declaration.Scope, DurablePrefix: next, FirstError: a.first}
	for _, s := range a.slots {
		if s.used {
			info.Pending++
		}
	}
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.busy = false; a.mu.Unlock() }()
	if err := writeAll(w, header[:]); err != nil {
		return info, err
	}
	if err := writeAll(w, a.declarationTag[:]); err != nil {
		return info, err
	}
	for offset := uint32(0); offset < Window; offset++ {
		index := next + offset
		if index >= count {
			break
		}
		s := a.slots[index%Window]
		if !s.used {
			continue
		}
		h := headerBytes(s.header)
		if err := writeAll(w, h[:]); err != nil {
			return info, err
		}
		start := int(index%Window) * MaxChunk
		if err := writeAll(w, a.backing[start:start+int(s.header.BodyLength)]); err != nil {
			return info, err
		}
		if err := writeAll(w, s.tag[:]); err != nil {
			return info, err
		}
	}
	return info, nil
}

func writeAll(w io.Writer, b []byte) error {
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

func storeSafely(s Sink, ctx context.Context, h Header, b []byte, tag [32]byte) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = ErrSinkPanic
			if cause, ok := v.(error); ok {
				err = errors.Join(ErrSinkPanic, cause)
			}
		}
	}()
	return s.Store(ctx, h, b, tag)
}

// ackHeaderLocked checks current admission, not merely historical byte facts.
// A closed stream retains its receipts but cannot issue new successful ACKs.
func (a *Assembler) ackHeaderLocked(ack Ack) (Header, error) {
	if !a.clock().Before(a.expires) {
		a.fail(ErrClosed)
	}
	if (a.closed || a.first != nil) && ack.Status != ClosedStatus && ack.Status != ConflictStatus {
		if a.first != nil {
			return Header{}, a.first
		}
		return Header{}, ErrClosed
	}
	valid := !ack.NativeDataComplete && ack.Next <= a.next
	switch ack.Status {
	case ArchiveReceived:
		valid = valid && a.finished && ack.Index == a.declaration.Count && ack.Next == a.declaration.Count && ack.Digest == a.declaration.Digest
	case Durable:
		valid = valid && ack.Index < a.declaration.Count && ack.Next > ack.Index && a.facts[ack.Index].durable && a.facts[ack.Index].digest == ack.Digest
	case Pending:
		valid = valid && (ack.Digest == a.declaration.Digest || ack.Index < a.declaration.Count && a.facts[ack.Index].seen && a.facts[ack.Index].digest == ack.Digest)
	case ConflictStatus:
		valid = valid && a.first == ErrConflict
	case ClosedStatus:
		valid = valid && a.closed
	case Retry:
		valid = valid && ack.Index <= a.declaration.Count
	default:
		valid = false
	}
	if !valid {
		return Header{}, ErrProtocol
	}
	h := a.declaration
	h.Kind = AckFrame
	if ack.Status == ConflictStatus {
		h.Kind = ConflictFrame
	}
	h.Status = ack.Status
	h.Index = ack.Index
	h.Digest = ack.Digest
	h.Next = ack.Next
	return h, nil
}

// EncodeAck is authenticated in the reverse domain. ArchiveReceived certifies
// archive bytes only; SourceEnd/ApplyEnd/native completeness remain unproved.
// The signer runs without the state lock and may call Close/ExportRecovery.
// A successful call linearizes at the second locked state/TTL check, AFTER the
// signer returns. Close or expiry during signing discards the new wire bytes;
// previously returned/persisted receipts and accepted bytes are never changed.
// Callers still recheck their independently owned socket/session registration.
func (a *Assembler) EncodeAck(ack Ack) ([]byte, error) {
	a.mu.Lock()
	h, err := a.ackHeaderLocked(ack)
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	wire, err := Encode(h, nil, ServerToClient, a.mac)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err = a.ackHeaderLocked(ack); err != nil {
		clear(wire)
		return nil, err
	}
	return wire, nil
}
