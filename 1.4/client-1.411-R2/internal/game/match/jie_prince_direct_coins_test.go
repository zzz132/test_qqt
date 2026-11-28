package match

import (
	"fmt"
	"testing"
	"time"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/protocol/game"
)

func TestJiePrinceDirectCoinsAcceptedHitsAndVictory(t *testing.T) {
	for _, count := range []int{1, 4} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var participants []CompetitiveParticipant
			for i := 1; i <= count; i++ {
				participants = append(participants, CompetitiveParticipant{UIN: uint32(1000 + i), PlayerID: uint16(i), RoleID: 1, TeamID: 1})
			}
			b, err := NewCompetitiveBattleWithRuleConfig(77, 217, 1, participants, CompetitiveRuleConfig{ConclusionPolicy: CompetitiveConclusionClientRule, Objective: CompetitiveObjectiveBoss, TeamTopology: CompetitiveTeamsCooperative, BossID: jiePrinceID, BossEntityIDs: []uint16{30001}, TeamCoinsDirect: true, TeamCoinPool: 1, BossCoinPools: map[uint16]uint32{30001: 0}})
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			if !b.StartJiePrinceClock(start, 2000) {
				t.Fatal("clock")
			}
			if b.RecordJiePrinceHit(2, 30001, 4, 8000, start.Add(6*time.Second)) {
				t.Fatal("nonowner accepted")
			}
			for hp := uint8(4); hp >= 1; hp-- {
				seconds := int(5-hp) * 6
				tick := uint32(2000 + seconds*1000)
				if !b.RecordJiePrinceHit(1, 30001, hp, tick, start.Add(time.Duration(seconds)*time.Second)) {
					t.Fatal("valid hit", hp)
				}
				if b.RecordJiePrinceHit(1, 30001, hp, tick, start.Add(time.Duration(seconds)*time.Second)) {
					t.Fatal("duplicate hit accepted")
				}
				if err := b.RecordBossSceneDrops(30001, []uint32{uint32(sceneelement.Experience50)}); err != nil {
					t.Fatal(err)
				}
			}
			if b.teamCoinPotential != 401 || b.bossSceneItemCapacity[uint32(sceneelement.SugarCoin100)] != 0 {
				t.Fatal("hit money minted twice or retained native money")
			}
			if count == 4 {
				if _, err := b.RecordDeath(4); err != nil {
					t.Fatal(err)
				}
			}
			if _, _, err := b.RecordJiePrinceVictory(1, 30001, 32000, nil); err == nil || b.teamCoinPotential != 401 {
				t.Fatal("failed placement changed pool")
			}
			cells := make([]game.GameItem, 32)
			result, drops, err := b.RecordJiePrinceVictory(1, 30001, 32000, cells)
			if err != nil || !result.NewlyConcluded {
				t.Fatal(result, err)
			}
			counts := map[uint32]int{}
			for _, item := range drops {
				counts[item.ItemID]++
			}
			if counts[uint32(sceneelement.SugarCoin100)] != 0 || counts[uint32(sceneelement.Experience50)] != 2*count || counts[game.GeneralOrderItemID] != count || counts[b.princeEquipmentLocked()] != 1 {
				t.Fatalf("non-money victory loot changed: %v", counts)
			}
			total := 2 * uint32(401+count*200)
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
			if again, items, err := b.RecordJiePrinceVictory(1, 30001, 33000, cells); err != nil || again.NewlyConcluded || len(items) != 0 || b.teamCoinPool != pool {
				t.Fatal("duplicate victory minted money")
			}
		})
	}
}
