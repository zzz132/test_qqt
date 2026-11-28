package itemdelivery

import "testing"

func TestBrawlWavesFourGroupsRetryAndMigration(t *testing.T) {
	const seed = 123
	l, err := NewLedger(88, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	l.ConfigureSupply(seed, 1018, false, BirdTransformationPolicy{BrawlSupplyFlag | BrawlTransformMask, 2})
	if !l.brawl.Enabled || l.journal[1].Validate() != nil {
		t.Fatal("missing policy")
	}
	scenes := [4]uint32{101, BrawlChoice(seed, 1, 1), BrawlChoice(seed, 1, 2), BrawlChoice(seed, 1, 3)}
	var frames [4]Receipt
	for g, id := range scenes {
		frames[g] = Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: 4, Slot: uint16(g), SceneID: id, Col: byte(g), SceneTimeMS: 30000}
		if err = l.Register(1, frames[g]); err != nil {
			t.Fatal(err)
		}
	}
	for g, f := range frames {
		f.Kind = ReceiptPrepared
		f.Outcome = LandingCreated
		f.SceneTimeMS = 35000
		if g == 2 {
			f.Outcome = LandingReturned
		}
		if err = l.Prepare(1, f); err != nil {
			t.Fatal(err)
		}
		cursor := l.Cursor()
		if err = l.Prepare(1, f); err != nil || l.Cursor() != cursor {
			t.Fatal("duplicate landing advanced wave")
		}
	}
	if l.brawl.Done != 11 || l.brawl.Held != 0 || l.brawl.Wave != 1 {
		t.Fatal(l.brawl)
	}
	if err = l.ChangeAuthority(2); err != nil {
		t.Fatal(err)
	}
	f := frames[2]
	f.Epoch = 2
	f.AuthorID = 2
	f.Sequence = 2
	f.Slot = 0
	f.Count = 1
	f.SceneTimeMS = 40000
	if err = l.Register(2, f); err != nil {
		t.Fatal("returned group lost across migration", err)
	}
	f.Kind = ReceiptPrepared
	f.Outcome = LandingCreated
	f.SceneTimeMS = 45000
	if err = l.Prepare(2, f); err != nil {
		t.Fatal(err)
	}
	if l.brawl.Wave != 2 || l.brawl.Done != 0 {
		t.Fatal(l.brawl)
	}
	f = Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 2, AuthorID: 2, Sequence: 3, Count: 1, SceneID: 101, SceneTimeMS: 59999}
	if err = l.Register(2, f); err == nil {
		t.Fatal("wave before 60 seconds")
	}
	f.SceneTimeMS = 60000
	if err = l.Register(2, f); err != nil {
		t.Fatal(err)
	}
	f.Sequence = 4
	f.Col = 1
	if err = l.Register(2, f); err == nil {
		t.Fatal("duplicate group admitted")
	}
	f.Sequence = 5
	f.SceneID = 6
	if err = l.Register(2, f); err == nil {
		t.Fatal("unrequested max-stat refill")
	}
	replica := NewReplica(88, nil)
	for _, record := range l.journal {
		if _, err = replica.Accept(record); err != nil {
			t.Fatal("replay", err)
		}
	}
	if replica.Cursor() != l.Cursor() {
		t.Fatal("replay diverged")
	}
	l.End()
	if err = l.Register(2, f); err == nil {
		t.Fatal("closed round supplied")
	}
}

func TestBrawlChoicesAndBlockedGroups(t *testing.T) {
	seen := [4]map[uint32]bool{}
	for g := 1; g < 4; g++ {
		seen[g] = map[uint32]bool{}
	}
	var checksum uint32
	for seed := uint32(1); seed <= 64; seed++ {
		for wave := uint32(1); wave <= 100; wave++ {
			for g := 1; g < 4; g++ {
				id := BrawlChoice(seed, wave, g)
				if BrawlGroup(id) != g {
					t.Fatal(seed, wave, g, id)
				}
				seen[g][id] = true
				checksum = checksum*33 + id
			}
		}
	}
	if len(seen[1]) != 3 || len(seen[2]) != 2 || len(seen[3]) != 3 {
		t.Fatal(seen)
	}
	t.Logf("Go/C++ choice checksum %08x", checksum)
	if checksum != 0xef1e6c35 {
		t.Fatal("Go/C++ choice contract changed")
	}
	w := NewBrawlWave(123, false)
	if w.Available(0, 29999) || !w.Available(0, 30000) {
		t.Fatal("30 second threshold")
	}
	// No cell means no admission; the same choices remain until actually sent.
	for _, now := range []uint32{30000, 90000, 180000} {
		if !w.Available(3, now) || BrawlChoice(w.Seed, w.Wave, 3) != BrawlChoice(123, 1, 3) {
			t.Fatal("clock rerolled blocked supply")
		}
	}
	for g := 0; g < 4; g++ {
		id := uint32(101)
		if g > 0 {
			id = BrawlChoice(123, 1, g)
		}
		if !w.Admit(id, 0, 180000) {
			t.Fatal("partial admission")
		}
		w.Result(id, 0, uint32(190000-g*10000), true)
	}
	if w.Wave != 7 {
		t.Fatal("reordered late landings caused catchup burst", w)
	}
}

