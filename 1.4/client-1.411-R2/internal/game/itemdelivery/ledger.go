package itemdelivery

import (
	"fmt"

	"qqtang/internal/clientdata/sceneelement"
)

const MaxReceiptRecords = 65536
const maxOpenOffers = 64

type receiptBatch struct {
	targets      []Receipt
	present      []bool
	results      []LandingOutcome
	resultTimes  []uint32
	resultEpochs []uint32
	retired      []bool
	accepted     bool
}

func newReceiptBatch(count uint16) *receiptBatch {
	return &receiptBatch{targets: make([]Receipt, count), present: make([]bool, count), results: make([]LandingOutcome, count),
		resultTimes: make([]uint32, count), resultEpochs: make([]uint32, count), retired: make([]bool, count)}
}

func cloneReceiptBatch(b *receiptBatch) *receiptBatch {
	c := *b
	c.targets = append([]Receipt(nil), b.targets...)
	c.present = append([]bool(nil), b.present...)
	c.results = append([]LandingOutcome(nil), b.results...)
	c.resultTimes = append([]uint32(nil), b.resultTimes...)
	c.resultEpochs = append([]uint32(nil), b.resultEpochs...)
	c.retired = append([]bool(nil), b.retired...)
	return &c
}

// Ledger belongs to one live round, not the current bird or host. Its server
// owner serializes access. Records are retained until End/removal,
// including acknowledged records, so a new arbitrator can reconstruct the same
// decisions. An authority change never infers a landing, return, or new quota.
type Ledger struct {
	gameID, epoch       uint32
	authority           uint16
	closed              bool
	batches             map[ReceiptBatchKey]*receiptBatch
	journal             []Receipt
	acks                map[uint16]uint32
	staged              []PendingItem
	reservedResults     int
	reservedRetirements int
	authorities         map[uint32]uint16
	ordinalOwner        map[uint16]ReceiptBatchKey
	ordinalSpent        map[uint16]bool
	cellOwner           map[uint16]ReceiptBatchKey
	box                 bool
	transformMask       uint32
	supplySeed          uint32
	limitedSupply       bool
	periodicTransforms  bool
	desertRecycling     bool
	lastSupplyMS        uint32
	brawl               BrawlWave
}

func NewLedger(gameID uint32, authority uint16, staged []PendingItem) (*Ledger, error) {
	return newLedger(gameID, authority, staged, false, false)
}

func NewBoxLedger(gameID uint32, authority uint16, staged []PendingItem) (*Ledger, error) {
	return newLedger(gameID, authority, staged, true, false)
}

func NewBrawlLedger(gameID uint32, authority uint16, staged []PendingItem) (*Ledger, error) {
	return newLedger(gameID, authority, staged, false, true)
}

func newLedger(gameID uint32, authority uint16, staged []PendingItem, box, brawl bool) (*Ledger, error) {
	limit := MaxDelayedItems
	if brawl {
		limit = MaxBrawlDelayedItems
	}
	if gameID == 0 || authority == 0 || len(staged) > limit {
		return nil, fmt.Errorf("invalid delivery ledger bootstrap")
	}
	l := &Ledger{gameID: gameID, epoch: 1, authority: authority, box: box,
		batches: make(map[ReceiptBatchKey]*receiptBatch), acks: make(map[uint16]uint32),
		staged: append([]PendingItem(nil), staged...), ordinalOwner: make(map[uint16]ReceiptBatchKey), ordinalSpent: make(map[uint16]bool),
		cellOwner: make(map[uint16]ReceiptBatchKey), authorities: map[uint32]uint16{1: authority}}
	for i, item := range l.staged {
		validTime := item.DueMS >= 60000 && item.DueMS <= 150000 && item.DueMS%10000 == 0
		if box {
			validTime = validBoxScene(item.SceneID) && item.DueMS <= 220000 && item.DueMS%1000 == 0
		}
		if item.Ordinal != uint32(i+1) || !sceneelement.IsClientID(item.SceneID) || item.SceneID >= 150 || !validTime {
			return nil, fmt.Errorf("invalid delivery ledger staged ordinal %d", i+1)
		}
	}
	l.append(Receipt{Kind: ReceiptEpoch, GameID: gameID, Epoch: 1, AuthorID: authority})
	return l, nil
}

