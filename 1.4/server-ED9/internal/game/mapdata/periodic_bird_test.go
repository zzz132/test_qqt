package mapdata

import (
	"os"
	"qqtang/internal/game/itemdelivery"
	"testing"
)

func TestPeriodicBirdUsesAuthoredMapPools(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("requires read-only map fixtures")
	}
	c, e := LoadCatalog(root)
	if e != nil {
		t.Fatal(e)
	}
	rules, e := LoadDefaultCompetitiveMapRules()
	if e != nil {
		t.Fatal(e)
	}
	if e = c.ApplyCompetitiveMapRules(rules); e != nil {
		t.Fatal(e)
	}
	enabled, disabled := 0, 0
	for _, id := range c.AllCompetitiveIDs() {
		m, _ := c.CompetitiveMap(id)
		mask := m.OrdinaryBirdTransformationMask(false)
		if mask == 0 {
			disabled++
		} else {
			enabled++
			if m.NativeRule != 1 && m.NativeRule != 4 {
				t.Fatal("wrong dispatcher", id)
			}
		}
		if m.NativeRule == 4 {
			if mask != itemdelivery.BrawlSupplyFlag {
				t.Fatal("missing brawl groups", id)
			}
			continue
		}
		var wantBossMask uint32
		if m.NativeRule == 1 {
			wantBossMask = itemdelivery.BossTransformationMask(id)
			if m.Family == "desert" && (id == 310 || id == 311) {
				wantBossMask = itemdelivery.DesertSupplyFlag
			}
		}
		if got := m.OrdinaryBirdTransformationMask(true); got != wantBossMask {
			t.Fatalf("map %d Boss bird policy: %#x, want %#x", id, got, wantBossMask)
		}
	}
	for _, id := range []uint32{201, 601, 701, 1401} {
		m, ok := c.CompetitiveMap(id)
		if ok && m.OrdinaryBirdTransformationMask(false) != 0 {
			t.Fatal("added transformations to excluded map", id)
		}
	}
	if enabled == 0 || disabled == 0 {
		t.Fatal("empty map coverage", enabled, disabled)
	}
	t.Logf("authored pools: %d enabled maps, %d excluded maps", enabled, disabled)
}
