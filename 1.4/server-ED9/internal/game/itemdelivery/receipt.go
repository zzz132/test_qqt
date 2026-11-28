package itemdelivery

import (
	"encoding/binary"
	"fmt"

	"qqtang/internal/clientdata/sceneelement"
)

// ReceiptSchema identifies the optional native delivery extension. The server
// dispatcher and native codec preserve the existing authenticated game-event
// envelopes; every other schema retains its original handling.
const ReceiptSchema uint16 = 0x7f10
const ReceiptSize = 48

type ReceiptKind uint8

const (
	ReceiptRegister     ReceiptKind = iota + 1 // client: one member of a complete offer
	ReceiptTarget                              // journal: one admitted target
	ReceiptAccepted                            // journal: complete offer is admitted
	ReceiptPrepared                            // client: actual landing or explicit failure
	ReceiptCommitted                           // journal: result is now authoritative
	ReceiptResume                              // client: request records after Cursor
	ReceiptAck                                 // client: highest contiguous applied Cursor
	ReceiptEpoch                               // journal: elected authority changed
	ReceiptClosed                              // journal: the round ended
	ReceiptSynchronized                        // server: retained journal high-water mark
	ReceiptRetire                              // client: confirmed object's native destruction
	ReceiptRetired                             // journal: that exact lifetime is retired
	ReceiptSupply                              // journal: server BOSS transformation pool and total
)

type LandingOutcome uint8

const (
	LandingUnresolved LandingOutcome = iota
	LandingCreated
	LandingReturned
	LandingConsumed // retirement only; creation still has exactly two outcomes
)

// Receipt describes one exact target lifetime. (GameID, AuthorID, Sequence)
// uses the existing round and reliable 0x0FAE event identity; Slot distinguishes
// equal scene/due entries. Cursor is a server journal position, never a timer.
// AuthorID remains the original batch author after an authority migration.
type Receipt struct {
	Kind                ReceiptKind
	Outcome             LandingOutcome
	GameID, Epoch       uint32
	AuthorID, Count     uint16
	Sequence            uint32
	Slot, Ordinal       uint16
	SceneID, DueMS      uint32
	Row, Col            uint8
	Cursor, SceneTimeMS uint32
}

func (r Receipt) MarshalBinary() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	b := make([]byte, ReceiptSize)
	copy(b, "QDL1")
	b[4], b[5], b[6] = 1, byte(r.Kind), byte(r.Outcome)
	binary.BigEndian.PutUint32(b[8:12], r.GameID)
	binary.BigEndian.PutUint32(b[12:16], r.Epoch)
	binary.BigEndian.PutUint16(b[16:18], r.AuthorID)
	binary.BigEndian.PutUint16(b[18:20], r.Count)
	binary.BigEndian.PutUint32(b[20:24], r.Sequence)
	binary.BigEndian.PutUint16(b[24:26], r.Slot)
	binary.BigEndian.PutUint16(b[26:28], r.Ordinal)
	binary.BigEndian.PutUint32(b[28:32], r.SceneID)
	binary.BigEndian.PutUint32(b[32:36], r.DueMS)
	b[36], b[37] = r.Row, r.Col
	binary.BigEndian.PutUint32(b[40:44], r.Cursor)
	binary.BigEndian.PutUint32(b[44:48], r.SceneTimeMS)
	return b, nil
}

