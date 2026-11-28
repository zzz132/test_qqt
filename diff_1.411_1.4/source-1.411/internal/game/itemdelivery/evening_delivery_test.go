package itemdelivery

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestEveningWorkbookQuotaConservation(t *testing.T) {
	for _, m := range []Map{{ID: 901, Family: "pig", NativeRule: 1, HiddenCapacity: 100, BossAvailable: true}, {ID: 1001, NativeRule: 4, HiddenCapacity: 130, BossAvailable: true}, {ID: 212, NativeRule: 1, HiddenCapacity: 100, BossAvailable: true}, {ID: 216, NativeRule: 1, HiddenCapacity: 100, BossAvailable: true}} {
		for seed := uint32(1); seed <= 256; seed++ {
			normal, err := Build(m, Options{ItemSeed: seed, Participants: 5})
			if err != nil {
				t.Fatal(err)
			}
			boss, err := Build(m, Options{ItemSeed: seed, Participants: 5, BossActive: true})
			if err != nil {
				t.Fatal(err)
			}
			_, ranges := WorkbookRanges(m)
			for _, r := range ranges {
				var n, b int
				for _, c := range normal.Quota {
					if c.SceneID == r.SceneID || (normal.WorkbookCell == "C8" && r.SceneID == 101 && isTransformation(c.SceneID)) {
						n += c.Quantity
					}
				}
				for _, c := range boss.Quota {
					if c.SceneID == r.SceneID || (normal.WorkbookCell == "C8" && r.SceneID == 101 && isTransformation(c.SceneID)) {
						b += c.Quantity
					}
				}
				minimum := r.Minimum
				if n < minimum || n > r.Maximum {
					t.Fatalf("map%d scene%d=%d", m.ID, r.SceneID, n)
				}
				want := n
				if BossDoubles(r.SceneID) {
					want *= 2
				}
				if b != want {
					t.Fatalf("scene%d boss=%d want%d", r.SceneID, b, want)
				}
			}
			for _, p := range []Plan{normal, boss} {
				if err := p.Validate(); err != nil {
					t.Fatal(err)
				}
				again, err := Build(m, Options{ItemSeed: seed, Participants: p.Participants, BossActive: p.Boss})
				if err != nil || !reflect.DeepEqual(p, again) {
					t.Fatal("same seed changed plan")
				}
			}
		}
		if _, err := Build(m, Options{ItemSeed: 1, Participants: 6, BossActive: true}); err == nil {
			t.Fatal("six-player boss admitted")
		}
	}
}

func TestEveningQueueSharedBudgetAndExplicitLanding(t *testing.T) {
	p, err := Build(Map{ID: 1001, NativeRule: 4, HiddenCapacity: 30}, Options{ItemSeed: 7, Participants: 8})
	if err != nil {
		t.Fatal(err)
	}
	q, err := NewQueue(p, "round-17")
	if err != nil {
		t.Fatal(err)
	}
	cells := make([]Cell, 64)
	for i := range cells {
		cells[i] = Cell{byte(i / 15), byte(i % 15)}
	}
	if b, err := q.BeginPass(150000, cells, 64, false); err != nil || b != nil {
		t.Fatal("full ordinary budget dispatched staged items")
	}
	b, err := q.BeginPass(150000, cells, 0, false)
	if err != nil || b == nil || len(b.Targets) != OverflowPerPass(p.Seed, 150000) {
		t.Fatalf("shared budget %+v %v", b, err)
	}
	if other, err := q.BeginPass(180000, cells, 0, false); err != nil || other != nil {
		t.Fatal("unresolved bird overlapped")
	}
	if ok, err := q.FinishPass(b.PassKey, []uint32{b.Targets[0].Ordinal}); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := q.FinishPass(b.PassKey, nil); err != nil || ok {
		t.Fatal("duplicate completed landing changed quota")
	}
	state := q.Checkpoint()
	if state.States[b.Targets[0].Ordinal-1] != Landed || state.States[b.Targets[1].Ordinal-1] != Pending {
		t.Fatal("explicit results not conserved")
	}
	b, err = q.BeginPass(180000, cells, 0, false)
	if err != nil || b == nil || len(b.Targets) > 2 {
		t.Fatal("retry exceeded staged budget")
	}
	q.End()
	for _, s := range q.Checkpoint().States {
		if s == Pending || s == Flying {
			t.Fatal("end leaked pending quota")
		}
	}
}

