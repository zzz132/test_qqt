package mapdata

import (
	"fmt"

	"qqtang/internal/game/itemdelivery"
)

// PlanWorkbookItems samples the full authored pool before any wall-capacity
// allocation. Hidden and pending are disjoint parts of that one pool.
func (entry CompetitiveMap) PlanWorkbookItems(options CompetitiveWallItemRollOptions) (itemdelivery.Plan, error) {
	spec := itemdelivery.Map{
		ID: entry.ID, Family: entry.Family, NativeRule: entry.NativeRule,
		Hash: entry.MapHash, HiddenCapacity: len(entry.HiddenItemCells),
		BossAvailable:               len(entry.BossCandidates) != 0,
		BrawlWithoutTransformations: options.BrawlWithoutTransformations,
	}
	if entry.NativeRule == 5 {
		spec.HiddenCapacity -= len(entry.GemHiddenItemCells)
	}
	if entry.NativeRule == 8 && itemdelivery.IsBoxMap(entry.ID) {
		return itemdelivery.BuildBox(spec, itemdelivery.Options{ItemSeed: options.ItemSeed, Participants: options.ParticipantCount, BossActive: options.BossActive})
	}
	cell, _ := itemdelivery.WorkbookRanges(spec)
	if cell == "" && !(entry.Family == "desert" && entry.NativeRule == 1 && itemdelivery.UsesDesertRecycling(entry.ID, false) && !options.BossActive) {
		// RollCompetitiveWallItems already allocates to wall capacity. Never
		// use its SampledWallItems as the authored quota: that could discard
		// an item before the staged planner gets a chance to retain it.
		sampled, err := entry.sampleWorkbookBaseQuota(options.ItemSeed)
		if err != nil {
			return itemdelivery.Plan{}, err
		}
		for _, count := range sampled {
			spec.BaseQuota = append(spec.BaseQuota, itemdelivery.Count{SceneID: count.SceneID, Quantity: int(count.Quantity)})
		}
	}
	if entry.Family == "field" {
		spec.QuantityMultiplier = 2
	}
	return itemdelivery.Build(spec, itemdelivery.Options{ItemSeed: options.ItemSeed, Participants: options.ParticipantCount, BossActive: options.BossActive})
}

func (entry CompetitiveMap) UsesWorkbookItems(bossActive bool) bool {
	if entry.NativeRule == 5 {
		return true
	}
	if entry.NativeRule == 8 && itemdelivery.IsBoxMap(entry.ID) {
		return true
	}
	cell, _ := itemdelivery.WorkbookRanges(itemdelivery.Map{ID: entry.ID, Family: entry.Family, NativeRule: entry.NativeRule})
	return cell != "" || bossActive || entry.Family == "desert" && entry.NativeRule == 1 && itemdelivery.UsesDesertRecycling(entry.ID, false)
}

// workbookWallItemRoll is shared by online play, practice and engine/replay
// preparation. Objectives retain their separate native generation path.
func (entry CompetitiveMap) workbookWallItemRoll(options CompetitiveWallItemRollOptions) (CompetitiveWallItemRollResult, error) {
	plan, err := entry.PlanWorkbookItems(options)
	if err != nil {
		return CompetitiveWallItemRollResult{}, err
	}
	// The paired dispatcher handles rule 1/4/5 overflow and rule 8 ground supply.
	// Other Boss rules may still double their wall-contained quota, but must
	// never silently advertise overflow that their client cannot deliver.
	if len(plan.Pending) != 0 && entry.NativeRule != 1 && entry.NativeRule != 4 && entry.NativeRule != 5 && !(entry.NativeRule == 8 && itemdelivery.IsBoxMap(entry.ID)) {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("map %d rule %d has staged overflow without a supported native delivery adapter", entry.ID, entry.NativeRule)
	}
	convert := func(counts []itemdelivery.Count) []CompetitiveWallItem {
		result := make([]CompetitiveWallItem, 0, len(counts))
		for _, count := range counts {
			result = append(result, CompetitiveWallItem{SceneID: count.SceneID, Quantity: int16(count.Quantity)})
		}
		return result
	}
	objectives := entry.CompetitiveObjectiveSceneItems(options.LargestTeamSize, options.ItemSeed)
	hidden := convert(plan.Hidden)
	// GAME_BEGIN.Items is a quantity table, not the wall list. Canonical scene
	// order keeps its expanded native delayed queue identical on every peer.
	pendingCounts := make(map[uint32]int16)
	for _, item := range plan.Pending {
		pendingCounts[item.SceneID]++
	}
	var pending []CompetitiveWallItem
	for _, count := range plan.Quota {
		if quantity := pendingCounts[count.SceneID]; quantity != 0 {
			pending = append(pending, CompetitiveWallItem{SceneID: count.SceneID, Quantity: quantity})
		}
	}
	return CompetitiveWallItemRollResult{
		SampledWallItems: convert(plan.Quota), ProcessedWallItems: hidden,
		ObjectiveItems: objectives, FinalItems: mergeCompetitiveWallItems(hidden, objectives),
		PendingItems: pending, WorkbookPlan: &plan,
	}, nil
}

func (entry CompetitiveMap) sampleWorkbookBaseQuota(seed uint32) ([]CompetitiveWallItem, error) {
	if seed == 0 {
		return nil, fmt.Errorf("workbook item seed must be nonzero")
	}
	profile := entry.WallItemPipelineProfile
	if profile != "" && profile != CompetitiveWallItemPipelineCurrent && profile != CompetitiveWallItemPipelineLiteralWall && profile != CompetitiveWallItemPipelineBoundedUniform {
		return nil, fmt.Errorf("unsupported workbook base profile %q", profile)
	}
	candidates := entry.resolvedWallItemRules()
	sumMin, sumMax := 0, 0
	for _, candidate := range candidates {
		if candidate.Minimum < 0 || candidate.Maximum < candidate.Minimum || candidate.Probability < 0 || candidate.Probability > 1 || (candidate.ChancePercent != nil && *candidate.ChancePercent > 100) {
			return nil, fmt.Errorf("invalid workbook base range")
		}
		sumMin += int(candidate.Minimum)
		sumMax += int(candidate.Maximum)
	}
	if profile == CompetitiveWallItemPipelineBoundedUniform {
		for _, candidate := range candidates {
			if candidate.ChancePercent == nil || *candidate.ChancePercent != 100 {
				return nil, fmt.Errorf("bounded workbook base requires 100%% configured chance")
			}
		}
		if entry.WallItemTotalMinimum < 0 || entry.WallItemTotalMaximum < entry.WallItemTotalMinimum || entry.WallItemTotalMaximum < sumMin || entry.WallItemTotalMinimum > sumMax {
			return nil, fmt.Errorf("unreachable workbook base total")
		}
		// Preserve the authored total bounds, but deliberately ignore wall
		// capacity. The final split is the sole capacity decision point.
		return entry.rollBoundedUniformWallItems(candidates, seed, entry.WallItemTotalMaximum), nil
	}
	legacy := newCompetitiveLegacyRandom(seed, entry.ID)
	configured := map[string]*competitiveConfiguredRandom{}
	quantities := make([]int16, len(candidates))
	for i, candidate := range candidates {
		override := candidate.OverrideID
		if override == "" {
			override = "workbook-base"
		}
		quantities[i] = rollResolvedQuantity(candidate, float64(candidate.Probability), legacy, configuredRandomFor(configured, seed, entry.ID, override))
	}
	return competitiveWallItemsFromQuantities(flattenResolvedWallItemRules(candidates), quantities, false), nil
}
