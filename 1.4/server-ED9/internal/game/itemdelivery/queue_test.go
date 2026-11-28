package itemdelivery

import (
	"encoding/json"
	"reflect"
	"testing"
)

func queuedPlan(t *testing.T) *Queue {
	t.Helper()
	p, err := Build(testMap(1018, "match", 4, 30), Options{125, 2, false})
	if err != nil {
		t.Fatal(err)
	}
	q, err := NewQueue(p, "test-round")
	if err != nil {
		t.Fatal(err)
	}
	return q
}
func freeTestCells(count int) []Cell {
	cells := make([]Cell, count)
	for i := range cells {
		cells[i] = Cell{byte(i / 15), byte(i % 15)}
	}
	return cells
}
func finishedIDs(b *Batch) []uint32 {
	ids := []uint32{}
	for _, target := range b.Targets {
		ids = append(ids, target.Ordinal)
	}
	return ids
}
func assertStateConserved(t *testing.T, q *Queue) {
	t.Helper()
	state := q.Checkpoint()
	if _, err := Restore(state); err != nil {
		t.Fatal(err)
	}
	counts := countMap(state.Plan.Hidden)
	for i := range state.States {
		counts[state.Plan.Pending[i].SceneID]++
	}
	if !reflect.DeepEqual(counts, countMap(state.Plan.Quota)) {
		t.Fatal("state lost or duplicated quota")
	}
}

func TestWorkbookQueueCapacityLandingAndRepeatedTriggers(t *testing.T) {
	q := queuedPlan(t)
	before := q.Checkpoint()
	if b, err := q.BeginPass(59999, freeTestCells(64), 0, false); err != nil || b != nil {
		t.Fatal("started before any due item")
	}
	if b, err := q.BeginPass(150000, nil, 0, false); err != nil || b != nil {
		t.Fatal("empty map offered a drop")
	}
	if b, err := q.BeginPass(150000, freeTestCells(64), 64, false); err != nil || b != nil {
		t.Fatal("combined capacity overflow")
	}
	if b, err := q.BeginPass(150000, freeTestCells(64), 0, true); err != nil || b != nil {
		t.Fatal("overwrote live native bird")
	}
	b, err := q.BeginPass(150000, freeTestCells(64), OverflowPerPass(q.state.Plan.Seed, 150000)-1, false)
	if err != nil || b == nil || len(b.Targets) != 1 {
		t.Fatalf("combined ordinary limit: %+v %v", b, err)
	}
	if b2, err := q.BeginPass(180000, freeTestCells(64), 0, false); err != nil || b2 != nil {
		t.Fatal("duplicate trigger replaced flight")
	}
	if q.state.States[b.Targets[0].Ordinal-1] != Flying {
		t.Fatal("dispatch receipt counted as landed")
	}
	if changed, err := q.FinishPass(b.PassKey, finishedIDs(b)); err != nil || !changed {
		t.Fatal("landing failed")
	}
	checkpoint := q.Checkpoint()
	if changed, err := q.FinishPass(b.PassKey, finishedIDs(b)); err != nil || changed || !reflect.DeepEqual(checkpoint, q.Checkpoint()) {
		t.Fatal("duplicate landing changed quota")
	}
	for now := uint32(210000); ; now += 30000 {
		b, err = q.BeginPass(now, freeTestCells(64), 0, false)
		if err != nil {
			t.Fatal(err)
		}
		if b == nil {
			break
		}
		if len(b.Targets) > 2 {
			t.Fatal("overflow pass exceeds two")
		}
		if _, err = q.FinishPass(b.PassKey, finishedIDs(b)); err != nil {
			t.Fatal(err)
		}
		assertStateConserved(t, q)
	}
	for _, status := range q.state.States {
		if status != Landed {
			t.Fatal("quota failed to drain")
		}
	}
	if len(before.Plan.Pending) != len(q.state.States) {
		t.Fatal("queue resized")
	}
}

func TestWorkbookQueueBlockedLandingsRetryOnlyAfterDefiniteFinish(t *testing.T) {
	q := queuedPlan(t)
	b, err := q.BeginPass(150000, freeTestCells(4), 0, false)
	if err != nil || b == nil || len(b.Targets) != 2 {
		t.Fatalf("expected a mixed two-item landing: %+v %v", b, err)
	}
	receipts := []uint32{b.Targets[0].Ordinal}
	if _, err = q.FinishPass(b.PassKey, receipts); err != nil {
		t.Fatal(err)
	}
	for i, target := range b.Targets {
		want := Pending
		if i == 0 {
			want = Landed
		}
		if q.state.States[target.Ordinal-1] != want {
			t.Fatal("lost unsent remainder")
		}
	}
	next, err := q.BeginPass(180000, freeTestCells(4), 0, false)
	if err != nil || next == nil {
		t.Fatal(err)
	}
	for _, target := range next.Targets {
		if target.Ordinal == receipts[0] {
			t.Fatal("landed item retried")
		}
	}
	snapshot := q.Checkpoint()
	if changed, err := q.FinishPass(b.PassKey, finishedIDs(b)); changed || err != nil || !reflect.DeepEqual(snapshot, q.Checkpoint()) {
		t.Fatal("late old receipt consumed next batch")
	}
	assertStateConserved(t, q)
}

