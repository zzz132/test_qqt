package mapdata

import (
	"os"
	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
	"testing"
)

func TestBossTransformationRealMaps(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("requires read-only client map fixtures")
	}
	c, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	maps, plans := 0, 0
	for _, id := range c.AllCompetitiveIDs() {
		m, _ := c.CompetitiveMap(id)
		if len(m.BossCandidates) == 0 {
			continue
		}
		maps++
		for players := 1; players <= 5; players++ {
			for seed := uint32(1); seed <= 64; seed++ {
				roll, err := m.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players, BossActive: true})
				if err != nil {
					t.Fatal(id, err)
				}
				p := roll.WorkbookPlan
				if p == nil {
					t.Fatal("missing plan", id)
				}
				plans++
				total, hidden := 0, 0
				for _, q := range p.Quota {
					if sceneelement.IsTransformationPickup(sceneelement.ID(q.SceneID)) {
						total += q.Quantity
						if itemdelivery.BossTransformationMask(id)&(1<<(q.SceneID-101)) == 0 {
							t.Fatal("unexpected type", id, q)
						}
					}
				}
				for _, q := range p.Hidden {
					if sceneelement.IsTransformationPickup(sceneelement.ID(q.SceneID)) {
						hidden += q.Quantity
					}
				}
				expected := itemdelivery.BossTransformationCount(id, seed)
				if total != expected || hidden != expected {
					t.Fatalf("map=%d players=%d seed=%d total=%d hidden=%d expected=%d", id, players, seed, total, hidden, expected)
				}
				for _, q := range p.Pending {
					if sceneelement.IsTransformationPickup(sceneelement.ID(q.SceneID)) {
						t.Fatal("transform deferred to ordinary bird", id, q)
					}
				}
			}
		}
	}
	t.Logf("validated %d BOSS maps, %d single/multiplayer plans", maps, plans)
}
