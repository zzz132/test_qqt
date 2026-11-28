package itemdelivery

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestBoxQuotaScalingAndSchedule(t *testing.T) {
	for _, c := range []struct{ players, lo, hi int }{{2, 8, 14}, {4, 14, 22}, {6, 19, 31}, {8, 24, 39}} {
		lo, hi := BoxTotalRange(c.players)
		if lo != c.lo || hi != c.hi {
			t.Fatalf("players %d: range %d..%d", c.players, lo, hi)
		}
	}
	for players := 1; players <= 8; players++ {
		for seed := uint32(1); seed <= 512; seed++ {
			p, err := BuildBox(Map{ID: 1401, NativeRule: 8, HiddenCapacity: 92}, Options{ItemSeed: seed, Participants: players})
			if err != nil {
				t.Fatal(err)
			}
			total := len(p.Pending)
			lo, hi := BoxTotalRange(players)
			if total < lo || total > hi || len(p.Hidden) != 0 {
				t.Fatalf("players %d: total %d outside %d..%d", players, total, lo, hi)
			}
			counts := map[uint32]int{}
			early, late, opening := 0, 0, 0
			for i, item := range p.Pending {
				counts[item.SceneID]++
				if item.DueMS == 0 {
					opening++
				}
				if item.DueMS < 120000 {
					early++
				} else {
					late++
				}
				if item.DueMS > 220000 || i > 0 && item.DueMS < p.Pending[i-1].DueMS {
					t.Fatal("invalid schedule", p.Pending)
				}
			}
			if opening < 2 || opening > 3 || late <= early {
				t.Fatal("supply must accelerate after two minutes", p.Pending)
			}
			for _, r := range BoxRanges() {
				if counts[r.SceneID] < 1 || players == 8 && (counts[r.SceneID] < r.Minimum || counts[r.SceneID] > r.Maximum) {
					t.Fatalf("invalid six-type quota %+v", counts)
				}
			}
			p2, _ := BuildBox(Map{ID: 1401, NativeRule: 8, HiddenCapacity: 0}, Options{ItemSeed: seed, Participants: players})
			if !reflect.DeepEqual(p.Pending, p2.Pending) {
				t.Fatal("wall capacity changed ground supply")
			}
		}
	}
}

func TestBoxLiveLimitRetirementMigrationAndEnd(t *testing.T) {
	scenes := make([]uint32, 14)
	for i := range scenes {
		scenes[i] = 1
	}
	staged := ExpandBoxPending(7, scenes)
	l, err := NewBoxLedger(88, 1, staged)
	if err != nil {
		t.Fatal(err)
	}
	frames := make([]Receipt, 8)
	for i := 0; i < 8; i++ {
		f := targetForTest(uint32(i+1), 0, 1, &staged[i])
		f.Row = uint8(i / 15)
		f.Col = uint8(i % 15)
		f.SceneTimeMS = 230000
		frames[i] = f
		err = l.Register(1, f)
		if i < 7 && err != nil {
			t.Fatal(err)
		}
		if i == 7 && err == nil {
			t.Fatal("eighth live pickup admitted")
		}
		if i < 7 {
			f.Kind = ReceiptPrepared
			f.Outcome = LandingCreated
			if err = l.Prepare(1, f); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = l.ChangeAuthority(2); err != nil {
		t.Fatal(err)
	}
	f := frames[7]
	f.Epoch = 2
	f.AuthorID = 2
	if l.Register(2, f) == nil {
		t.Fatal("migration reset seven-item cap")
	}
	r := frames[0]
	r.Kind = ReceiptRetire
	r.Outcome = LandingCreated
	if err = l.Retire(1, r); err != nil {
		t.Fatal(err)
	}
	if err = l.Register(2, f); err != nil {
		t.Fatal("retirement failed to free one slot", err)
	}
	if l.Register(2, f) != nil {
		t.Fatal("duplicate registration must be idempotent")
	}
	l.End()
	if l.Register(2, f) == nil {
		t.Fatal("ended round generated pickup")
	}
}

func TestBoxRejectsOrdinaryAndPrematureTargets(t *testing.T) {
	staged := ExpandBoxPending(9, []uint32{1, 1, 1, 1, 1, 1, 1, 1})
	l, _ := NewBoxLedger(88, 1, staged)
	if l.Register(1, targetForTest(1, 0, 1, nil)) == nil {
		t.Fatal("unbudgeted ordinary pickup admitted")
	}
	f := targetForTest(2, 0, 1, &staged[7])
	f.SceneTimeMS = 0
	if l.Register(1, f) == nil {
		t.Fatal("future pickup admitted")
	}
	f.SceneTimeMS = 240000
	if l.Register(1, f) == nil {
		t.Fatal("pickup admitted at timeout")
	}
	// The old profile must retain its original strict schedule.
	if _, err := NewLedger(88, 1, staged); err == nil {
		t.Fatal("box schedule leaked into ordinary ledger")
	}
}

// Optional deterministic vectors are consumed by the compiled x86 production
// header fixture; no client executable or account database is needed.
func TestBoxNativeScheduleVectors(t *testing.T) {
	type vector struct {
		Seed    uint32
		Scenes  []uint32
		Pending []PendingItem
	}
	var rows []vector
	for _, seed := range []uint32{1, 7, 0xffffffff, 0xb08b1e55} {
		for _, n := range []int{8, 14, 22, 24, 39} {
			var scenes []uint32
			rr := BoxRanges()
			for i := 0; i < n; i++ {
				scenes = append(scenes, rr[i%len(rr)].SceneID)
			}
			rows = append(rows, vector{seed, scenes, ExpandBoxPending(seed, scenes)})
		}
	}
	if path := os.Getenv("QQT_BOX_SCHEDULE_VECTORS"); path != "" {
		b, _ := json.MarshalIndent(rows, "", "  ")
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
