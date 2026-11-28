package match

import (
	"qqtang/internal/game/moneyreward"
	"testing"
	"time"
)

func TestMoneyCompetitiveSnapshotIsDetached(t *testing.T) {
	b, err := NewCompetitiveBattle(1, 101, 1, []CompetitiveParticipant{{UIN: 1, PlayerID: 1, RoleID: 1, TeamID: 1}, {UIN: 2, PlayerID: 2, RoleID: 1, TeamID: 2}})
	if err != nil {
		t.Fatal(err)
	}
	p := moneyreward.Default().Competitive
	got := b.PinExperiencePolicy(time.Now(), func(time.Time, uint32, []CompetitiveParticipant) CompetitiveExperiencePolicySnapshot {
		return CompetitiveExperiencePolicySnapshot{Money: &p}
	})
	p.DailyLimit = 1
	got.Money.DailyLimit = 2
	next, _ := b.ExperiencePolicy()
	if next.Money.DailyLimit != 50000 {
		t.Fatal("mutable frozen money snapshot")
	}
}

func TestMoneyAdventureDirectPolicyFrozenAcrossStages(t *testing.T) {
	players := []AdventureParticipant{{UIN: 1, PlayerID: 1, TeamID: 1}}
	b, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	c := moneyreward.Default()
	c.AdventureCoinRoutes[12] = 3
	p := c.Adventure(12)
	b.PinMoneyPolicy(p)
	c.AdventureCoinRoutes[12], c.AdventureDailyLimit, c.AdventureRoundLimit = 8, 1, 1
	b.RecordNPCDeath(0)
	if err = b.AdvanceStageWithRule(1650, 2, 1, 1, players); err != nil {
		t.Fatal(err)
	}
	b.PinMoneyPolicy(c.Adventure(12))
	b.RecordNPCDeath(0)
	b.BeginFinalStageVictory()
	p, _ = b.MoneyPolicy()
	if p.Ground || p.N != 3 || p.DailyLimit != 50000 || p.RoundLimit != 5000 || p.DirectAmount() != 600 {
		t.Fatal("midroute policy changed", p)
	}
}

func TestMoneyAdventureHistoricalGroundSnapshotIsNotRepinnedAsDirect(t *testing.T) {
	players := []AdventureParticipant{{UIN: 1, PlayerID: 1, TeamID: 1}}
	b, err := NewAdventureBattleWithStage(1, 1649, 1, 1, 1, players)
	if err != nil {
		t.Fatal(err)
	}
	legacy := moneyreward.Adventure{Ground: true, N: 4, DailyLimit: 50000, RoundLimit: 5000}
	b.PinMoneyPolicy(legacy)
	b.PinMoneyPolicy(moneyreward.Default().Adventure(12))
	p, ok := b.MoneyPolicy()
	if !ok || p != legacy || p.DirectAmount() != 0 || p.UnitValue() != 100 {
		t.Fatal("historical ground snapshot was converted", p)
	}
}