// ConfigureSupply is called only from server-owned GAME_BEGIN provenance.
func (l *Ledger) ConfigureSupply(seed, mapID uint32, boss bool, supplied ...BirdTransformationPolicy) {
	l.supplySeed = seed
	l.limitedSupply = true
	policy := BirdTransformationPolicy{}
	if boss {
		policy = BirdTransformationPolicy{BossTransformationMask(mapID), uint16(BossTransformationCount(mapID, seed))}
	}
	if len(supplied) != 0 {
		policy = supplied[0]
	}
	if policy.Mask == 0 {
		return
	}
	l.transformMask = policy.Mask &^ (BrawlSupplyFlag | DesertSupplyFlag)
	l.desertRecycling = policy.Mask&DesertSupplyFlag != 0
	if policy.Mask&BrawlSupplyFlag != 0 {
		l.brawl = NewBrawlWave(seed, policy.Mask == BrawlSupplyFlag)
	}
	l.periodicTransforms = l.transformMask != 0 && !l.desertRecycling
	// DueMS marks the periodic policy. Historical DueMS=0 replays retain their
	// original finite pool; the gameplay envelope and target identity are unchanged.
	l.append(Receipt{Kind: ReceiptSupply, GameID: l.gameID, Epoch: 1, Count: policy.InitialCount, SceneID: policy.Mask, DueMS: 30000})
}

func (l *Ledger) GameID() uint32    { return l.gameID }
func (l *Ledger) Epoch() uint32     { return l.epoch }
func (l *Ledger) Authority() uint16 { return l.authority }
func (l *Ledger) Cursor() uint32    { return uint32(len(l.journal)) }

func (l *Ledger) append(r Receipt) {
	r.Cursor = uint32(len(l.journal) + 1)
	l.journal = append(l.journal, r)
}

func (l *Ledger) capacity(count int) error {
	// Reserve one record for a definite end even when the admission bound is hit.
	if len(l.journal)+l.reservedResults+l.reservedRetirements+count >= MaxReceiptRecords {
		return fmt.Errorf("delivery journal capacity reached")
	}
	return nil
}

func (l *Ledger) validateWriter(player uint16, r Receipt) error {
	if l.closed || r.GameID != l.gameID || r.Epoch != l.epoch || player != l.authority {
		return fmt.Errorf("delivery writer does not own the active round/epoch")
	}
	return r.Validate()
}

