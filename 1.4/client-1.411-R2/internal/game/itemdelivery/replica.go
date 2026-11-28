package itemdelivery

import "fmt"

// Replica retains the complete round journal and an ordered gap buffer for the
// live AI mirror. QBV replay has no delivery adapter yet. A timer may request
// missing records, but cannot create an outcome or advance the contiguous cursor.
type Replica struct {
	gameID, epoch uint32
	authority     uint16
	closed        bool
	records       []Receipt
	pending       map[uint32]Receipt
	batches       map[ReceiptBatchKey]*receiptBatch
	staged        []PendingItem
	ordinalOwner  map[uint16]ReceiptBatchKey
	ordinalSpent  map[uint16]bool
	cellOwner     map[uint16]ReceiptBatchKey
	unresolved    int
	transformMask uint32
}

func NewReplica(gameID uint32, staged []PendingItem) *Replica {
	return &Replica{gameID: gameID, pending: make(map[uint32]Receipt), batches: make(map[ReceiptBatchKey]*receiptBatch),
		staged: append([]PendingItem(nil), staged...), ordinalOwner: make(map[uint16]ReceiptBatchKey),
		ordinalSpent: make(map[uint16]bool), cellOwner: make(map[uint16]ReceiptBatchKey)}
}

func (r *Replica) Clone() *Replica {
	if r == nil {
		return nil
	}
	c := *r
	// Existing records are immutable. A snapshot can share that prefix; cap
	// it at len so a later append to the clone cannot overwrite another view.
	c.records = r.records[:len(r.records):len(r.records)]
	c.pending = make(map[uint32]Receipt, len(r.pending))
	for k, v := range r.pending {
		c.pending[k] = v
	}
	c.batches = make(map[ReceiptBatchKey]*receiptBatch, len(r.batches))
	// apply replaces a batch before mutation, so snapshots share immutable
	// targets/results instead of copying the entire round on every AI frame.
	for key, b := range r.batches {
		c.batches[key] = b
	}
	c.ordinalOwner = make(map[uint16]ReceiptBatchKey, len(r.ordinalOwner))
	for k, v := range r.ordinalOwner {
		c.ordinalOwner[k] = v
	}
	c.ordinalSpent = make(map[uint16]bool, len(r.ordinalSpent))
	for k, v := range r.ordinalSpent {
		c.ordinalSpent[k] = v
	}
	c.cellOwner = make(map[uint16]ReceiptBatchKey, len(r.cellOwner))
	for k, v := range r.cellOwner {
		c.cellOwner[k] = v
	}
	return &c
}

func (r *Replica) Targets(key ReceiptBatchKey) []Receipt {
	if b := r.batches[key]; b != nil && b.accepted {
		return append([]Receipt(nil), b.targets...)
	}
	return nil
}

func (r *Replica) Cursor() uint32    { return uint32(len(r.records)) }
func (r *Replica) Epoch() uint32     { return r.epoch }
func (r *Replica) Authority() uint16 { return r.authority }

// Accept returns the contiguous records newly applied, including a valid
// prefix if a later buffered record is inconsistent. Callers must consume that
// prefix even when err is non-nil; a rejected record never advances Cursor.
func (r *Replica) Accept(frame Receipt) (applied []Receipt, err error) {
	if err = frame.Validate(); err != nil {
		return nil, err
	}
	if frame.GameID != r.gameID || !frame.JournalRecord() || frame.Cursor == 0 || frame.Cursor > MaxReceiptRecords {
		return nil, fmt.Errorf("invalid delivery journal envelope")
	}
	if frame.Cursor <= r.Cursor() {
		if r.records[frame.Cursor-1] != frame {
			return nil, fmt.Errorf("delivery journal position has conflicting contents")
		}
		return nil, nil
	}
	if old, exists := r.pending[frame.Cursor]; exists && old != frame {
		return nil, fmt.Errorf("delivery gap buffer has conflicting contents")
	}
	if frame.Cursor-r.Cursor() > 256 {
		return nil, fmt.Errorf("delivery gap exceeds bounded window; resume required")
	}
	r.pending[frame.Cursor] = frame
	for {
		next, exists := r.pending[r.Cursor()+1]
		if !exists {
			return applied, nil
		}
		if err := r.apply(next); err != nil {
			delete(r.pending, next.Cursor)
			return applied, err
		}
		delete(r.pending, next.Cursor)
		r.records = append(r.records, next)
		applied = append(applied, next)
	}
}