func TestEveningLedgerReorderDuplicateMigration(t *testing.T) {
	staged := ExpandPending(17, []uint32{1, 4})
	l, err := NewLedger(91, 1, staged)
	if err != nil {
		t.Fatal(err)
	}
	frames := make([]Receipt, 2)
	for i, p := range staged {
		frames[i] = Receipt{Kind: ReceiptRegister, GameID: 91, Epoch: 1, AuthorID: 1, Sequence: 8, Count: 2, Slot: uint16(i), Ordinal: uint16(p.Ordinal), SceneID: p.SceneID, DueMS: p.DueMS, Row: 2, Col: byte(i + 1), SceneTimeMS: 150000}
	}
	if err = l.Register(1, frames[1]); err != nil {
		t.Fatal(err)
	}
	if l.Cursor() != 1 {
		t.Fatal("partial offer journaled")
	}
	if err = l.Register(1, frames[0]); err != nil {
		t.Fatal(err)
	}
	before := l.Cursor()
	if err = l.Register(1, frames[0]); err != nil || l.Cursor() != before {
		t.Fatal("duplicate registered twice")
	}
	if err = l.ChangeAuthority(2); err != nil {
		t.Fatal(err)
	}
	result := frames[0]
	result.Kind = ReceiptPrepared
	result.Outcome = LandingCreated
	if err = l.Prepare(1, result); err == nil {
		t.Fatal("old host created after migration")
	}
	result.Epoch = 2
	if err = l.Prepare(2, result); err != nil {
		t.Fatal(err)
	}
	before = l.Cursor()
	if err = l.Prepare(2, result); err != nil || l.Cursor() != before {
		t.Fatal("duplicate creation")
	}
	result.Outcome = LandingReturned
	if err = l.Prepare(2, result); err == nil {
		t.Fatal("conflicting result accepted")
	}
	records, err := l.RecordsAfter(0, 64)
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("QQT_QDL_VECTOR_OUT"); out != "" {
		var vectors []map[string]any
		for _, r := range append(append([]Receipt(nil), frames...), records...) {
			wire, e := r.MarshalBinary()
			if e != nil {
				t.Fatal(e)
			}
			vectors = append(vectors, map[string]any{"receipt": r, "hex": hex.EncodeToString(wire)})
		}
		encoded, e := json.MarshalIndent(vectors, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(out, encoded, 0600); e != nil {
			t.Fatal(e)
		}
	}
	replica := NewReplica(91, staged)
	for i := len(records) - 1; i >= 1; i-- {
		if _, err = replica.Accept(records[i]); err != nil {
			t.Fatal(err)
		}
	}
	if replica.Cursor() != 0 {
		t.Fatal("missing prefix inferred an outcome")
	}
	applied, err := replica.Accept(records[0])
	if err != nil || len(applied) != len(records) || replica.Authority() != 2 {
		t.Fatalf("resume failed %v", err)
	}
	for _, r := range records {
		if got, err := replica.Accept(r); err != nil || len(got) != 0 {
			t.Fatal("duplicate changed replica")
		}
		b, err := r.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		roundtrip, err := ParseReceipt(b)
		if err != nil || roundtrip != r {
			t.Fatal("wire roundtrip")
		}
	}
	wrong := records[0]
	wrong.GameID++
	if _, err = replica.Accept(wrong); err == nil {
		t.Fatal("old round accepted")
	}
}
