package mapdata

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCompetitiveMapRulesUseModeDefaultsAndMapRules(t *testing.T) {
	current := CompetitiveWallItemPipelineCurrent
	catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
		1:   {ID: 1, Family: "water", Name: "普通地图", NativeRule: 1, Rule: CompetitiveRuleOrdinary},
		16:  {ID: 16, Family: "water", Name: "道具场", NativeRule: 1, Rule: CompetitiveRuleOrdinary, RequiredItemField: 1},
		701: {ID: 701, Name: "踢炸弹", NativeRule: 2, Rule: CompetitiveRuleKickBomb},
	}}
	rules := &CompetitiveMapRules{
		SchemaVersion: CompetitiveMapRulesSchemaVersion,
		Distributions: []CompetitiveWallItemDistribution{
			{
				ID: "fallback-items", Name: "普通后备", PipelineProfile: &current,
				Items: []CompetitiveMapConfiguredWallItem{{SceneID: 1, Name: "泡泡数量", Minimum: 8, Maximum: 8}},
			},
			{
				ID: "water-items", Name: "水面默认", PipelineProfile: &current,
				Items: []CompetitiveMapConfiguredWallItem{
					{SceneID: 1, Name: "泡泡数量", Minimum: 8, Maximum: 8},
					{SceneID: 23, Name: "香蕉皮", Minimum: 1, Maximum: 1},
				},
			},
			{
				ID: "item-items", Name: "道具场", PipelineProfile: &current,
				Items: []CompetitiveMapConfiguredWallItem{{SceneID: 1, Name: "泡泡数量", Minimum: 8, Maximum: 8}},
			},
			{ID: "empty", Name: "空分布", PipelineProfile: &current},
		},
		ModeRules: []CompetitiveModeWallItemRule{
			{ID: "ordinary", Name: "普通模式", NativeRuleID: 1, DistributionID: "fallback-items"},
			{ID: "kick", Name: "踢炸弹模式", NativeRuleID: 2, DistributionID: "empty"},
		},
		FamilyRules: []CompetitiveFamilyWallItemRule{
			{ID: "water", Name: "水面默认", Family: "water", DistributionID: "water-items"},
		},
		MapRules: []CompetitiveMapWallItemRule{{
			ID: "item-field", Name: "道具场", MapID: 16, DistributionID: "item-items",
		}},
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}

	ordinary := catalog.competitiveMaps[1]
	if !hasCompetitiveSceneID(ordinary.WallItemRules, 1) || !hasCompetitiveSceneID(ordinary.WallItemRules, 23) ||
		fmt.Sprint(ordinary.AppliedWallItemOverrideIDs) != "[ordinary water]" {
		t.Fatalf("ordinary mode rules = %+v, applied=%v", ordinary.WallItemRules, ordinary.AppliedWallItemOverrideIDs)
	}
	itemField := catalog.competitiveMaps[16]
	if !hasCompetitiveSceneID(itemField.WallItemRules, 1) || hasCompetitiveSceneID(itemField.WallItemRules, 23) ||
		fmt.Sprint(itemField.AppliedWallItemOverrideIDs) != "[ordinary water item-field]" {
		t.Fatalf("item-field rules = %+v, applied=%v", itemField.WallItemRules, itemField.AppliedWallItemOverrideIDs)
	}
	kick := catalog.competitiveMaps[701]
	if len(kick.WallItemRules) != 0 || fmt.Sprint(kick.AppliedWallItemOverrideIDs) != "[kick]" {
		t.Fatalf("kick-bomb rules = %+v, applied=%v", kick.WallItemRules, kick.AppliedWallItemOverrideIDs)
	}
	for _, entry := range []CompetitiveMap{ordinary, itemField, kick} {
		for _, resolved := range entry.ResolvedWallItemRules {
			if resolved.Origin != CompetitiveWallItemOriginModeRule && resolved.Origin != CompetitiveWallItemOriginFamilyRule && resolved.Origin != CompetitiveWallItemOriginMapRule {
				t.Fatalf("map %d retained non-JSON origin %q", entry.ID, resolved.Origin)
			}
		}
	}
}

func TestCompetitiveMapRulesRequireModeCoverage(t *testing.T) {
	catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
		1: {ID: 1, Name: "普通地图", NativeRule: 1},
	}}
	err := catalog.ApplyCompetitiveMapRules(&CompetitiveMapRules{SchemaVersion: CompetitiveMapRulesSchemaVersion})
	if err == nil {
		t.Fatal("missing mode rule was accepted")
	}
}

