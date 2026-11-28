package activities

import (
	"reflect"
	"testing"
	"time"
)

func TestStarfleeceWeekendDefaultsBeijingBoundaries(t *testing.T) {
	cfg := StarfleeceActivity()
	for _, boss := range cfg.BossDrops.Bosses {
		for _, drop := range boss.Drops {
			base := uint32(2)
			if drop.MapID == 218 || drop.MapID == 310 {
				base = 4
			}
			for _, tc := range []struct {
				instant string
				factor  uint32
			}{
				{"2026-11-20T15:59:59Z", 1}, {"2026-11-20T16:00:00Z", 2},
				{"2026-11-21T16:00:00Z", 2}, {"2026-11-22T15:59:59Z", 2}, {"2026-11-22T16:00:00Z", 1},
			} {
				at, _ := time.Parse(time.RFC3339, tc.instant)
				rule := DropRule{Quantity: drop.Quantity, WeekendQuantities: drop.WeekendQuantities}
				if drop.ChanceBPS != 5000 || rule.QuantityAt(at) != base*tc.factor {
					t.Fatalf("map %d at %s: chance=%d quantity=%d", drop.MapID, tc.instant, drop.ChanceBPS, rule.QuantityAt(at))
				}
			}
		}
	}
}

func TestStarfleeceWeekendFillPreservesGMOverrides(t *testing.T) {
	cfg := StarfleeceActivity()
	for bi := range cfg.BossDrops.Bosses {
		for di := range cfg.BossDrops.Bosses[bi].Drops {
			cfg.BossDrops.Bosses[bi].Drops[di].WeekendQuantities = WeekendQuantities{}
		}
	}
	zero, custom := uint32(0), uint32(7)
	cfg.BossDrops.Bosses[0].Drops[0].SaturdayQuantity = &zero
	cfg.BossDrops.Bosses[0].Drops[0].SundayQuantity = &custom
	cfg.BossDrops.Bosses[0].Drops[1].Enabled = false
	cfg.BossDrops.Bosses[1].Drops[0].Quantity = 0
	if !cfg.AddStarfleeceWeekendQuantities() {
		t.Fatal("missing active rule was not migrated")
	}
	if *cfg.BossDrops.Bosses[0].Drops[0].SaturdayQuantity != 0 || *cfg.BossDrops.Bosses[0].Drops[0].SundayQuantity != 7 ||
		cfg.BossDrops.Bosses[0].Drops[1].SaturdayQuantity != nil || cfg.BossDrops.Bosses[1].Drops[0].SundayQuantity != nil ||
		*cfg.BossDrops.Bosses[1].Drops[1].SaturdayQuantity != 8 || cfg.AddStarfleeceWeekendQuantities() {
		t.Fatal("GM overrides/disabled rules/idempotence changed")
	}
	before := cfg
	cfg.DropEnabled = false
	before.DropEnabled = false
	if cfg.AddStarfleeceWeekendQuantities() || !reflect.DeepEqual(cfg, before) {
		t.Fatal("closed activity changed")
	}
}