func ParseReceipt(b []byte) (Receipt, error) {
	if len(b) != ReceiptSize || string(b[:4]) != "QDL1" || b[4] != 1 || b[7] != 0 || b[38] != 0 || b[39] != 0 {
		return Receipt{}, fmt.Errorf("invalid QDL1 receipt envelope")
	}
	r := Receipt{
		Kind: ReceiptKind(b[5]), Outcome: LandingOutcome(b[6]),
		GameID: binary.BigEndian.Uint32(b[8:12]), Epoch: binary.BigEndian.Uint32(b[12:16]),
		AuthorID: binary.BigEndian.Uint16(b[16:18]), Count: binary.BigEndian.Uint16(b[18:20]),
		Sequence: binary.BigEndian.Uint32(b[20:24]), Slot: binary.BigEndian.Uint16(b[24:26]),
		Ordinal: binary.BigEndian.Uint16(b[26:28]), SceneID: binary.BigEndian.Uint32(b[28:32]),
		DueMS: binary.BigEndian.Uint32(b[32:36]), Row: b[36], Col: b[37],
		Cursor: binary.BigEndian.Uint32(b[40:44]), SceneTimeMS: binary.BigEndian.Uint32(b[44:48]),
	}
	return r, r.Validate()
}

func (r Receipt) Validate() error {
	if r.GameID == 0 || r.Kind < ReceiptRegister || r.Kind > ReceiptSupply || r.Outcome > LandingConsumed || r.Cursor > MaxReceiptRecords {
		return fmt.Errorf("invalid QDL1 round, kind or outcome")
	}
	switch r.Kind {
	case ReceiptSupply:
		if r.SceneID&DesertSupplyFlag != 0 {
			boss := r.SceneID == DesertSupplyFlag && r.Count == 0
			pvp := r.SceneID == DesertSupplyFlag|desertTransformMask && r.Count >= 1 && r.Count <= 3
			if r.DueMS != 30000 || !(boss || pvp) {
				return fmt.Errorf("invalid desert supply policy")
			}
		}
		if r.SceneID&BrawlSupplyFlag != 0 {
			fixed := r.SceneID == BrawlSupplyFlag && r.Count == 0
			legacy := r.SceneID == BrawlSupplyFlag|BrawlTransformMask && r.Count >= 2 && r.Count <= 3
			if r.DueMS != 30000 || !(fixed || legacy) {
				return fmt.Errorf("invalid brawl supply policy")
			}
		}
		if r.Epoch != 1 || r.AuthorID != 0 || !((r.DueMS == 0 && (r.Count == 2 || r.Count == 3)) || (r.DueMS == 30000 && r.Count <= 259)) || r.Sequence != 0 || r.Slot != 0 || r.Ordinal != 0 || r.SceneID == 0 || r.SceneID&^uint32(0xc00063c9) != 0 || r.Row != 0 || r.Col != 0 || r.Outcome != 0 || r.SceneTimeMS != 0 {
			return fmt.Errorf("invalid transformation supply policy")
		}
	case ReceiptRegister, ReceiptTarget, ReceiptPrepared, ReceiptCommitted, ReceiptRetire, ReceiptRetired:
		if r.Epoch == 0 || r.AuthorID == 0 || r.Sequence == 0 || r.Count == 0 || r.Count > 64 ||
			r.Slot >= r.Count || r.Ordinal > MaxBrawlDelayedItems || !sceneelement.IsClientID(r.SceneID) || r.SceneID >= 150 || r.Row >= 13 || r.Col >= 15 {
			return fmt.Errorf("invalid QDL1 target")
		}
		// Structural bounds cover both schedules. Each round's ledger validates
		// the exact scene/ordinal/due tuple against its immutable initial plan.
		if r.Ordinal != 0 && (r.DueMS > 220000 || r.DueMS%1000 != 0) {
			return fmt.Errorf("delayed QDL1 target has an invalid due time")
		}
		if r.Ordinal == 0 && r.DueMS != 0 {
			return fmt.Errorf("ordinary QDL1 target has a delayed due time")
		}
		if r.Kind != ReceiptRetire && r.Kind != ReceiptRetired && r.Outcome > LandingReturned {
			return fmt.Errorf("consumed is not a landing outcome")
		}
		terminal := r.Kind == ReceiptPrepared || r.Kind == ReceiptCommitted || r.Kind == ReceiptRetire || r.Kind == ReceiptRetired
		if terminal != (r.Outcome != LandingUnresolved) {
			return fmt.Errorf("QDL1 outcome does not match kind")
		}
		if (r.Kind == ReceiptRetire || r.Kind == ReceiptRetired) && r.Outcome != LandingCreated && r.Outcome != LandingConsumed {
			return fmt.Errorf("QDL1 retirement has no created lifetime")
		}
	case ReceiptAccepted:
		if r.Epoch == 0 || r.AuthorID == 0 || r.Sequence == 0 || r.Count == 0 || r.Count > 64 ||
			r.Slot != 0 || r.Ordinal != 0 || r.SceneID != 0 || r.DueMS != 0 || r.Row != 0 || r.Col != 0 || r.Outcome != 0 {
			return fmt.Errorf("invalid QDL1 accepted batch")
		}
	case ReceiptEpoch:
		if r.Epoch == 0 || r.AuthorID == 0 || r.Count != 0 || r.Sequence != 0 || r.Slot != 0 ||
			r.Ordinal != 0 || r.SceneID != 0 || r.DueMS != 0 || r.Row != 0 || r.Col != 0 || r.Outcome != 0 {
			return fmt.Errorf("invalid QDL1 authority epoch")
		}
	case ReceiptResume, ReceiptAck, ReceiptClosed, ReceiptSynchronized:
		if r.AuthorID != 0 || r.Count != 0 || r.Sequence != 0 || r.Slot != 0 || r.Ordinal != 0 ||
			r.SceneID != 0 || r.DueMS != 0 || r.Row != 0 || r.Col != 0 || r.Outcome != 0 {
			return fmt.Errorf("invalid QDL1 control fields")
		}
		if r.Kind != ReceiptResume && r.Epoch == 0 {
			return fmt.Errorf("QDL1 control has no epoch")
		}
	}
	if r.Kind == ReceiptAccepted || r.Kind == ReceiptEpoch || r.Kind == ReceiptClosed || r.Kind == ReceiptResume || r.Kind == ReceiptAck || r.Kind == ReceiptSynchronized {
		if r.SceneTimeMS != 0 {
			return fmt.Errorf("QDL1 control carries a target time")
		}
	}
	if r.JournalRecord() && r.Cursor == 0 || r.Kind == ReceiptSynchronized && r.Cursor == 0 {
		return fmt.Errorf("QDL1 journal cursor is zero")
	}
	if (r.Kind == ReceiptRegister || r.Kind == ReceiptPrepared || r.Kind == ReceiptRetire) && r.Cursor != 0 {
		return fmt.Errorf("QDL1 command carries a journal cursor")
	}
	return nil
}