func (r *Replica) apply(f Receipt) error {
	if r.closed {
		return fmt.Errorf("delivery record follows a closed round")
	}
	if f.Kind == ReceiptEpoch {
		if r.epoch == ^uint32(0) || f.Epoch != r.epoch+1 {
			return fmt.Errorf("delivery authority epoch is not contiguous")
		}
		for _, b := range r.batches {
			if !b.accepted {
				return fmt.Errorf("delivery epoch splits an atomic batch")
			}
		}
		r.epoch, r.authority = f.Epoch, f.AuthorID
		return nil
	}
	if r.epoch == 0 || f.Epoch != r.epoch {
		return fmt.Errorf("delivery journal uses an inactive authority epoch")
	}
	if f.Kind == ReceiptSupply {
		if r.transformMask != 0 {
			return fmt.Errorf("duplicate transformation supply policy")
		}
		r.transformMask = f.SceneID
		return nil
	}
	if f.Kind == ReceiptClosed {
		r.closed = true
		return nil
	}
	b := r.batches[f.BatchKey()]
	if b != nil {
		b = cloneReceiptBatch(b)
	}
	if f.Kind == ReceiptTarget {
		if f.AuthorID != r.authority {
			return fmt.Errorf("delivery target author is not the epoch authority")
		}
		if f.Ordinal != 0 {
			if int(f.Ordinal) > len(r.staged) {
				return fmt.Errorf("delivery target exceeds bootstrap quota")
			}
			initial := r.staged[f.Ordinal-1]
			if initial.Ordinal != uint32(f.Ordinal) || initial.SceneID != f.SceneID || initial.DueMS != f.DueMS || f.DueMS > f.SceneTimeMS {
				return fmt.Errorf("delivery target differs from bootstrap quota")
			}
		}
		if b == nil {
			b = newReceiptBatch(f.Count)
		}
		if b.accepted || int(f.Count) != len(b.targets) || b.present[f.Slot] {
			return fmt.Errorf("delivery target repeats an admitted slot")
		}
		for i, old := range b.targets {
			if b.present[i] && (old.Row == f.Row && old.Col == f.Col || f.Ordinal != 0 && old.Ordinal == f.Ordinal) {
				return fmt.Errorf("delivery target repeats a cell or ordinal")
			}
		}
		b.targets[f.Slot], b.present[f.Slot] = f, true
		r.batches[f.BatchKey()] = b
		return nil
	}
	if b == nil || int(f.Count) != len(b.targets) {
		return fmt.Errorf("delivery result has no complete target vector")
	}
	if f.Kind == ReceiptAccepted {
		if b.accepted {
			return fmt.Errorf("delivery batch has two admission records")
		}
		for _, present := range b.present {
			if !present {
				return fmt.Errorf("delivery admission has missing targets")
			}
		}
		delayed := 0
		for _, target := range b.targets {
			if target.Ordinal != 0 {
				delayed++
			}
		}
		if delayed > MaxDelayedPerPass {
			return fmt.Errorf("delivery admission exceeds delayed pass capacity")
		}
		if r.unresolved+len(b.targets) > 64 {
			return fmt.Errorf("delivery admission exceeds native target capacity")
		}
		for _, t := range b.targets {
			if _, held := r.cellOwner[uint16(t.Row)*15+uint16(t.Col)]; held {
				return fmt.Errorf("delivery admission reuses a reserved cell")
			}
			if t.Ordinal != 0 {
				if _, held := r.ordinalOwner[t.Ordinal]; held || r.ordinalSpent[t.Ordinal] {
					return fmt.Errorf("delivery admission reuses a quota ordinal")
				}
			}
		}
		for _, t := range b.targets {
			r.cellOwner[uint16(t.Row)*15+uint16(t.Col)] = f.BatchKey()
			if t.Ordinal != 0 {
				r.ordinalOwner[t.Ordinal] = f.BatchKey()
			}
		}
		r.unresolved += len(b.targets)
		b.accepted = true
		r.batches[f.BatchKey()] = b
		return nil
	}
	if f.Kind == ReceiptRetired {
		if !b.accepted || !f.SameTarget(b.targets[f.Slot]) || b.results[f.Slot] != LandingCreated || b.retired[f.Slot] {
			return fmt.Errorf("delivery retirement conflicts with its created lifetime")
		}
		b.retired[f.Slot] = true
		r.batches[f.BatchKey()] = b
		return nil
	}
	if f.Kind != ReceiptCommitted || !b.accepted || !f.SameTarget(b.targets[f.Slot]) || b.results[f.Slot] != LandingUnresolved {
		return fmt.Errorf("delivery commit conflicts with its target lifetime")
	}
	b.results[f.Slot] = f.Outcome
	b.resultTimes[f.Slot], b.resultEpochs[f.Slot] = f.SceneTimeMS, f.Epoch
	r.unresolved--
	delete(r.cellOwner, uint16(f.Row)*15+uint16(f.Col))
	if f.Ordinal != 0 {
		delete(r.ordinalOwner, f.Ordinal)
		if f.Outcome == LandingCreated {
			r.ordinalSpent[f.Ordinal] = true
		}
	}
	r.batches[f.BatchKey()] = b
	return nil
}