func TestCompetitiveMapRulesRequireExplicitItemFieldRule(t *testing.T) {
	catalog := &Catalog{competitiveMaps: map[uint32]CompetitiveMap{
		16: {ID: 16, Name: "道具场", NativeRule: 1, RequiredItemField: 1},
	}}
	rules := &CompetitiveMapRules{
		SchemaVersion: CompetitiveMapRulesSchemaVersion,
		Distributions: []CompetitiveWallItemDistribution{{
			ID: "ordinary-items", Name: "普通分布",
			Items: []CompetitiveMapConfiguredWallItem{{SceneID: 1, Name: "泡泡数量", Minimum: 8, Maximum: 8}},
		}},
		ModeRules: []CompetitiveModeWallItemRule{{
			ID: "ordinary", Name: "普通模式", NativeRuleID: 1, DistributionID: "ordinary-items",
		}},
	}
	err := catalog.ApplyCompetitiveMapRules(rules)
	if err == nil {
		t.Fatal("item-field map without explicit map rule was accepted")
	}
}

func TestConfiguredLiteralWallAllowsZeroQuantity(t *testing.T) {
	chance := uint8(100)
	entry := CompetitiveMap{
		ID: 1201, NativeRule: 6, Rule: CompetitiveRuleSculpture,
		WallItemPipelineProfile: CompetitiveWallItemPipelineLiteralWall,
		HiddenItemCells:         competitiveTestCells(16),
		ResolvedWallItemRules: []CompetitiveResolvedWallItemRule{{
			CompetitiveWallItemRule: CompetitiveWallItemRule{SceneID: 21, Minimum: 0, Maximum: 5, Probability: 1},
			Origin:                  CompetitiveWallItemOriginModeRule, OverrideID: "sculpture", ChancePercent: &chance,
		}},
	}
	sawZero, sawPositive := false, false
	for seed := uint32(1); seed <= 128; seed++ {
		roll, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 1, LargestTeamSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		quantity := int16(0)
		for _, item := range roll.ConfiguredItemRolls {
			if item.SceneID == 21 {
				quantity = item.Quantity
			}
		}
		if quantity == 0 {
			sawZero = true
		} else if quantity >= 1 && quantity <= 5 {
			sawPositive = true
		} else {
			t.Fatalf("configured quantity = %d", quantity)
		}
	}
	if !sawZero || !sawPositive {
		t.Fatalf("configured 0..5 sampling saw zero=%t positive=%t", sawZero, sawPositive)
	}
}

func TestShippedCompetitiveMapRulesSelectExpectedFamilyDefaults(t *testing.T) {
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	wantFamilies := map[string]string{
		"water": "water-b", "town": "town-uniform", "desert": "desert-a", "bun": "bun-uniform",
		"sculpture": "sculpture-uniform", "mine": "mine-a", "snow": "snow-a", "pig": "pig-a", "treasure": "treasure-a",
	}
	for _, rule := range rules.FamilyRules {
		want, ok := wantFamilies[rule.Family]
		if !ok {
			t.Fatalf("unexpected family default %+v", rule)
		}
		if rule.DistributionID != want {
			t.Fatalf("family %s distribution = %s, want %s", rule.Family, rule.DistributionID, want)
		}
		delete(wantFamilies, rule.Family)
	}
	if len(wantFamilies) != 0 {
		t.Fatalf("missing family defaults %v", wantFamilies)
	}

	wantSpecials := map[uint32]string{
		13: "water-a", 211: "town-uniform", 212: "town-uniform", 213: "town-uniform",
		214: "town-uniform", 216: "town-uniform", 317: "desert-b", 812: "bun-uniform",
	}
	for _, rule := range rules.MapRules {
		if rule.MapID == 1204 {
			t.Fatal("hero map 1204 must use the common sculpture distribution")
		}
		want, ok := wantSpecials[rule.MapID]
		if !ok {
			continue
		}
		if rule.DistributionID != want {
			t.Fatalf("map %d distribution = %s, want %s", rule.MapID, rule.DistributionID, want)
		}
		delete(wantSpecials, rule.MapID)
	}
	if len(wantSpecials) != 0 {
		t.Fatalf("missing special map rules %v", wantSpecials)
	}
	for _, rule := range rules.ModeRules {
		if rule.NativeRuleID == 6 && rule.DistributionID != "sculpture-uniform" {
			t.Fatalf("hero mode distribution = %s, want sculpture-uniform", rule.DistributionID)
		}
	}

	distributions := make(map[string]CompetitiveWallItemDistribution, len(rules.Distributions))
	for _, distribution := range rules.Distributions {
		distributions[distribution.ID] = distribution
	}
	hero := distributions["sculpture-uniform"]
	wantHeroItems := map[uint32]string{21: "电网", 23: "香蕉皮", 25: "慢慢胶", 27: "飞镖"}
	for _, item := range hero.Items {
		if item.SceneID == 24 || item.SceneID >= 101 && item.SceneID <= 115 {
			t.Fatalf("hero distribution retained fork/transformation %+v", item)
		}
		if wantName, ok := wantHeroItems[item.SceneID]; ok {
			if item.Name != wantName {
				t.Fatalf("hero Scene ID %d name = %q, want %q", item.SceneID, item.Name, wantName)
			}
			delete(wantHeroItems, item.SceneID)
		}
	}
	if len(wantHeroItems) != 0 {
		t.Fatalf("hero distribution misses items %v", wantHeroItems)
	}
	for _, distributionID := range []string{"wrestle-default", "town-uniform", "sculpture-uniform"} {
		for _, item := range distributions[distributionID].Items {
			if item.SceneID == 24 || item.SceneID >= 101 && item.SceneID <= 115 {
				t.Fatalf("distribution %s retained fork/transformation %+v", distributionID, item)
			}
		}
	}
}

