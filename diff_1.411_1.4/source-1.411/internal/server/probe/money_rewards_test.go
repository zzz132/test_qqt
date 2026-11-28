package probe

import (
	"qqtang/internal/game/activities"
	"qqtang/internal/game/moneyreward"
	"qqtang/internal/server/gm"
	"testing"
	"time"
)

func TestMoneyGMNextBattleSnapshot(t *testing.T) {
	s, actor, b := journeyDailyFixture(t)
	s.config.GMSettings = gm.NewSettingsStore("")
	c := s.moneyRewardConfig()
	c.Competitive.DailyLimit = 7
	c.Competitive.Win = 9
	if err := s.config.GMSettings.UpdateMoneyRewards(c, 0); err != nil {
		t.Fatal(err)
	}
	// Existing fixture policy predates configuration and must keep defaults.
	if s.competitiveMoneyPolicy(actor).DailyLimit != 50000 {
		t.Fatal("old battle reread GM")
	}
	p := s.buildWorkbookExperiencePolicy(time.Now(), 101, b.Participants())
	if p.Money.DailyLimit != 7 || p.Money.Win != 9 {
		t.Fatal("new battle missed GM")
	}
}

func TestMoneyAllFormalAdventureStarts(t *testing.T) {
	s := &Server{}
	defaults := moneyreward.Default()
	for _, route := range activities.AdventureRoutes() {
		p := s.adventureMoneyPolicyForMap(route.FirstMap)
		if p.Ground || p.N != defaults.AdventureCoinRoutes[route.ID] || p.DailyLimit != 50000 || p.RoundLimit != 5000 {
			t.Fatalf("route%d policy %+v", route.ID, p)
		}
	}
	if s.adventureMoneyPolicyForMap(1602).Ground {
		t.Fatal("midroute start acquired full-route reward")
	}
}

func TestAdventureMoneyGMChangeAppliesToNextRoute(t *testing.T) {
	s, _, battle, _ := adventurePenaltyParty(t, 1)
	s.config.GMSettings = gm.NewSettingsStore("")
	const firstMap = 1649
	battle.PinMoneyPolicy(s.adventureMoneyPolicyForMap(firstMap))
	c := s.moneyRewardConfig()
	c.AdventureCoinRoutes[12], c.AdventureDailyLimit = 7, 1
	if err := s.config.GMSettings.UpdateMoneyRewards(c, 0); err != nil {
		t.Fatal(err)
	}
	next := s.adventureMoneyPolicyForMap(firstMap)
	if next.Ground || next.N != 7 || next.DailyLimit != 1 {
		t.Fatal("next route missed new GM settings", next)
	}
	if p, ok := battle.MoneyPolicy(); !ok || p.N != 4 || p.DailyLimit != 50000 {
		t.Fatal("running route changed", p)
	}
}
