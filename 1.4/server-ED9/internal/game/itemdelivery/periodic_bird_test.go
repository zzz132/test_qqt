package itemdelivery

import "testing"

func TestPeriodicBirdMapKinds(t *testing.T) {
	for _, tc := range []struct {
		m    Map
		boss bool
		mask uint32
	}{
		{Map{ID: 1, NativeRule: 1, BaseQuota: []Count{{104, 1}, {107, 1}, {1, 20}}}, false, (1 << 3) | (1 << 6)},
		{Map{ID: 411, NativeRule: 1}, true, BossTransformationMask(411)},
		{Map{ID: 510, Family: "snow", NativeRule: 1}, false, 0x23c9},
		{Map{ID: 510, Family: "snow", NativeRule: 1}, true, BossTransformationMask(510)},
		{Map{ID: 901, Family: "pig", NativeRule: 1, BaseQuota: []Count{{115, 2}}}, false, 1 << 14},
		{Map{ID: 601, NativeRule: 1}, true, 0},
		{Map{ID: 701, NativeRule: 2, BaseQuota: []Count{{104, 1}}}, false, 0},
		{Map{ID: 1001, NativeRule: 4}, false, BrawlSupplyFlag},
		{Map{ID: 1401, NativeRule: 8, BaseQuota: []Count{{115, 4}}}, false, 0},
	} {
		if got := OrdinaryBirdTransformationMask(tc.m, tc.boss); got != tc.mask {
			t.Fatalf("map %d boss %v: %x want %x", tc.m.ID, tc.boss, got, tc.mask)
		}
	}
}

func TestPeriodicBirdCadenceAndPersistentGroundObjects(t *testing.T) {
	l, _ := NewLedger(88, 1, nil)
	l.ConfigureSupply(1, 411, true)
	replica := NewReplica(88, nil)
	for _, f := range l.journal {
		if _, err := replica.Accept(f); err != nil {
			t.Fatal(err)
		}
	}
	if l.journal[1].DueMS != 30000 {
		t.Fatal("missing periodic policy")
	}
	for seq := uint32(1); seq <= 8; seq++ {
		r := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: seq, Count: 1, SceneID: 104, SceneTimeMS: seq * 30000}
		early := r
		early.SceneTimeMS--
		if l.Register(1, early) == nil {
			t.Fatal("early wave", seq)
		}
		if err := l.Register(1, r); err != nil {
			t.Fatal(seq, err)
		}
		cursor := l.Cursor()
		if err := l.Register(1, r); err != nil || l.Cursor() != cursor {
			t.Fatal("duplicate admission", err)
		}
		result := r
		result.Kind = ReceiptPrepared
		result.Outcome = LandingCreated
		if err := l.Prepare(1, result); err != nil {
			t.Fatal(err)
		}
		// Deliberately never retire the preceding ground objects. This may not
		// prevent the next 30-second transformation from being admitted.
	}
	if l.reservedRetirements != 8 {
		t.Fatal("unexpected object lifetime count", l.reservedRetirements)
	}
	for _, f := range l.journal[2:] {
		if _, err := replica.Accept(f); err != nil {
			t.Fatal(err)
		}
	}
	if replica.Cursor() != l.Cursor() {
		t.Fatal("AI/replay journal diverged")
	}
}

func TestPeriodicBirdRejectsMissingExtraAndWrongTransformation(t *testing.T) {
	for _, ids := range [][]uint32{{1}, {104, 104}, {109}, {104, 1, 1, 1}} {
		l, _ := NewLedger(88, 1, nil)
		l.ConfigureSupply(1, 411, true)
		var err error
		for i, id := range ids {
			err = l.Register(1, Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: uint16(len(ids)), Slot: uint16(i), SceneID: id, Col: uint8(i), SceneTimeMS: 30000})
		}
		if err == nil {
			t.Fatal("accepted invalid wave", ids)
		}
	}
	l, _ := NewLedger(88, 1, []PendingItem{{Ordinal: 1, SceneID: 104, DueMS: 60000}})
	l.ConfigureSupply(1, 1, false, BirdTransformationPolicy{Mask: 1 << 3, InitialCount: 1})
	r := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: 1, Ordinal: 1, SceneID: 104, DueMS: 60000, SceneTimeMS: 60000}
	if err := l.Register(1, r); err != nil {
		t.Fatal("initial transformation reserve", err)
	}
	r.Kind = ReceiptPrepared
	r.Outcome = LandingReturned
	if err := l.Prepare(1, r); err != nil {
		t.Fatal(err)
	}
	if l.ordinalSpent[1] {
		t.Fatal("failed landing spent the reserve")
	}
	r.Kind = ReceiptRegister
	r.Outcome = 0
	r.Sequence = 2
	r.SceneTimeMS = 90000
	if err := l.Register(1, r); err != nil {
		t.Fatal("returned reserve unavailable", err)
	}
}

func TestPeriodicPolicyWireBoundsAndLegacy(t *testing.T) {
	for _, n := range []uint16{0, 2, 3, 259, 260} {
		f := Receipt{Kind: ReceiptSupply, GameID: 1, Epoch: 1, Cursor: 1, Count: n, SceneID: 1 << 3, DueMS: 30000}
		if (f.Validate() == nil) != (n <= 259) {
			t.Fatal(n)
		}
		if n <= 259 {
			b, e := f.MarshalBinary()
			if e != nil {
				t.Fatal(e)
			}
			g, e := ParseReceipt(b)
			if e != nil || g != f {
				t.Fatal(g, e)
			}
		}
	}
	f := Receipt{Kind: ReceiptSupply, GameID: 1, Epoch: 1, Cursor: 1, Count: 2, SceneID: 1 << 3}
	if f.Validate() != nil {
		t.Fatal("legacy policy rejected")
	}
	f.DueMS = 15000
	if f.Validate() == nil {
		t.Fatal("unrecognized cadence accepted")
	}
}