func TestShippedCompetitiveMapRulesCoverInstalledMaps(t *testing.T) {
	clientRoot := shippedResourceTestRoot(t, filepath.Join("..", "..", "..", "release", "QQTang-Local", "runtime", "client-patched"))
	if _, err := os.Stat(filepath.Join(clientRoot, "map", "mapDesc.py")); os.IsNotExist(err) {
		t.Skip("local runtime client is not present")
	}
	catalog, err := LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err = catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}

	itemFieldCount := 0
	for _, mapID := range catalog.AllCompetitiveIDs() {
		entry, ok := catalog.CompetitiveMapMetadata(mapID)
		if !ok || len(entry.AppliedWallItemOverrideIDs) == 0 {
			t.Fatalf("map %d has no applied JSON mode rule", mapID)
		}
		for _, resolved := range entry.ResolvedWallItemRules {
			if resolved.Origin != CompetitiveWallItemOriginModeRule && resolved.Origin != CompetitiveWallItemOriginFamilyRule && resolved.Origin != CompetitiveWallItemOriginMapRule {
				t.Fatalf("map %d resolved rule %d has origin %q", mapID, resolved.SceneID, resolved.Origin)
			}
		}
		if entry.RequiredItemField == 0 {
			continue
		}
		itemFieldCount++
		if entry.AppliedWallItemOverrides[len(entry.AppliedWallItemOverrides)-1].Level != CompetitiveMapOverrideMapRule {
			t.Fatalf("item-field map %d has no final map rule: %v", mapID, entry.AppliedWallItemOverrides)
		}
		for _, rule := range entry.WallItemRules {
			if entry.NativeRule == 5 {
				continue
			} // Treasure conserves action pickups in its staged quota too.
			if entry.WallItemPipelineProfile == CompetitiveWallItemPipelineBoundedUniform {
				continue
			}
			switch rule.SceneID {
			case 21, 23, 24, 25, 27, 28:
				t.Fatalf("item-field map %d retained action pickup %d", mapID, rule.SceneID)
			}
		}
	}
	if itemFieldCount != 22 {
		t.Fatalf("item-field map count = %d, want 22", itemFieldCount)
	}

	defaults := map[uint32]string{
		1: "water-b", 201: "town-uniform", 301: "desert-a", 401: "mine-a", 501: "snow-a",
		802: "bun-uniform", 901: "pig-a", 1101: "treasure-a", 1201: "sculpture-uniform", 1204: "sculpture-uniform",
	}
	for mapID, wantDistribution := range defaults {
		entry, ok := catalog.CompetitiveMapMetadata(mapID)
		if !ok || entry.AppliedWallItemOverrides[len(entry.AppliedWallItemOverrides)-1].DistributionID != wantDistribution {
			t.Fatalf("map %d default distribution = %+v, want %s", mapID, entry.AppliedWallItemOverrides, wantDistribution)
		}
	}
	specials := map[uint32]string{
		13: "water-a", 211: "town-uniform", 212: "town-uniform", 213: "town-uniform",
		214: "town-uniform", 216: "town-uniform", 317: "desert-b", 812: "bun-uniform",
	}
	for mapID, wantDistribution := range specials {
		entry, ok := catalog.CompetitiveMapMetadata(mapID)
		if !ok || entry.AppliedWallItemOverrides[len(entry.AppliedWallItemOverrides)-1].DistributionID != wantDistribution {
			t.Fatalf("map %d special distribution = %+v, want %s", mapID, entry.AppliedWallItemOverrides, wantDistribution)
		}
	}
}

