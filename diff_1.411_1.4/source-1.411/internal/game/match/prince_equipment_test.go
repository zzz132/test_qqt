package match

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/protocol/game"
)

func TestPrinceEquipmentExactDropRates(t *testing.T) {
	for _, inner := range []bool{false, true} {
		t.Run(fmt.Sprintf("inner=%t", inner), func(t *testing.T) {
			pool := authoreditems.TigerArmorPool(inner)
			counts := make(map[uint32]int)
			for roll := range 100 {
				counts[princeEquipmentForRoll(inner, roll)]++
			}
			for i, want := range [...]int{15, 10, 20, 20, 5, 30} {
				if got := counts[pool[i]]; got != want {
					t.Errorf("item %d: got %d%%, want %d%%", pool[i], got, want)
				}
			}
		})
	}
}

func TestPrinceEquipmentGuaranteedOneCityItemAndPickupAuthority(t *testing.T) {
	for _, inner := range []bool{false, true} {
		for _, owner := range []uint16{1, 9, 57, 283, 19996} {
			for humans := 1; humans <= 4; humans++ {
				t.Run(fmt.Sprintf("inner=%t/owner=%d/humans=%d", inner, owner, humans), func(t *testing.T) {
					mapID, bossID, hp := uint32(217), jiePrinceID, uint8(5)
					if inner {
						mapID, bossID, hp = 218, GoldenPrinceID, 10
					}
					var players []CompetitiveParticipant
					for i := 1; i <= humans; i++ {
						players = append(players, CompetitiveParticipant{PlayerID: owner + uint16(i) - 1, RoleID: 1, TeamID: 1})
					}
					b, err := NewCompetitiveBattleWithRuleConfig(77, mapID, owner, players, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossID: bossID, BossEntityIDs: []uint16{30001}})
					if err != nil {
						t.Fatal(err)
					}
					start := time.Now().Add(-2 * time.Minute)
					if inner {
						b.StartGoldenPrinceClock(start, 2000)
					} else {
						b.StartJiePrinceClock(start, 2000)
					}
					for remaining := hp - 1; remaining > 0; remaining-- {
						tick := uint32(2000 + int(hp-remaining)*6000)
						at := start.Add(time.Duration(tick-2000) * time.Millisecond)
						ok := false
						if inner {
							ok, _ = b.RecordGoldenPrinceHit(owner, 30001, remaining, tick, at)
						} else {
							ok = b.RecordJiePrinceHit(owner, 30001, remaining, tick, at)
						}
						if !ok {
							t.Fatalf("hit %d rejected", remaining)
						}
					}
					pool := authoreditems.TigerArmorPool(inner)
					draw := b.princeEquipmentLocked()
					if !slices.Contains(pool[:], draw) {
						t.Fatalf("bad draw %d", draw)
					}
					if ok, err := b.RecordBossPermanentItemPickup(owner, 70000, draw, 20, 20); err != nil || ok {
						t.Fatalf("pre-victory loot accepted: %t %v", ok, err)
					}
					victory := func(cells []game.GameItem) (CompetitiveResolution, []game.GameItem, error) {
						if inner {
							return b.RecordGoldenPrinceVictory(owner, 30001, 80000, cells)
						}
						return b.RecordJiePrinceVictory(owner, 30001, 80000, cells)
					}
					if _, _, err := victory(nil); err == nil {
						t.Fatal("insufficient cells accepted")
					}
					if draw != b.princeEquipmentLocked() {
						t.Fatal("retry rerolled gear")
					}
					cells := make([]game.GameItem, 32)
					for i := range cells {
						cells[i] = game.GameItem{Row: byte(i / 15), Col: byte(i % 15)}
					}
					result, drops, err := victory(cells)
					if err != nil || !result.NewlyConcluded {
						t.Fatalf("victory: %+v %v", result, err)
					}
					var gear []uint32
					for _, d := range drops {
						if authoreditems.IsTigerArmor(d.ItemID) {
							gear = append(gear, d.ItemID)
						}
					}
					if len(gear) != 1 || gear[0] != draw {
						t.Fatalf("wanted exactly one item %d per match, got %v", draw, gear)
					}
					if got := b.CollectedBossItemsForSettlement()[owner]; got[draw] != 0 {
						t.Fatalf("unpicked gear automatically awarded: %v", got)
					}
					if ok, _ := b.RecordBossPermanentItemPickup(owner, 80001, draw, 20, 20); ok {
						t.Fatal("equipment picked before placement confirmation")
					}
					placement := game.GameItem{ItemID: draw, Row: 0, Col: 0}
					if _, err := b.ConfirmPrinceEquipmentPlacement(owner, 80000, placement); err != nil {
						t.Fatal(err)
					}
					moved := placement
					moved.Col = 2
					frozen, err := b.ConfirmPrinceEquipmentPlacement(owner, 80000, moved)
					if err != nil || frozen != placement {
						t.Fatalf("replay moved equipment: %v %v", frozen, err)
					}
					if ok, _ := b.RecordBossPermanentItemPickup(owner, 80002, draw, 100, 100); ok {
						t.Fatal("equipment picked from an unconfirmed cell")
					}
					collector := owner + uint16(humans) - 1
					for _, outsider := range []uint16{0, 19995, 20000, 20001, 30001, 65535} {
						if ok, _ := b.RecordBossPermanentItemPickup(outsider, 80003, draw, 20, 20); ok {
							t.Fatalf("non-participant %d collected equipment", outsider)
						}
					}
					if ok, err := b.RecordBossPermanentItemPickup(collector, 80003, draw, 20, 20); err != nil || !ok {
						t.Fatalf("free pickup %d: %t %v", draw, ok, err)
					}
					if ok, _ := b.RecordBossPermanentItemPickup(collector, 80003, draw, 20, 20); ok {
						t.Fatal("duplicate pickup accepted")
					}
					if ok, _ := b.RecordBossPermanentItemPickup(owner, 80103, draw, 20, 20); ok {
						t.Fatal("excess copy accepted")
					}
					other := authoreditems.TigerArmorPool(!inner)
					if ok, _ := b.RecordBossPermanentItemPickup(owner, 81000, other[0], 60, 60); ok {
						t.Fatal("opposite city item accepted")
					}
					got := b.CollectedBossItemsForSettlement()[collector]
					if got[draw] != 1 {
						t.Fatalf("collected gear %v", got)
					}
					if owner != collector && b.CollectedBossItemsForSettlement()[owner][draw] != 0 {
						t.Fatal("peer pickup also awarded the owner")
					}
					if again, extra, err := victory(cells); err != nil || again.NewlyConcluded || len(extra) != 0 {
						t.Fatalf("victory replay created loot: %v %v", extra, err)
					}
				})
			}
		}
	}
}