func TestFixedBrawlTripKeepsReturnsAndOpeningReserveForNextSlot(t *testing.T) {
	const seed = 123
	staged := []PendingItem{{Ordinal: 1, SceneID: 1, DueMS: 60000}, {Ordinal: 2, SceneID: 8, DueMS: 60000}}
	l, err := NewBrawlLedger(88, 1, staged)
	if err != nil {
		t.Fatal(err)
	}
	l.ConfigureSupply(seed, 1018, false, BirdTransformationPolicy{Mask: BrawlSupplyFlag})
	makeBatch := func(author uint16, epoch, seq, now uint32, targets ...Receipt) []Receipt {
		for i := range targets {
			r := &targets[i]
			r.Kind, r.GameID, r.AuthorID, r.Epoch = ReceiptRegister, 88, author, epoch
			r.Sequence, r.SceneTimeMS = seq, now
			r.Count, r.Slot, r.Col = uint16(len(targets)), uint16(i), byte(i)
		}
		return targets
	}
	admit := func(batch []Receipt) {
		t.Helper()
		for _, r := range batch {
			if err := l.Register(r.AuthorID, r); err != nil {
				t.Fatal("could not start trip", r, err)
			}
		}
	}
	land := func(r Receipt, now uint32, outcome LandingOutcome) {
		t.Helper()
		r.Kind, r.SceneTimeMS, r.Outcome = ReceiptPrepared, now, outcome
		if err := l.Prepare(r.AuthorID, r); err != nil {
			t.Fatal("could not record landing", r, err)
		}
	}
	acceptOnly := func(now, seq, scene uint32) error {
		r := makeBatch(1, 1, seq, now, Receipt{SceneID: scene})[0]
		return l.Register(1, r)
	}
	action, special, stat := BrawlChoice(seed, 1, 1), BrawlChoice(seed, 1, 2), BrawlChoice(seed, 1, 3)
	if acceptOnly(29999, 1, action) == nil || acceptOnly(30000, 2, 109) == nil {
		t.Fatal("admitted an early trip or transformation")
	}
	first := makeBatch(1, 1, 3, 30000, Receipt{SceneID: action}, Receipt{SceneID: special})
	admit(first)
	land(first[0], 34000, LandingCreated)
	land(first[1], 34000, LandingReturned)
	if acceptOnly(34001, 4, special) == nil || acceptOnly(59999, 5, stat) == nil {
		t.Fatal("split or returned group started another trip before the next slot")
	}
	if err := l.ChangeAuthority(2); err != nil {
		t.Fatal(err)
	}
	second := makeBatch(2, 2, 1, 60000, Receipt{SceneID: BrawlChoice(seed, 2, 1)}, Receipt{SceneID: special},
		Receipt{SceneID: stat}, Receipt{Ordinal: 1, SceneID: 1, DueMS: 60000}, Receipt{Ordinal: 2, SceneID: 8, DueMS: 60000})
	admit(second)
	for i, r := range second {
		outcome := LandingCreated
		if i == 4 {
			outcome = LandingReturned
		}
		land(r, 65000, outcome)
	}
	retry := Receipt{Ordinal: 2, SceneID: 8, DueMS: 60000}
	early := makeBatch(2, 2, 2, 65001, retry)[0]
	if l.Register(2, early) == nil {
		t.Fatal("opening reserve started a separate trip")
	}
	third := makeBatch(2, 2, 3, 90000, Receipt{SceneID: BrawlChoice(seed, 3, 1)}, Receipt{SceneID: BrawlChoice(seed, 3, 2)},
		Receipt{SceneID: BrawlChoice(seed, 3, 3)}, retry)
	admit(third)
	land(third[3], 94000, LandingCreated)
	if !l.ordinalSpent[1] || !l.ordinalSpent[2] {
		t.Fatal("opening reserve was not conserved")
	}
}

func TestBrawlOverflowBeyondNativeWindow(t *testing.T) {
	scenes := make([]uint32, 67)
	for i := range scenes {
		scenes[i] = 1
	}
	staged := ExpandPending(123, scenes)
	if _, err := NewLedger(88, 1, staged); err == nil {
		t.Fatal("ordinary ledger widened")
	}
	l, err := NewBrawlLedger(88, 1, staged)
	if err != nil {
		t.Fatal(err)
	}
	l.ConfigureSupply(123, 1018, false, BirdTransformationPolicy{BrawlSupplyFlag | BrawlTransformMask, 3})
	f := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: 1, Ordinal: 67, SceneID: 1, DueMS: staged[66].DueMS, SceneTimeMS: 150000}
	if err = l.Register(1, f); err != nil {
		t.Fatal("tail ordinal lost", err)
	}
	f.Kind = ReceiptPrepared
	f.Outcome = LandingCreated
	if err = l.Prepare(1, f); err != nil || !l.ordinalSpent[67] {
		t.Fatal("tail creation not conserved", err)
	}
	var sum uint32
	for _, p := range ExpandPending(123, make([]uint32, 128)) {
		sum = sum*33 + p.DueMS
	}
	if sum != 0xb3534410 {
		t.Fatal("native due-time contract changed", sum)
	}
}
