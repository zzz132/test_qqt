package itemdelivery

import (
	"encoding/binary"
	"reflect"
	"strconv"
	"testing"
)

func ledgerForTest(t *testing.T, count int) (*Ledger, []PendingItem) {
	t.Helper()
	scenes := make([]uint32, count)
	for i := range scenes {
		scenes[i] = 1
	}
	staged := ExpandPending(7, scenes)
	l, err := NewLedger(88, 1, staged)
	if err != nil {
		t.Fatal(err)
	}
	return l, staged
}
func targetForTest(sequence uint32, slot, count int, item *PendingItem) Receipt {
	r := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: sequence, Count: uint16(count), Slot: uint16(slot), SceneID: 1, Row: uint8(slot / 15), Col: uint8(slot % 15), SceneTimeMS: 150000}
	if item != nil {
		r.Ordinal = uint16(item.Ordinal)
		r.SceneID = item.SceneID
		r.DueMS = item.DueMS
	}
	return r
}
func recordsForTest(t *testing.T, l *Ledger) []Receipt {
	t.Helper()
	var records []Receipt
	for cursor := uint32(0); cursor < l.Cursor(); {
		page, err := l.RecordsAfter(cursor, 64)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			t.Fatal("journal page lost records")
		}
		records = append(records, page...)
		cursor = page[len(page)-1].Cursor
	}
	return records
}
func feedReplicaForTest(t *testing.T, r *Replica, records []Receipt) {
	t.Helper()
	for _, f := range records {
		if _, err := r.Accept(f); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWorkbookReceiptShared64AndDelayed32Budget(t *testing.T) {
	for _, count := range []int{32, 33, 64} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			l, staged := ledgerForTest(t, count)
			var err error
			for i := 0; i < count; i++ {
				f := targetForTest(8, i, count, &staged[i])
				err = l.Register(1, f)
				if err != nil {
					break
				}
			}
			if count > MaxDelayedPerPass {
				if err == nil {
					t.Fatalf("admitted %d delayed records into one native pass", count)
				}
				if l.Cursor() != 1 || l.reservedResults != 0 {
					t.Fatal("over-budget batch changed journal/quota")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if l.reservedResults != count || l.Cursor() != uint32(count+2) {
				t.Fatal("valid 32 budget did not admit atomically")
			}
		})
	}
	l, staged := ledgerForTest(t, 32)
	for i := 0; i < 64; i++ {
		var item *PendingItem
		if i < 32 {
			item = &staged[i]
		}
		if err := l.Register(1, targetForTest(9, i, 64, item)); err != nil {
			t.Fatal(err)
		}
	}
	if l.reservedResults != 64 {
		t.Fatal("mixed ordinary/delayed shared budget lost targets")
	}
	if err := l.Register(1, targetForTest(10, 0, 1, nil)); err == nil {
		t.Fatal("accepted more than 64 unresolved targets")
	}
}

func TestWorkbookReceiptAdmissionDuplicatesConflictsAndLostAck(t *testing.T) {
	l, staged := ledgerForTest(t, 2)
	a, b := targetForTest(8, 0, 2, &staged[0]), targetForTest(8, 1, 2, &staged[1])
	if err := l.Register(1, b); err != nil {
		t.Fatal(err)
	}
	if l.Cursor() != 1 || l.reservedResults != 0 {
		t.Fatal("fragment consumed quota before complete admission")
	}
	if err := l.Register(1, b); err != nil {
		t.Fatal(err)
	}
	conflict := b
	conflict.Col++
	if l.Register(1, conflict) == nil {
		t.Fatal("same identity accepted conflicting target")
	}
	if err := l.Register(1, a); err != nil {
		t.Fatal(err)
	}
	before := l.Cursor()
	if err := l.Register(1, a); err != nil {
		t.Fatal(err)
	}
	if l.Cursor() != before {
		t.Fatal("duplicate registration duplicated admission")
	}
	first := a
	first.Kind = ReceiptPrepared
	first.Outcome = LandingCreated
	if err := l.Prepare(1, first); err != nil {
		t.Fatal(err)
	}
	before = l.Cursor()
	if err := l.Prepare(1, first); err != nil {
		t.Fatal(err)
	}
	if l.Cursor() != before {
		t.Fatal("lost ACK retry duplicated creation")
	}
	bad := first
	bad.Outcome = LandingReturned
	if l.Prepare(1, bad) == nil {
		t.Fatal("terminal outcome changed")
	}
	if err := l.Acknowledge(2, 0); err != nil {
		t.Fatal(err)
	}
	if !l.ordinalSpent[1] || l.ordinalSpent[2] {
		t.Fatal("ACK absence changed landed quota")
	}
	retry := targetForTest(9, 0, 1, &staged[0])
	retry.Row = 5
	if l.Register(1, retry) == nil {
		t.Fatal("spent ordinal admitted again")
	}
}

func TestWorkbookReceiptReturnsAndHostMigrationPreserveLifetimes(t *testing.T) {
	l, staged := ledgerForTest(t, 2)
	a, b := targetForTest(8, 0, 2, &staged[0]), targetForTest(8, 1, 2, &staged[1])
	if err := l.Register(1, a); err != nil {
		t.Fatal(err)
	}
	if err := l.Register(1, b); err != nil {
		t.Fatal(err)
	}
	created := a
	created.Kind = ReceiptPrepared
	created.Outcome = LandingCreated
	if err := l.Prepare(1, created); err != nil {
		t.Fatal(err)
	}
	partial := targetForTest(9, 0, 2, nil)
	partial.Row = 5
	if err := l.Register(1, partial); err != nil {
		t.Fatal(err)
	}
	before := l.reservedResults
	if err := l.ChangeAuthority(2); err != nil {
		t.Fatal(err)
	}
	if l.reservedResults != before || l.ordinalSpent[2] {
		t.Fatal("authority change inferred unresolved landing")
	}
	if _, ok := l.batches[partial.BatchKey()]; ok {
		t.Fatal("stale unadmitted fragments survived authority change")
	}
	returned := b
	returned.Kind = ReceiptPrepared
	returned.Outcome = LandingReturned
	if l.Prepare(1, returned) == nil {
		t.Fatal("old host changed landing outcome")
	}
	returned.Epoch = 2
	if err := l.Prepare(2, returned); err != nil {
		t.Fatal(err)
	}
	retry := targetForTest(10, 0, 1, &staged[1])
	retry.AuthorID = 2
	retry.Epoch = 2
	retry.Row = 5
	if err := l.Register(2, retry); err != nil {
		t.Fatal(err)
	}
	retire := created
	retire.Kind = ReceiptRetire
	retire.SceneTimeMS++
	if err := l.Retire(1, retire); err != nil {
		t.Fatal(err)
	}
	beforeCursor := l.Cursor()
	if err := l.Retire(1, retire); err != nil {
		t.Fatal(err)
	}
	if l.Cursor() != beforeCursor {
		t.Fatal("duplicate old-host destruction re-retired lifetime")
	}
	r := NewReplica(88, staged)
	feedReplicaForTest(t, r, recordsForTest(t, l))
	if r.Authority() != 2 || r.Epoch() != 2 || r.unresolved != 1 || !r.ordinalSpent[1] || r.ordinalSpent[2] {
		t.Fatal("replica lost migrated quota/lifecycle")
	}
	l.End()
	beforeCursor = l.Cursor()
	l.End()
	if l.Cursor() != beforeCursor || l.Register(2, retry) == nil || l.Prepare(2, returned) == nil {
		t.Fatal("ended round accepted more work")
	}
	feedReplicaForTest(t, r, recordsForTest(t, l))
	if !r.closed {
		t.Fatal("round close did not reach replica")
	}
	wrong := NewReplica(89, staged)
	if _, err := wrong.Accept(recordsForTest(t, l)[0]); err == nil {
		t.Fatal("old round entered new replica")
	}
}

func TestWorkbookReceiptReplicaGapPagesAndCloneIsolation(t *testing.T) {
	l, staged := ledgerForTest(t, 0)
	for i := 0; i < 64; i++ {
		if err := l.Register(1, targetForTest(8, i, 64, nil)); err != nil {
			t.Fatal(err)
		}
	}
	records := recordsForTest(t, l)
	if len(records) != 66 {
		t.Fatalf("expected epoch +64 targets+accepted, got %d", len(records))
	}
	r := NewReplica(88, staged)
	for i := len(records) - 1; i >= 1; i-- {
		if _, err := r.Accept(records[i]); err != nil {
			t.Fatal(err)
		}
	}
	if r.Cursor() != 0 || r.unresolved != 0 {
		t.Fatal("journal gap advanced visible state")
	}
	if _, err := r.Accept(records[0]); err != nil {
		t.Fatal(err)
	}
	if r.Cursor() != 66 || r.unresolved != 64 {
		t.Fatal("paged/gapped Accepted lost at 64 boundary")
	}
	clone := r.Clone()
	prepared := targetForTest(8, 0, 64, nil)
	prepared.Kind = ReceiptPrepared
	prepared.Outcome = LandingReturned
	if err := l.Prepare(1, prepared); err != nil {
		t.Fatal(err)
	}
	feedReplicaForTest(t, clone, recordsForTest(t, l))
	if clone.unresolved != 63 || r.unresolved != 64 || r.Cursor() != 66 {
		t.Fatal("clone modified another replica")
	}
	before := clone.Cursor()
	feedReplicaForTest(t, clone, recordsForTest(t, l))
	if clone.Cursor() != before {
		t.Fatal("duplicate journal reapplied target")
	}
	conflict := records[2]
	conflict.SceneID = 2
	if _, err := clone.Accept(conflict); err == nil {
		t.Fatal("journal cursor accepted conflicting content")
	}
}

func TestWorkbookReceiptBootstrapAndSceneIDsRejectInvalid(t *testing.T) {
	for _, item := range []PendingItem{{1, 149, 60000}, {1, 1, 0}, {1, 1, 60001}, {1, 1, 160000}} {
		if _, err := NewLedger(88, 1, []PendingItem{item}); err == nil {
			t.Fatalf("invalid bootstrap accepted %+v", item)
		}
	}
	for _, id := range []uint32{0, 149, 150, 20007} {
		f := targetForTest(8, 0, 1, nil)
		f.SceneID = id
		if f.Validate() == nil {
			t.Fatalf("invalid native scene %d accepted", id)
		}
	}
}

func TestWorkbookReceiptBinaryBoundsAndRoundTrip(t *testing.T) {
	l, _ := ledgerForTest(t, 0)
	if err := l.Register(1, targetForTest(8, 0, 1, nil)); err != nil {
		t.Fatal(err)
	}
	for _, r := range recordsForTest(t, l) {
		b, err := r.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParseReceipt(b)
		if err != nil || !reflect.DeepEqual(parsed, r) {
			t.Fatal("receipt round trip lost identity")
		}
		for _, n := range []int{0, 3, 4, 47, 49} {
			bad := make([]byte, n)
			copy(bad, b)
			if _, err := ParseReceipt(bad); err == nil {
				t.Fatalf("bad length %d accepted", n)
			}
		}
		for _, idx := range []int{0, 4, 7, 38, 39} {
			bad := append([]byte(nil), b...)
			bad[idx] ^= 0xff
			if _, err := ParseReceipt(bad); err == nil {
				t.Fatalf("bad envelope byte %d accepted", idx)
			}
		}
		bad := append([]byte(nil), b...)
		binary.BigEndian.PutUint32(bad[8:], 0)
		if _, err := ParseReceipt(bad); err == nil {
			t.Fatal("zero GameID accepted")
		}
	}
}

func FuzzWorkbookReceiptParser(f *testing.F) {
	r := targetForTest(8, 0, 1, nil)
	b, err := r.MarshalBinary()
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Add([]byte("QDL1"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		r, err := ParseReceipt(data)
		if err != nil {
			return
		}
		encoded, err := r.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := ParseReceipt(encoded)
		if err != nil || parsed != r {
			t.Fatal("accepted frame cannot round-trip")
		}
	})
}

func TestWorkbookReceiptReplicaRejectsOver32DelayedAdmission(t *testing.T) {
	scenes := make([]uint32, 33)
	for i := range scenes {
		scenes[i] = 1
	}
	staged := ExpandPending(7, scenes)
	r := NewReplica(88, staged)
	if _, err := r.Accept(Receipt{Kind: ReceiptEpoch, GameID: 88, Epoch: 1, AuthorID: 1, Cursor: 1}); err != nil {
		t.Fatal(err)
	}
	for i := range staged {
		f := targetForTest(8, i, 33, &staged[i])
		f.Kind = ReceiptTarget
		f.Cursor = uint32(i + 2)
		if _, err := r.Accept(f); err != nil {
			t.Fatal(err)
		}
	}
	accepted := Receipt{Kind: ReceiptAccepted, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 8, Count: 33, Cursor: 35}
	if _, err := r.Accept(accepted); err == nil {
		t.Fatal("replica accepted over-budget delayed pass")
	}
	if r.Cursor() != 34 || r.unresolved != 0 {
		t.Fatal("rejected admission spent physical quota")
	}
}