func (r Receipt) JournalRecord() bool {
	return r.Kind == ReceiptSupply || r.Kind == ReceiptTarget || r.Kind == ReceiptAccepted || r.Kind == ReceiptCommitted || r.Kind == ReceiptEpoch || r.Kind == ReceiptClosed || r.Kind == ReceiptRetired
}

type ReceiptBatchKey struct {
	AuthorID uint16
	Sequence uint32
}

func (r Receipt) BatchKey() ReceiptBatchKey { return ReceiptBatchKey{r.AuthorID, r.Sequence} }

type ReceiptTargetKey struct {
	Batch ReceiptBatchKey
	Slot  uint16
}

func (r Receipt) TargetKey() ReceiptTargetKey { return ReceiptTargetKey{r.BatchKey(), r.Slot} }

// SameTarget ignores journal/authority metadata, but includes the canonical
// delayed ordinal and all physical target coordinates. No payload hash is an ID.
func (r Receipt) SameTarget(other Receipt) bool {
	return r.GameID == other.GameID && r.BatchKey() == other.BatchKey() && r.Count == other.Count &&
		r.Slot == other.Slot && r.Ordinal == other.Ordinal && r.SceneID == other.SceneID &&
		r.DueMS == other.DueMS && r.Row == other.Row && r.Col == other.Col
}
