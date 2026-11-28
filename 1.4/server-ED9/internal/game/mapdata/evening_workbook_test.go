package mapdata

import (
	"os"
	"testing"
)

// This optional resource check reads map metadata only; it never launches the client.
func TestEveningWorkbookInstalledMapQuotas(t *testing.T) {
	root := os.Getenv("QQT_EVENING_MAP_ROOT")
	if root == "" {
		t.Skip("QQT_EVENING_MAP_ROOT not supplied")
	}
	catalog, err := LoadCatalog(root)
	if err != nil {
		t.Fatal(err)
	}
	cases, pending := 0, 0
	overflowByRule := map[uint32]int{}
	for _, id := range catalog.AllCompetitiveIDs() {
		entry, _ := catalog.CompetitiveMap(id)
		for _, boss := range []bool{false, true} {
			if !entry.UsesWorkbookItems(boss) || boss && len(entry.BossCandidates) == 0 {
				continue
			}
			for seed := uint32(1); seed <= 64; seed++ {
				roll, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 2, BossActive: boss})
				if err != nil {
					t.Fatalf("map%d boss%t seed%d: %v", id, boss, seed, err)
				}
				if roll.WorkbookPlan == nil {
					t.Fatal("production roll bypassed workbook plan")
				}
				if err = roll.WorkbookPlan.Validate(); err != nil {
					t.Fatal(err)
				}
				if len(roll.WorkbookPlan.Pending) > 0 {
					pending++
					overflowByRule[entry.NativeRule]++
				}
				cases++
			}
		}
	}
	if cases == 0 || pending == 0 {
		t.Fatalf("empty coverage cases=%d pending=%d", cases, pending)
		t.Logf("overflow plans by native rule: %v", overflowByRule)
	}
	t.Logf("actual map metadata: %d seeded round plans; %d contain staged overflow", cases, pending)
	t.Logf("overflow plans by native rule: %v", overflowByRule)
}

func TestEveningWorkbookRejectsUnsupportedOverflow(t *testing.T) {
	entry := CompetitiveMap{ID: 701, NativeRule: 2, BossCandidates: []CompetitiveBossCandidate{{ID: "fixture"}}, WallItemRules: []CompetitiveWallItemRule{{SceneID: 1, Minimum: 2, Maximum: 2, Probability: 1}}}
	options := CompetitiveWallItemRollOptions{ItemSeed: 1, ParticipantCount: 2, LargestTeamSize: 2, BossActive: true}
	if _, err := entry.RollCompetitiveWallItems(options); err == nil {
		t.Fatal("unsupported rule silently advertised overflow")
	}
	entry.HiddenItemCells = make([]CompetitiveCell, 4)
	roll, err := entry.RollCompetitiveWallItems(options)
	if err != nil {
		t.Fatal(err)
	}
	if len(roll.PendingItems) != 0 || len(roll.ProcessedWallItems) != 1 || roll.ProcessedWallItems[0].Quantity != 4 {
		t.Fatalf("wall-contained Boss quota: %+v", roll)
	}
}
