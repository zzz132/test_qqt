package mapdata

import (
	"fmt"
	"reflect"
	"testing"
)

// These IDs are the original eighty cards, not any later preview catalog.
func TestOrdinaryPetOriginalQuantityAllEightyCards(t *testing.T) {
	cases := 0
	for _, level := range []byte{0, 4, 9, 255} {
		t.Run(fmt.Sprint(level), func(t *testing.T) {
			for id := uint32(28001); id <= 28080; id++ {
				for _, quantity := range []uint16{1, 2, 255, 65535} {
					raw := AdventureStageRule{MapID: 1804}
					group := AdventureNPCDropGroup{BossID: 31039, DropCount: 1, DropChance: 100,
						NormalItems: []AdventureNPCDropItem{{ItemID: id, Quantity: quantity, Weight: 1, Kind: "pet-card"}}}
					for seed := uint32(1); seed <= 4; seed++ {
						want := raw.SelectNPCDropInventory(group, seed)
						got := raw.WithDropQuantityBonuses(level, true).SelectNPCDropInventory(group, seed)
						if len(want) != 1 || want[0].Quantity != quantity {
							t.Fatalf("invalid original fixture id=%d quantity=%d: %+v", id, quantity, want)
						}
						if !reflect.DeepEqual(got, want) {
							t.Fatalf("id=%d quantity=%d seed=%d level=%d selected quantity changed: got=%+v want=%+v", id, quantity, seed, level, got, want)
						}
						twice := raw.WithDropQuantityBonuses(level, true).WithDropQuantityBonuses(level, true)
						if again := twice.SelectNPCDropInventory(group, seed); !reflect.DeepEqual(again, want) {
							t.Fatalf("repeated policy changed card=%d: %+v", id, again)
						}
						contest := twice.WithDropQuantityBonuses(level, false)
						if got := contest.SelectNPCDropInventory(group, seed); !reflect.DeepEqual(got, want) {
							t.Fatalf("contest reset changed card=%d: %+v", id, got)
						}
						cases++
					}
				}
			}
		})
	}
	t.Logf("all 80 original cards, four saved difficulty values, four selected quantities: %d unchanged seeded cases", cases)
}

func TestOrdinaryActualDolphinSingleCardSameTenPercentDecisions(t *testing.T) {
	rules := loadLostForestRules(t)
	raw, ok := rules.Stage(1804)
	if !ok {
		t.Fatal("actual forest map1804 missing")
	}
	var group AdventureNPCDropGroup
	for _, candidate := range raw.NPCDropGroups {
		if candidate.BossID == 31039 {
			group = candidate
			break
		}
	}
	if group.PetDrop == nil || group.PetDrop.ItemID != 28052 || group.PetDrop.ChancePercent != 10 {
		t.Fatalf("actual dolphin rule changed: %+v", group.PetDrop)
	}
	ordinary := raw.WithDropQuantityBonuses(255, true)
	fallback := group
	fallback.PetDrop = nil
	hits := 0
	for seed := uint32(1); seed <= 20000; seed++ {
		before := raw.SelectNPCDropInventory(group, seed)
		after := ordinary.SelectNPCDropInventory(group, seed)
		hit := len(before) == 1 && before[0].ItemID == 28052
		afterHit := len(after) == 1 && after[0].ItemID == 28052
		if hit != afterHit {
			t.Fatalf("seed%d dolphin success decision changed", seed)
		}
		if hit {
			hits++
			if before[0].Quantity != 1 || !reflect.DeepEqual(before, after) {
				t.Fatalf("seed%d dolphin quantity changed: before=%+v after=%+v", seed, before, after)
			}
		} else if want := ordinary.SelectNPCDropInventory(fallback, seed); !reflect.DeepEqual(after, want) {
			t.Fatalf("seed%d failed dolphin changed material/book fallback: got=%+v want=%+v", seed, after, want)
		}
	}
	if hits < 1800 || hits > 2200 {
		t.Fatalf("10%% deterministic sample outside expected band: %d/20000", hits)
	}
	t.Logf("actual map1804/NPC31039: same 20000 seed decisions, %d dolphin hits, quantity1; coefficient10 not multiplied by map multiplier3", hits)
}