func TestShippedBoundedUniformCompetitiveItems(t *testing.T) {
	clientRoot := shippedResourceTestRoot(t, filepath.Join("..", "..", "..", "release", "QQTang-Local", "runtime", "client-patched"))
	if _, err := os.Stat(filepath.Join(clientRoot, "map", "mapDesc.py")); os.IsNotExist(err) {
		t.Skip("local client is not present")
	}
	catalog, err := LoadCatalog(clientRoot)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := LoadDefaultCompetitiveMapRules()
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ApplyCompetitiveMapRules(rules); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, mapID := range catalog.AllCompetitiveIDs() {
		entry, ok := catalog.CompetitiveMap(mapID)
		if !ok {
			continue
		}
		if entry.Family != "town" && entry.Family != "bun" && entry.Family != "sculpture" {
			continue
		}
		checked++
		if entry.WallItemPipelineProfile != CompetitiveWallItemPipelineBoundedUniform {
			t.Fatalf("map %d uses profile %q", mapID, entry.WallItemPipelineProfile)
		}
		for seed := uint32(1); seed <= 128; seed++ {
			ordinary, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1})
			if err != nil {
				t.Fatal(err)
			}
			counts := make(map[uint32]int, len(ordinary.SampledWallItems))
			total := 0
			for _, item := range ordinary.SampledWallItems {
				counts[item.SceneID] = int(item.Quantity)
				total += int(item.Quantity)
			}
			if ordinary.WorkbookPlan != nil {
				// Maps 212/216 use the reviewed C9 workbook quota, rather than
				// town's default 18..27 JSON range. Its conservation and physical
				// capacity are checked on the actual resource-backed plan.
				if (mapID != 212 && mapID != 216) || ordinary.WorkbookPlan.WorkbookCell != "C9" {
					t.Fatalf("unexpected ordinary workbook override on map%d", mapID)
				}
				if err := ordinary.WorkbookPlan.Validate(); err != nil {
					t.Fatalf("map%d ordinary C9 quota: %v", mapID, err)
				}
			} else if total < entry.WallItemTotalMinimum || total > entry.WallItemTotalMaximum || total > len(entry.HiddenItemCells) {
				t.Fatalf("map %d seed %d total %d outside %d..%d or capacity %d", mapID, seed, total, entry.WallItemTotalMinimum, entry.WallItemTotalMaximum, len(entry.HiddenItemCells))
			}
			for _, rule := range entry.WallItemRules {
				if ordinary.WorkbookPlan != nil {
					continue
				}
				quantity := counts[rule.SceneID]
				if quantity < int(rule.Minimum) || quantity > int(rule.Maximum) {
					t.Fatalf("map %d seed %d scene %d quantity %d outside %d..%d", mapID, seed, rule.SceneID, quantity, rule.Minimum, rule.Maximum)
				}
			}
			boss, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: 2, LargestTeamSize: 1, BossActive: true})
			if len(entry.BossCandidates) == 0 {
				if err == nil {
					t.Fatalf("map %d without admitted Boss candidates accepted Boss inventory", mapID)
				}
				continue
			}
			if err != nil {
				t.Fatalf("eligible map%d seed%d Boss roll: %v", mapID, seed, err)
			}
			// Boss supply now uses the staged planner, which retains the full
			// quota in hidden+pending items and applies the reviewed stat-only
			// doubling/max-stat rules. The old wall-only/all-item x2 assertion
			// discarded overflow and no longer described the production policy.
			if boss.WorkbookPlan == nil {
				t.Fatalf("eligible map %d bypassed staged Boss supply", mapID)
			}
			if err := boss.WorkbookPlan.Validate(); err != nil {
				t.Fatalf("map%d seed%d invalid Boss supply split: %v", mapID, seed, err)
			}
			actualQuota := map[uint32]int{}
			for _, item := range append(append([]CompetitiveWallItem(nil), boss.ProcessedWallItems...), boss.PendingItems...) {
				actualQuota[item.SceneID] += int(item.Quantity)
			}
			for _, item := range boss.WorkbookPlan.Quota {
				if actualQuota[item.SceneID] != item.Quantity {
					t.Fatalf("map%d seed%d scene%d advertised hidden+pending=%d authored quota=%d", mapID, seed, item.SceneID, actualQuota[item.SceneID], item.Quantity)
				}
			}
			for _, players := range []int{6, 8} {
				if _, err := entry.RollCompetitiveWallItems(CompetitiveWallItemRollOptions{ItemSeed: seed, ParticipantCount: players, LargestTeamSize: players / 2, BossActive: true}); err == nil {
					t.Fatalf("map %d accepted %d-player Boss supply past the five-player limit", mapID, players)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no target maps were checked")
	}
}

func competitiveTestCells(count int) []CompetitiveCell {
	cells := make([]CompetitiveCell, count)
	for index := range cells {
		cells[index] = CompetitiveCell{Row: byte(index / 15), Col: byte(index % 15)}
	}
	return cells
}

func hasCompetitiveSceneID(rules []CompetitiveWallItemRule, sceneID uint32) bool {
	for _, rule := range rules {
		if rule.SceneID == sceneID {
			return true
		}
	}
	return false
}