func TestWorkbookQueuePauseEndAndReplayHostCheckpoint(t *testing.T) {
	q := queuedPlan(t)
	q.SetPaused(true)
	if b, err := q.BeginPass(150000, freeTestCells(64), 0, false); err != nil || b != nil {
		t.Fatal("paused queue dispatched")
	}
	if q.state.LastSceneMS != 0 {
		t.Fatal("paused queue advanced its scene clock")
	}
	q.SetPaused(false)
	b, err := q.BeginPass(150000, freeTestCells(5), 0, false)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(q.Checkpoint())
	if err != nil {
		t.Fatal(err)
	}
	var snapshot Checkpoint
	if err = json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	peer, err := Restore(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if dup, err := peer.BeginPass(150000, freeTestCells(64), 0, false); err != nil || dup != nil {
		t.Fatal("new authority replaced in-flight bird")
	}
	ids := finishedIDs(b)
	if _, err = q.FinishPass(b.PassKey, ids); err != nil {
		t.Fatal(err)
	}
	if _, err = peer.FinishPass(b.PassKey, ids); err != nil {
		t.Fatal(err)
	}
	a, err := q.BeginPass(180000, freeTestCells(64), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err = peer.BeginPass(180000, freeTestCells(64), 0, false)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("replay or host checkpoint changed next pass")
	}
	peer.End()
	if !peer.state.Ended || peer.state.Active != nil {
		t.Fatal("end left work alive")
	}
	for _, status := range peer.state.States {
		if status == Pending || status == Flying {
			t.Fatal("end leaked pending items")
		}
	}
	if b, err := peer.BeginPass(210000, freeTestCells(64), 0, false); err != nil || b != nil {
		t.Fatal("ended queue dispatched")
	}
	peer.SetPaused(false)
	assertStateConserved(t, peer)
	fresh := queuedPlan(t)
	if fresh.state.Ended || fresh.state.LastBatchID != 0 {
		t.Fatal("new match inherited old state")
	}
}

func TestWorkbookQueueNegativeReceiptsSnapshotsAndAliasing(t *testing.T) {
	q := queuedPlan(t)
	for _, cells := range [][]Cell{{{13, 0}}, {{0, 15}}, {{0, 0}, {0, 0}}} {
		before := q.Checkpoint()
		if _, err := q.BeginPass(150000, cells, 0, false); err == nil || !reflect.DeepEqual(before, q.Checkpoint()) {
			t.Fatal("invalid cells accepted or changed checkpoint")
		}
	}
	if _, err := q.BeginPass(150000, freeTestCells(2), 65, false); err == nil {
		t.Fatal("excess ordinary count accepted")
	}
	b, err := q.BeginPass(150000, freeTestCells(2), 0, false)
	if err != nil || b == nil {
		t.Fatal(err)
	}
	if _, err := q.BeginPass(149999, freeTestCells(2), 0, false); err == nil {
		t.Fatal("reverse time accepted")
	}
	for _, ids := range [][]uint32{{0}, {999}, {b.Targets[0].Ordinal, b.Targets[0].Ordinal}} {
		before := q.Checkpoint()
		if _, err = q.FinishPass(b.PassKey, ids); err == nil || !reflect.DeepEqual(before, q.Checkpoint()) {
			t.Fatal("invalid receipt changed state")
		}
	}
	for _, mutate := range []func(*Checkpoint){
		func(s *Checkpoint) { s.States[0] = "unknown" },
		func(s *Checkpoint) { s.States = s.States[1:] },
		func(s *Checkpoint) { s.Active = nil },
		func(s *Checkpoint) { s.Active.Targets[0].SceneID = 20007 },
		func(s *Checkpoint) { s.Active.Targets[0].Cell.Row = 13 },
		func(s *Checkpoint) { s.Active.Targets = append(s.Active.Targets, s.Active.Targets[0]) },
		func(s *Checkpoint) { s.Ended = true },
		func(s *Checkpoint) { s.Plan.Hidden[0].Quantity++ },
	} {
		state := q.Checkpoint()
		mutate(&state)
		if _, err := Restore(state); err == nil {
			t.Fatal("corrupt checkpoint accepted")
		}
	}
	copy := q.Checkpoint()
	copy.Plan.Quota[0].Quantity++
	copy.Active.Targets[0].SceneID = 20007
	b.Targets[0].SceneID = 20007
	if q.Checkpoint().Active.Targets[0].SceneID == 20007 {
		t.Fatal("caller mutated private queue")
	}
	assertStateConserved(t, q)
}

func TestWorkbookQueueRejectsCrossRoundLandingReplay(t *testing.T) {
	first := queuedPlan(t)
	old, err := first.BeginPass(150000, freeTestCells(2), 0, false)
	if err != nil || old == nil {
		t.Fatal(err)
	}
	// Deliberately reuse identical map, seed and plan digest; the round token
	// is the only difference. Neither batch ordinal nor digest alone suffices.
	next, err := NewQueue(first.state.Plan, "another-round")
	if err != nil {
		t.Fatal(err)
	}
	current, err := next.BeginPass(150000, freeTestCells(2), 0, false)
	if err != nil || current == nil {
		t.Fatal(err)
	}
	before := next.Checkpoint()
	if changed, err := next.FinishPass(old.PassKey, finishedIDs(old)); changed || err == nil || !reflect.DeepEqual(before, next.Checkpoint()) {
		t.Fatal("previous round consumed this round's quota")
	}
	wrong := current.PassKey
	wrong.PlanDigest[0] ^= 1
	if changed, err := next.FinishPass(wrong, finishedIDs(current)); changed || err == nil {
		t.Fatal("different plan accepted")
	}
	if _, err := NewQueue(first.state.Plan, ""); err == nil {
		t.Fatal("empty round identity accepted")
	}
}
