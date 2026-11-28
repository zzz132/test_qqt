package itemdelivery

import "testing"

func TestDesertOpeningSupplyFitsOriginalWalls(t *testing.T) {
	for _, tc := range []struct {
		id       uint32
		capacity int
		boss     bool
	}{{304, 56, false}, {310, 74, false}, {311, 134, false}, {310, 74, true}, {311, 134, true}} {
		m := Map{ID: tc.id, Family: "desert", NativeRule: 1, HiddenCapacity: tc.capacity, BossAvailable: true,
			BaseQuota: []Count{{1, 8}, {2, 8}, {3, 8}, {6, 4}, {27, 2}, {104, 1}}}
		for seed := uint32(1); seed <= 40; seed++ {
			plan, err := Build(m, Options{ItemSeed: seed, Participants: 2, BossActive: tc.boss})
			if err != nil {
				t.Fatal(err)
			}
			var counts [150]int
			total, transformations := 0, 0
			for _, c := range plan.Hidden {
				counts[c.SceneID] = c.Quantity
				total += c.Quantity
				if isTransformation(c.SceneID) {
					transformations += c.Quantity
				}
			}
			if total > tc.capacity || len(plan.Pending) != 0 {
				t.Fatalf("map %d boss %t: hidden=%d pending=%v", tc.id, tc.boss, total, plan.Pending)
			}
			if tc.boss {
				for _, id := range []uint32{6, 7, 8} {
					if counts[id] < 5 || counts[id] > 7 {
						t.Fatalf("map %d full stat %d count %d", tc.id, id, counts[id])
					}
				}
				if counts[27] < 3 || counts[27] > 4 || transformations != 0 {
					t.Fatalf("map %d Boss darts=%d transforms=%d", tc.id, counts[27], transformations)
				}
			} else if transformations < 1 || transformations > 3 || counts[101] != 0 || counts[114] != 0 ||
				(tc.capacity == 56 && (total != 56 || counts[1] != 11 || counts[2] != 11 || counts[3] != 13)) {
				t.Fatalf("map %d PvP opening counts %v", tc.id, plan.Hidden)
			}
		}
	}
}

func TestDesertBirdUsesSceneWindowsAndOptionalTransform(t *testing.T) {
	ledger, err := NewLedger(88, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	ledger.ConfigureSupply(1, 304, false, BirdTransformationPolicy{DesertSupplyFlag | desertTransformMask, 1})
	if err = ledger.journal[1].Validate(); err != nil {
		t.Fatal(err)
	}
	batch := func(seq, when uint32, ids ...uint32) error {
		for i, id := range ids {
			r := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: seq, Count: uint16(len(ids)), Slot: uint16(i), SceneID: id, Row: uint8(seq), Col: uint8(i), SceneTimeMS: when}
			if err := ledger.Register(1, r); err != nil {
				return err
			}
		}
		return nil
	}
	if batch(1, 29999, 1) == nil || batch(2, 31000, 1, 2, 2, 27, 27) != nil || batch(3, 59999, 1) == nil ||
		batch(4, 60000, 104, 104) == nil || batch(5, 60000, 114) == nil || batch(6, 60000, 104, 1) != nil {
		t.Fatal("desert supply violated a window, count or transformation constraint")
	}
}
