package mapdata

import (
	"qqtang/internal/game/itemdelivery"
	"reflect"
	"testing"
)

func TestWorkbookBaseQuotaNeverClipsBeforeStaging(t *testing.T) {
	chance := uint8(100)
	// A town BOSS keeps the generic 65-item boundary independent of the
	// separately tested 3..7 full-stat supplies for water/field/mine/snow.
	entry := CompetitiveMap{ID: 211, Family: "town", NativeRule: 1, BossCandidates: []CompetitiveBossCandidate{{ID: "test"}}, WallItemPipelineProfile: CompetitiveWallItemPipelineCurrent,
		ResolvedWallItemRules: []CompetitiveResolvedWallItemRule{{CompetitiveWallItemRule: CompetitiveWallItemRule{SceneID: 1, Minimum: 32, Maximum: 32, Probability: 1}, ChancePercent: &chance, OverrideID: "test"}, {CompetitiveWallItemRule: CompetitiveWallItemRule{SceneID: 4, Minimum: 1, Maximum: 1, Probability: 1}, ChancePercent: &chance, OverrideID: "test"}}}
	options := CompetitiveWallItemRollOptions{ItemSeed: 1, ParticipantCount: 2, LargestTeamSize: 1, BossActive: true}
	if _, err := entry.PlanWorkbookItems(options); err == nil {
		t.Fatal("65 pending items were clipped to capacity instead of rejected")
	}
	entry.HiddenItemCells = []CompetitiveCell{{Row: 1, Col: 1}}
	plan, err := entry.PlanWorkbookItems(options)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Quota, []itemdelivery.Count{{SceneID: 1, Quantity: 64}, {SceneID: 4, Quantity: 1}}) || len(plan.Pending) != 64 {
		t.Fatalf("pre-split clipping: %+v", plan)
	}
	entry.WallItemPipelineProfile = CompetitiveWallItemPipelineLiteralWall
	entry.HiddenItemCells = nil
	if _, err := entry.PlanWorkbookItems(options); err == nil {
		t.Fatal("literal 65-item overflow was clipped")
	}
	entry.HiddenItemCells = []CompetitiveCell{{Row: 1, Col: 1}}
	literal, err := entry.PlanWorkbookItems(options)
	if err != nil || !reflect.DeepEqual(literal.Quota, plan.Quota) {
		t.Fatal("literal profile clipped before staging")
	}
	entry.WallItemPipelineProfile = CompetitiveWallItemPipelineBoundedUniform
	entry.WallItemTotalMinimum = 33
	entry.WallItemTotalMaximum = 33
	entry.HiddenItemCells = nil
	if _, err := entry.PlanWorkbookItems(options); err == nil {
		t.Fatal("bounded 65-item overflow was clipped")
	}
	entry.HiddenItemCells = []CompetitiveCell{{Row: 1, Col: 1}}
	bounded, err := entry.PlanWorkbookItems(options)
	if err != nil || !reflect.DeepEqual(bounded.Quota, plan.Quota) {
		t.Fatal("bounded profile clipped before staging")
	}
}

func TestWorkbookPlannerPreservesSourceAndSpecificMapScope(t *testing.T) {
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	// No candidate replaces the live embedded JSON. Apply the isolated rule
	// through the planner, and verify the original source map stays intact.
	var dist CompetitiveWallItemDistribution
	for _, d := range rules.Distributions {
		if d.ID == "town-uniform" {
			dist = d
		}
	}
	for _, mapID := range []uint32{211, 212, 216, 217} {
		entry := CompetitiveMap{ID: mapID, Family: "town", NativeRule: 1, HiddenItemCells: competitiveTestCells(71)}
		if err = applyCompetitiveDistribution(&entry, "town", "town-uniform", CompetitiveMapOverrideFamilyRule, dist); err != nil {
			t.Fatal(err)
		}
		before := append([]CompetitiveWallItemRule(nil), entry.WallItemRules...)
		plan, err := entry.PlanWorkbookItems(CompetitiveWallItemRollOptions{ItemSeed: 1, ParticipantCount: 2, LargestTeamSize: 1})
		if mapID == 212 || mapID == 216 {
			if err != nil || plan.WorkbookCell != "C9" {
				t.Fatal("new-year quota missing")
			}
		} else {
			if err == nil {
				t.Fatal("unrequested ordinary town map was activated")
			}
		}
		if !reflect.DeepEqual(before, entry.WallItemRules) || entry.WallItemTotalMinimum != 18 || entry.WallItemTotalMaximum != 27 {
			t.Fatal("planner mutated live rules")
		}
	}
}
