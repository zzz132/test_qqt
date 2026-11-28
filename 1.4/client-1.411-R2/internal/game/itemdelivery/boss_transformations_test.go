package itemdelivery

import "testing"

func TestBossTransformationsHiddenAndPool(t *testing.T) {
	for _, id := range []uint32{11, 12, 102, 104, 124, 411, 510, 511, 512, 513, 905, 906, 910} {
		family := "water"
		if id == 411 {
			family = "mine"
		}
		if id >= 510 && id <= 513 {
			family = "snow"
		}
		if id >= 900 {
			family = "pig"
		}
		for seed := uint32(1); seed <= 128; seed++ {
			for players := 1; players <= 5; players++ {
				for _, scale := range []int{1, 2} {
					m := Map{ID: id, Family: family, NativeRule: 1, BossAvailable: true, HiddenCapacity: 40, QuantityMultiplier: scale, BaseQuota: []Count{{1, 10}, {2, 10}, {3, 10}, {109, 7}, {114, 7}}}
					p, err := Build(m, Options{seed, players, true})
					if err != nil {
						t.Fatal(id, err)
					}
					n := 0
					for _, c := range p.Hidden {
						if isTransformation(c.SceneID) {
							n += c.Quantity
							if BossTransformationMask(id)&(1<<(c.SceneID-101)) == 0 {
								t.Fatal("illegal type", id, c)
							}
						}
					}
					if n != BossTransformationCount(id, seed) {
						t.Fatal("hidden count", id, n)
					}
					for _, c := range p.Pending {
						if isTransformation(c.SceneID) {
							t.Fatal("transform deferred", id, c)
						}
					}
					if err := p.Validate(); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
}
func TestBossTransformationScopeAndInsufficientWalls(t *testing.T) {
	for _, id := range []uint32{211, 212, 216, 701, 702, 1, 301} {
		if len(BossTransformationPool(id)) != 0 {
			t.Fatal("map gained transforms", id)
		}
	}
	m := Map{ID: 411, Family: "mine", NativeRule: 1, BossAvailable: true, HiddenCapacity: 1, QuantityMultiplier: 2, BaseQuota: []Count{{1, 10}}}
	if _, err := Build(m, Options{1, 1, true}); err == nil {
		t.Fatal("impossible wall guarantee accepted")
	}
	input := []Count{{109, 5}, {114, 4}}
	m.HiddenCapacity = 40
	for _, o := range []Options{{1, 2, false}} {
		got := applyBossTransformations(m, o, input)
		if got[0] != input[0] || got[1] != input[1] {
			t.Fatal("ordinary rule changed")
		}
	}
}
func TestLiveSupplyBudgetAndServerPolicy(t *testing.T) {
	for seed := uint32(1); seed <= 16; seed++ {
		for _, n := range []int{1, 2, 3, 64} {
			l, err := NewLedger(88, 1, nil)
			if err != nil {
				t.Fatal(err)
			}
			l.ConfigureSupply(seed, 411, true)
			replica := NewReplica(88, nil)
			for _, record := range l.journal {
				if _, err := replica.Accept(record); err != nil {
					t.Fatal("AI policy replay", err)
				}
			}
			if replica.Clone().Cursor() != 2 {
				t.Fatal("policy lost on clone")
			}
			policy := l.journal[1]
			wire, err := policy.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseReceipt(wire)
			if err != nil || got != policy {
				t.Fatal(got, err)
			}
			var regErr error
			for i := 0; i <= n; i++ {
				scene := uint32(1)
				if i == 0 {
					scene = 104
				}
				regErr = l.Register(1, Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: uint16(n + 1), Slot: uint16(i), SceneID: scene, Row: uint8(i / 15), Col: uint8(i % 15), SceneTimeMS: 30000})
			}
			if (regErr == nil) != (n <= OverflowPerPass(seed, 30000)) {
				t.Fatal("budget", seed, n, regErr)
			}
		}
	}
	for _, scene := range []uint32{104, 109, 114} {
		l, _ := NewLedger(88, 1, nil)
		l.ConfigureSupply(1, 411, true)
		r := Receipt{Kind: ReceiptRegister, GameID: 88, Epoch: 1, AuthorID: 1, Sequence: 1, Count: 1, SceneID: scene, SceneTimeMS: 30000}
		err := l.Register(1, r)
		if (err == nil) != (scene == 104) {
			t.Fatal("pool", scene, err)
		}
		if err == nil {
			r.Sequence = 2
			r.Col = 1
			r.SceneTimeMS = 30001
			if l.Register(1, r) == nil {
				t.Fatal("cadence bypassed")
			}
		}
	}
}
