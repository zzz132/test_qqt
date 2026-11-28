package match

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/protocol/game"
)

func TestGoldenPrinceDirectCoinsAcceptedHitsAndVictory(t *testing.T) {
	for _, count := range []int{1, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var participants []CompetitiveParticipant
			for i := 1; i <= count; i++ {
				participants = append(participants, CompetitiveParticipant{UIN: uint32(1000 + i), PlayerID: uint16(i), RoleID: 1, TeamID: 1})
			}
			b, err := NewCompetitiveBattleWithRuleConfig(77, 218, 1, participants, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossID: GoldenPrinceID, BossEntityIDs: []uint16{30001}, TeamCoinsDirect: true, TeamCoinPool: 1, BossCoinPools: map[uint16]uint32{30001: 0}})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if !b.StartGoldenPrinceClock(start, 2000) {
				t.Fatal("clock")
			}
			b.goldenPrincePetCard = 28086
			if _, ok := b.ConfirmGoldenPrinceHit(2, 30001, 9, goldenTick(6), start.Add(6*time.Second)); ok {
				t.Fatal("nonowner accepted")
			}
			for hp := uint8(9); hp >= 1; hp-- {
				seconds := int(10-hp) * 6
				for replay := 0; replay < 2; replay++ {
					result, ok := b.ConfirmGoldenPrinceHit(1, 30001, hp, goldenTick(seconds), start.Add(time.Duration(seconds)*time.Second))
					if !ok || len(result.Loot) != 1 || result.Loot[0] != uint32(sceneelement.Experience100) {
						t.Fatalf("hit hp%d replay%d: %+v %t", hp, replay, result, ok)
					}
				}
			}
			if b.teamCoinPotential != 901 || b.bossSceneItemCapacity[uint32(sceneelement.SugarCoin100)] != 0 {
				t.Fatal("hit replay minted money or retained native money")
			}
			if count == 4 {
				if _, err := b.RecordDeath(4); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := b.RecordGoldenPrinceVictory(1, 30001, goldenTick(60), nil); err == nil || b.teamCoinPotential != 901 {
				t.Fatal("failed placement changed pool")
			}
			cells := make([]game.GameItem, 32)
			result, drops, err := b.RecordGoldenPrinceVictory(1, 30001, goldenTick(60), cells)
			if err != nil || !result.NewlyConcluded {
				t.Fatal(result, err)
			}
			counts := map[uint32]int{}
			for _, item := range drops {
				counts[item.ItemID]++
			}
			if counts[uint32(sceneelement.SugarCoin100)] != 0 || counts[uint32(sceneelement.Experience100)] != 2*count || counts[28086] != 1 || counts[b.princeEquipmentLocked()] != 1 {
				t.Fatalf("non-money victory loot changed: %v", counts)
			}
			total := 2 * uint32(901+count*200)
			for i := 1; i <= count; i++ {
				want := total / uint32(count)
				if uint32(i) <= total%uint32(count) {
					want++
				}
				if b.DirectCoinShare(uint16(i), uint32(1000+i)) != want {
					t.Fatalf("player%d directShare=%v want%d", i, b.DirectCoinShare(uint16(i), uint32(1000+i)), want)
				}
			}
			pool := b.teamCoinPool
			if again, items, err := b.RecordGoldenPrinceVictory(1, 30001, goldenTick(61), cells); err != nil || again.NewlyConcluded || len(items) != 0 || b.teamCoinPool != pool {
				t.Fatal("duplicate victory minted money")
			}
		})
	}
}

func TestGoldenPrinceDirectCoinsHealThenSameHPDoesNotMint(t *testing.T) {
	b, start := goldenFixture(t)
	if err := b.configureDirectCoins(CompetitiveRuleConfig{TeamCoinsDirect: true}); err != nil {
		t.Fatal(err)
	}
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	for _, step := range []struct {
		hp      uint8
		seconds int
	}{{9, 6}, {8, 12}} {
		if _, ok := b.ConfirmGoldenPrinceHit(1, 30001, step.hp, goldenTick(step.seconds), at(step.seconds)); !ok {
			t.Fatal("initial hit rejected")
		}
	}
	if b.teamCoinPotential != 200 {
		t.Fatal("two new lows must generate 200", b.teamCoinPool)
	}
	// Register and confirm an actual blood cast, then consume its live cell.
	cast := GoldenPrinceCast{Skill: GoldenBlood, Tick: goldenTick(15), First: true}
	b.PollGoldenPrinceCasts(at(15))
	bags := []game.NPCSkillItem{{SceneID: 0x4b80, Row: 2, Col: 3}}
	b.RegisterGoldenPrincePlacement(cast, bags)
	if _, ok := b.ResolveGoldenPrincePlacement(1, cast, bags, at(23)); !ok {
		t.Fatal("blood placement rejected")
	}
	if hp, ok := b.ConsumeGoldenPrinceBlood(1, goldenTick(33), cast.Tick, 2, 3, true, at(33)); !ok || hp != 9 {
		t.Fatal("real heal failed", hp, ok)
	}
	for replay := 0; replay < 2; replay++ {
		confirmation, ok := b.ConfirmGoldenPrinceHit(1, 30001, 8, goldenTick(48), at(48))
		if !ok || len(confirmation.Loot) != 0 {
			t.Fatal("healed HP repeated a native reward", confirmation, ok)
		}
		if b.teamCoinPotential != 200 || b.droppedSceneItems[uint32(sceneelement.Experience100)] != 2 {
			t.Fatal("healed HP minted direct money or XP")
		}
	}
	if _, ok := b.ConfirmGoldenPrinceHit(1, 30001, 7, goldenTick(54), at(54)); !ok || b.teamCoinPotential != 300 {
		t.Fatal("new lowest HP did not generate exactly one reward")
	}
}

func TestPrinceDirectCoinsFailedRoundDoesNotPayPendingHitMoney(t *testing.T) {
	for _, golden := range []bool{false, true} {
		t.Run(fmt.Sprint(golden), func(t *testing.T) {
			boss := jiePrinceID
			mapID := uint32(217)
			if golden {
				boss = GoldenPrinceID
				mapID = 218
			}
			b, err := NewCompetitiveBattleWithRuleConfig(77, mapID, 1, []CompetitiveParticipant{{UIN: 1001, PlayerID: 1, RoleID: 1, TeamID: 1}}, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossID: boss, BossEntityIDs: []uint16{30001}, TeamCoinsDirect: true, BossCoinPools: map[uint16]uint32{30001: 0}})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if golden {
				b.StartGoldenPrinceClock(start, 2000)
				if _, ok := b.ConfirmGoldenPrinceHit(1, 30001, 9, 8000, start.Add(6*time.Second)); !ok {
					t.Fatal("hit")
				}
			} else {
				b.StartJiePrinceClock(start, 2000)
				if !b.RecordJiePrinceHit(1, 30001, 4, 8000, start.Add(6*time.Second)) {
					t.Fatal("hit")
				}
			}
			if b.DirectCoinShare(1, 1001) != 0 {
				t.Fatal("unconcluded battle exposed payable share")
			}
			if _, err := b.ConcludeTimeout(); err != nil {
				t.Fatal(err)
			}
			if b.DirectCoinShare(1, 1001) != 0 {
				t.Fatal("failed round paid pending Boss money")
			}
			if _, err := b.ConcludeTimeout(); err != nil || b.DirectCoinShare(1, 1001) != 0 {
				t.Fatal("timeout replay changed share")
			}
		})
	}
}