// Register is atomic at batch granularity. Reordered fragments do not mutate
// quota or enter the journal until all Count slots are present and validated.
func (l *Ledger) Register(player uint16, r Receipt) error {
	if err := l.validateWriter(player, r); err != nil {
		return err
	}
	if r.Kind != ReceiptRegister || r.AuthorID != player || r.Cursor != 0 {
		return fmt.Errorf("invalid delivery registration source")
	}
	if l.box && (r.Ordinal == 0 || r.Count > BoxLiveLimit || r.SceneTimeMS >= 240000) {
		return fmt.Errorf("box delivery requires staged quota inside the four-minute round")
	}
	key := r.BatchKey()
	b := l.batches[key]
	if b == nil {
		open := 0
		for _, other := range l.batches {
			if !other.accepted {
				open++
			}
		}
		if open >= maxOpenOffers || len(l.batches) >= MaxReceiptRecords/2 {
			return fmt.Errorf("delivery offer capacity reached")
		}
		b = newReceiptBatch(r.Count)
		l.batches[key] = b
	}
	if len(b.targets) != int(r.Count) {
		return fmt.Errorf("delivery batch count changed")
	}
	if b.present[r.Slot] {
		if !b.targets[r.Slot].SameTarget(r) {
			return fmt.Errorf("delivery identity reused with different target")
		}
		return nil
	}
	if r.Ordinal != 0 {
		if int(r.Ordinal) > len(l.staged) {
			return fmt.Errorf("delivery ordinal exceeds initial quota")
		}
		initial := l.staged[r.Ordinal-1]
		if initial.SceneID != r.SceneID || initial.DueMS != r.DueMS || r.DueMS > r.SceneTimeMS || l.ordinalSpent[r.Ordinal] {
			return fmt.Errorf("delivery ordinal does not match available initial quota")
		}
		if owner, held := l.ordinalOwner[r.Ordinal]; held && owner != key {
			return fmt.Errorf("delivery ordinal is already reserved")
		}
	}
	if owner, held := l.cellOwner[uint16(r.Row)*15+uint16(r.Col)]; held && owner != key {
		return fmt.Errorf("delivery cell is reserved by an unresolved batch")
	}
	for i, old := range b.targets {
		if !b.present[i] {
			continue
		}
		if old.Row == r.Row && old.Col == r.Col || (r.Ordinal != 0 && old.Ordinal == r.Ordinal) {
			return fmt.Errorf("delivery batch repeats cell or ordinal")
		}
	}
	b.targets[r.Slot], b.present[r.Slot] = r, true
	for _, present := range b.present {
		if !present {
			return nil
		}
	}
	delayed := 0
	for _, target := range b.targets {
		if target.Ordinal != 0 {
			delayed++
		}
	}
	brawlNext := l.brawl
	if l.brawl.Enabled {
		if brawlNext.Fixed {
			if l.reservedResults != 0 || r.SceneTimeMS < brawlNext.LastTripMS || r.SceneTimeMS-brawlNext.LastTripMS < 30000 {
				b.present[r.Slot] = false
				return fmt.Errorf("brawl trip is already active or inside its 30-second interval")
			}
			brawlNext.LastTripMS = r.SceneTimeMS
		}
		for _, target := range b.targets {
			if target.SceneTimeMS != r.SceneTimeMS || !brawlNext.Admit(target.SceneID, uint32(target.Ordinal), target.SceneTimeMS) {
				b.present[r.Slot] = false
				return fmt.Errorf("invalid brawl group, duplicate wave, choice, or overflow budget")
			}
		}
	} else if l.limitedSupply {
		ordinary, transforms := 0, 0
		for _, target := range b.targets {
			if (l.transformMask != 0 || l.desertRecycling) && isTransformation(target.SceneID) {
				if (!l.periodicTransforms && target.Ordinal != 0) || target.SceneID < 101 || target.SceneID > 115 || l.transformMask&(1<<(target.SceneID-101)) == 0 {
					b.present[r.Slot] = false
					return fmt.Errorf("transformation outside map pool")
				}
				transforms++
			} else {
				ordinary++
			}
			if target.SceneTimeMS != r.SceneTimeMS {
				b.present[r.Slot] = false
				return fmt.Errorf("supply batch time changed")
			}
		}
		insideInterval := r.SceneTimeMS < l.lastSupplyMS || r.SceneTimeMS-l.lastSupplyMS < 30000
		invalidBudget := ordinary > OverflowPerPass(l.supplySeed, r.SceneTimeMS) || l.periodicTransforms && transforms != 1
		if l.desertRecycling {
			insideInterval = r.SceneTimeMS/30000 <= l.lastSupplyMS/30000
			invalidBudget = delayed != 0
		}
		if invalidBudget || transforms > 1 || insideInterval {
			b.present[r.Slot] = false
			return fmt.Errorf("supply batch exceeds budget or cadence")
		}
	}
	if delayed > MaxDelayedPerPass {
		b.present[r.Slot] = false
		return fmt.Errorf("delivery delayed targets exceed native pass capacity")
	}
	if l.reservedResults+len(b.targets) > 64 {
		b.present[r.Slot] = false
		return fmt.Errorf("delivery unresolved targets exceed native capacity")
	}
	// Includes in-flight and landed objects. Only a returned landing or a
	// positively confirmed destruction frees a slot, including after migration.
	if l.box && l.reservedRetirements+len(b.targets) > BoxLiveLimit {
		b.present[r.Slot] = false
		return fmt.Errorf("box ground pickup limit reached")
	}
	if err := l.capacity(3*len(b.targets) + 1); err != nil {
		b.present[r.Slot] = false
		return err
	}
	// Recheck every delayed reservation now, because other fragmented offers
	// may have completed while this one was incomplete.
	for _, t := range b.targets {
		if owner, held := l.cellOwner[uint16(t.Row)*15+uint16(t.Col)]; held && owner != key {
			b.present[r.Slot] = false
			return fmt.Errorf("delivery cell was admitted by another batch")
		}
		if t.Ordinal == 0 {
			continue
		}
		if l.ordinalSpent[t.Ordinal] {
			b.present[r.Slot] = false
			return fmt.Errorf("delivery ordinal was already committed")
		}
		if owner, held := l.ordinalOwner[t.Ordinal]; held && owner != key {
			b.present[r.Slot] = false
			return fmt.Errorf("delivery ordinal was admitted by another batch")
		}
	}
	for _, t := range b.targets {
		l.cellOwner[uint16(t.Row)*15+uint16(t.Col)] = key
		if t.Ordinal != 0 {
			l.ordinalOwner[t.Ordinal] = key
		}
		t.Kind = ReceiptTarget
		l.append(t)
	}
	if l.limitedSupply {
		l.lastSupplyMS = r.SceneTimeMS
	}
	b.accepted = true
	l.brawl = brawlNext
	l.reservedResults += len(b.targets)
	l.reservedRetirements += len(b.targets)
	l.append(Receipt{Kind: ReceiptAccepted, GameID: l.gameID, Epoch: l.epoch, AuthorID: key.AuthorID, Sequence: key.Sequence, Count: r.Count})
	return nil
}

