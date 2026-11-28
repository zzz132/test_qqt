package mapdata

import (
	"os"
	"reflect"
	"testing"

	"qqtang/internal/clientdata/sceneelement"
	"qqtang/internal/game/itemdelivery"
)

func TestBrawlInstalledMapsFixedSupply(t *testing.T) {
	root := os.Getenv("QQT_TEST_CLIENT_ROOT")
	if root == "" {
		t.Skip("QQT_TEST_CLIENT_ROOT required")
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
	checked := 0
	for _, id := range c.AllCompetitiveIDs() {
		m, ok := c.CompetitiveMap(id)
		if !ok || m.NativeRule != 4 {
			continue
		}
		checked++
		if m.OrdinaryBirdTransformationMask(false) != itemdelivery.BrawlSupplyFlag {
			t.Fatal("missing groups", id)
		}
		for seed := uint32(1); seed <= 32; seed++ {
			o := CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 1, LargestTeamSize: 1}
			one, err := m.RollCompetitiveWallItems(o)
			if err != nil {
				t.Fatal(id, err)
			}
			o.ParticipantCount = 8
			eight, err := m.RollCompetitiveWallItems(o)
			if err != nil {
				t.Fatal(id, err)
			}
			if !reflect.DeepEqual(one.FinalItems, eight.FinalItems) || !reflect.DeepEqual(one.PendingItems, eight.PendingItems) {
				t.Fatal("participant scaling", id)
			}
			forms := 0
			for _, v := range one.WorkbookPlan.Hidden {
				if itemdelivery.BrawlGroup(v.SceneID) == 0 {
					forms += v.Quantity
				}
			}
			if forms < 2 || forms > 3 {
				t.Fatal("opening transformations deferred", id, forms)
			}
			if err = one.WorkbookPlan.Validate(); err != nil {
				t.Fatal(err)
			}
			o.BrawlWithoutTransformations = true
			online, err := m.RollCompetitiveWallItems(o)
			if err != nil {
				t.Fatal(id, err)
			}
			var practiceOrdinary []itemdelivery.Count
			for _, count := range one.WorkbookPlan.Quota {
				if !sceneelement.IsTransformationPickup(sceneelement.ID(count.SceneID)) {
					practiceOrdinary = append(practiceOrdinary, count)
				}
			}
			if !reflect.DeepEqual(online.WorkbookPlan.Quota, practiceOrdinary) {
				t.Fatalf("map %d seed %d: online non-transformation quota differs from practice", id, seed)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no brawl maps")
	}
	t.Logf("%d actual brawl maps x 32 seeds, online vs. practice and 1 vs. 8 participants", checked)
}