// Prepare commits only a positive native callback or explicit native failure.
// Absence of a callback, elapsed time, missing ACK, and an authority change are
// never evidence of either outcome. A lost response is recovered by Resume.
func (l *Ledger) Prepare(player uint16, r Receipt) error {
	if err := l.validateWriter(player, r); err != nil {
		return err
	}
	if r.Kind != ReceiptPrepared || r.Cursor != 0 {
		return fmt.Errorf("invalid delivery preparation")
	}
	b := l.batches[r.BatchKey()]
	if b == nil || !b.accepted {
		return fmt.Errorf("delivery batch has not been admitted")
	}
	if int(r.Slot) >= len(b.targets) || !r.SameTarget(b.targets[r.Slot]) {
		return fmt.Errorf("delivery result target differs")
	}
	if prior := b.results[r.Slot]; prior != LandingUnresolved {
		if prior != r.Outcome {
			return fmt.Errorf("conflicting terminal delivery outcome")
		}
		return nil
	}
	r.Kind = ReceiptCommitted
	l.reservedResults-- // this slot was reserved atomically by Register
	l.append(r)
	b.results[r.Slot] = r.Outcome
	if l.brawl.Enabled {
		l.brawl.Result(r.SceneID, uint32(r.Ordinal), r.SceneTimeMS, r.Outcome == LandingCreated)
	}
	b.resultTimes[r.Slot], b.resultEpochs[r.Slot] = r.SceneTimeMS, r.Epoch
	if r.Outcome == LandingReturned {
		l.reservedRetirements--
	}
	delete(l.cellOwner, uint16(r.Row)*15+uint16(r.Col))
	if r.Ordinal != 0 {
		delete(l.ordinalOwner, r.Ordinal)
		if r.Outcome == LandingCreated {
			l.ordinalSpent[r.Ordinal] = true
		}
	}
	return nil
}

// Retire attaches a positive destruction callback to an already committed
// object. A late immutable fact from a previous elected host remains usable:
// it cannot create an item or replace a result, and its issuing epoch must be
// one in which that authenticated player was authority after this creation.
// The journal record itself belongs to the current epoch and ordered cursor.
func (l *Ledger) Retire(player uint16, r Receipt) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if l.closed || r.Kind != ReceiptRetire || r.GameID != l.gameID || l.authorities[r.Epoch] != player || player == 0 {
		return fmt.Errorf("delivery retirement has no elected source")
	}
	b := l.batches[r.BatchKey()]
	if b == nil || !b.accepted || int(r.Slot) >= len(b.targets) || !r.SameTarget(b.targets[r.Slot]) || b.results[r.Slot] != LandingCreated ||
		r.Epoch < b.resultEpochs[r.Slot] {
		return fmt.Errorf("delivery retirement has no matching created lifetime")
	}
	if b.retired[r.Slot] {
		return nil
	}
	b.retired[r.Slot] = true
	l.reservedRetirements--
	r.Kind, r.Epoch = ReceiptRetired, l.epoch
	l.append(r)
	return nil
}

func (l *Ledger) ChangeAuthority(player uint16) error {
	if l.closed || player == 0 {
		return fmt.Errorf("invalid delivery authority change")
	}
	if player == l.authority {
		return nil
	}
	if l.epoch == ^uint32(0) {
		return fmt.Errorf("delivery epoch exhausted")
	}
	if err := l.capacity(1); err != nil {
		return err
	}
	l.epoch++
	l.authority = player
	l.authorities[l.epoch] = player
	for key, b := range l.batches {
		if !b.accepted {
			delete(l.batches, key)
		}
	}
	l.append(Receipt{Kind: ReceiptEpoch, GameID: l.gameID, Epoch: l.epoch, AuthorID: player})
	return nil
}

func (l *Ledger) RecordsAfter(cursor uint32, limit int) ([]Receipt, error) {
	if cursor > l.Cursor() || limit < 1 || limit > 64 {
		return nil, fmt.Errorf("invalid delivery resume cursor or limit")
	}
	end := int(cursor) + limit
	if end > len(l.journal) {
		end = len(l.journal)
	}
	return append([]Receipt(nil), l.journal[int(cursor):end]...), nil
}

func (l *Ledger) Acknowledge(player uint16, cursor uint32) error {
	if player == 0 || cursor > l.Cursor() {
		return fmt.Errorf("invalid delivery acknowledgement")
	}
	if cursor > l.acks[player] {
		l.acks[player] = cursor
	}
	return nil
}

func (l *Ledger) End() {
	if l.closed {
		return
	}
	l.closed = true
	l.append(Receipt{Kind: ReceiptClosed, GameID: l.gameID, Epoch: l.epoch})
}
