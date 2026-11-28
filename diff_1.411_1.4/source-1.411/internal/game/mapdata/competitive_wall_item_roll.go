package mapdata

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"qqtang/internal/game/itemdelivery"
)

const competitiveConfiguredRandomDomain = "qqt-competitive-map-rule/v1\x00"

type CompetitiveWallItemRollOptions struct {
	ItemSeed                    uint32
	ParticipantCount            int
	LargestTeamSize             int
	BossActive                  bool
	BrawlWithoutTransformations bool
}

type CompetitiveWallItemRollResult struct {
	SampledWallItems    []CompetitiveWallItem           `json:"sampled_wall_items"`
	ConfiguredItemRolls []CompetitiveConfiguredItemRoll `json:"configured_item_rolls"`
	ProcessedWallItems  []CompetitiveWallItem           `json:"processed_wall_items"`
	ObjectiveItems      []CompetitiveWallItem           `json:"objective_items"`
	FinalItems          []CompetitiveWallItem           `json:"final_items"`
	PendingItems        []CompetitiveWallItem           `json:"pending_items,omitempty"`
	WorkbookPlan        *itemdelivery.Plan              `json:"workbook_plan,omitempty"`
}

type CompetitiveConfiguredItemRoll struct {
	SceneID    uint32 `json:"scene_id"`
	OverrideID string `json:"override_id"`
	Quantity   int16  `json:"quantity"`
}

func (entry CompetitiveMap) RollCompetitiveWallItems(options CompetitiveWallItemRollOptions) (CompetitiveWallItemRollResult, error) {
	if options.ItemSeed == 0 {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("competitive map %d item seed must be non-zero", entry.ID)
	}
	if options.ParticipantCount < 1 {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("competitive map %d participant count must be positive", entry.ID)
	}
	if options.LargestTeamSize < 1 || options.LargestTeamSize > options.ParticipantCount {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("competitive map %d largest team size %d is outside 1..%d", entry.ID, options.LargestTeamSize, options.ParticipantCount)
	}
	if entry.UsesWorkbookItems(options.BossActive) {
		return entry.workbookWallItemRoll(options)
	}
	profile := entry.WallItemPipelineProfile
	if profile == "" {
		profile = CompetitiveWallItemPipelineCurrent
	}
	if profile != CompetitiveWallItemPipelineCurrent && profile != CompetitiveWallItemPipelineLiteralWall && profile != CompetitiveWallItemPipelineBoundedUniform {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("competitive map %d has unsupported wall-item pipeline profile %q", entry.ID, profile)
	}
	capacity := len(entry.HiddenItemCells)
	if profile == CompetitiveWallItemPipelineBoundedUniform && capacity < entry.WallItemTotalMinimum {
		return CompetitiveWallItemRollResult{}, fmt.Errorf("competitive map %d has %d hidden cells, fewer than minimum %d items", entry.ID, capacity, entry.WallItemTotalMinimum)
	}
	sampled := entry.RollWallItems(options.ItemSeed, options.ParticipantCount, capacity, capacity/2)
	processed := append([]CompetitiveWallItem(nil), sampled...)
	if profile == CompetitiveWallItemPipelineBoundedUniform {
		if options.BossActive {
			processed = doubleCompetitiveWallItems(sampled, capacity, options.ItemSeed^entry.ID)
		}
	} else if profile == CompetitiveWallItemPipelineCurrent {
		if options.BossActive {
			processed = EnhanceCompetitiveBossWallItems(processed, options.ParticipantCount, options.ItemSeed)
		} else {
			processed = EnhanceCompetitiveOrdinaryWallItems(processed, entry.WallItemRules, options.ParticipantCount)
		}
	}
	processed = entry.doubleFieldWallItems(processed, capacity, options.ItemSeed)
	processed, err := entry.applyScopedWallSupply(processed, options.ItemSeed, capacity)
	if err != nil {
		return CompetitiveWallItemRollResult{}, err
	}
	objectives := entry.CompetitiveObjectiveSceneItems(options.LargestTeamSize, options.ItemSeed)
	return CompetitiveWallItemRollResult{
		SampledWallItems:    append([]CompetitiveWallItem(nil), sampled...),
		ConfiguredItemRolls: configuredItemRolls(entry.resolvedWallItemRules(), sampled),
		ProcessedWallItems:  append([]CompetitiveWallItem(nil), processed...),
		ObjectiveItems:      append([]CompetitiveWallItem(nil), objectives...),
		FinalItems:          mergeCompetitiveWallItems(processed, objectives),
	}, nil
}

// Scale the completed ordinary pool so max-stat conversions and successful
// rare-item rolls are doubled too. All callers finalize the scoped supply next:
// reserve its fixed count before allocating the other items to wall capacity.
// Allocating here would let the superseded transformation roll consume slots.
func (entry CompetitiveMap) doubleFieldWallItems(items []CompetitiveWallItem, capacity int, seed uint32) []CompetitiveWallItem {
	if entry.Family != "field" {
		return items
	}
	quantities := make([]int16, len(items))
	for i, item := range items {
		quantities[i] = int16(min(int(item.Quantity)*2, 32767))
	}
	result := make([]CompetitiveWallItem, 0, len(items))
	for i, quantity := range quantities {
		if quantity > 0 {
			result = append(result, CompetitiveWallItem{SceneID: items[i].SceneID, Quantity: quantity})
		}
	}
	return result
}

func configuredItemRolls(rules []CompetitiveResolvedWallItemRule, sampled []CompetitiveWallItem) []CompetitiveConfiguredItemRoll {
	quantities := make(map[uint32]int16, len(sampled))
	for _, item := range sampled {
		quantities[item.SceneID] += item.Quantity
	}
	var result []CompetitiveConfiguredItemRoll
	for _, rule := range rules {
		if rule.ChancePercent == nil {
			continue
		}
		result = append(result, CompetitiveConfiguredItemRoll{SceneID: rule.SceneID, OverrideID: rule.OverrideID, Quantity: quantities[rule.SceneID]})
	}
	return result
}

func (entry CompetitiveMap) resolvedWallItemRules() []CompetitiveResolvedWallItemRule {
	if len(entry.ResolvedWallItemRules) != 0 || len(entry.WallItemRules) == 0 {
		return entry.ResolvedWallItemRules
	}
	result := make([]CompetitiveResolvedWallItemRule, len(entry.WallItemRules))
	for index, rule := range entry.WallItemRules {
		result[index] = CompetitiveResolvedWallItemRule{CompetitiveWallItemRule: rule, Origin: CompetitiveWallItemOriginEmbedded}
	}
	return result
}

func (entry CompetitiveMap) rollResolvedWallItems(itemSeed uint32, participantCount, capacity, baseCapacity int) []CompetitiveWallItem {
	if participantCount < 1 {
		participantCount = 1
	}
	if capacity <= 0 {
		return nil
	}
	if baseCapacity < 0 {
		baseCapacity = 0
	}
	if baseCapacity > capacity {
		baseCapacity = capacity
	}
	profile := entry.WallItemPipelineProfile
	if profile == "" {
		profile = CompetitiveWallItemPipelineCurrent
	}
	candidates := entry.resolvedWallItemRules()
	if profile == CompetitiveWallItemPipelineBoundedUniform {
		return entry.rollBoundedUniformWallItems(candidates, itemSeed, capacity)
	}
	if profile == CompetitiveWallItemPipelineLiteralWall {
		return entry.rollLiteralWallItems(candidates, itemSeed, capacity)
	}
	return entry.rollCurrentWallItems(candidates, itemSeed, participantCount, capacity, baseCapacity)
}

func (entry CompetitiveMap) rollBoundedUniformWallItems(candidates []CompetitiveResolvedWallItemRule, itemSeed uint32, capacity int) []CompetitiveWallItem {
	if capacity < entry.WallItemTotalMinimum {
		return nil
	}
	selectorID := "bounded_uniform"
	if len(candidates) > 0 && candidates[0].OverrideID != "" {
		selectorID = candidates[0].OverrideID
	}
	random := newCompetitiveConfiguredRandom(itemSeed, entry.ID, selectorID)
	quantities := make([]int16, len(candidates))
	for {
		total := 0
		for index, candidate := range candidates {
			width := uint32(candidate.Maximum-candidate.Minimum) + 1
			quantities[index] = candidate.Minimum + int16(random.bounded(width))
			total += int(quantities[index])
		}
		if total >= entry.WallItemTotalMinimum && total <= entry.WallItemTotalMaximum && total <= capacity {
			return competitiveWallItemsFromQuantities(flattenResolvedWallItemRules(candidates), quantities, false)
		}
	}
}

func doubleCompetitiveWallItems(items []CompetitiveWallItem, capacity int, seed uint32) []CompetitiveWallItem {
	quantities := make([]int16, len(items))
	for index, item := range items {
		quantity := int(item.Quantity) * 2
		if item.SceneID == 5 {
			quantity = int(item.Quantity)
		}
		if quantity > 32767 {
			quantity = 32767
		}
		quantities[index] = int16(quantity)
	}
	allocated := allocateWallItemQuantities(quantities, capacity, seed)
	result := make([]CompetitiveWallItem, 0, len(items))
	for index, quantity := range allocated {
		if quantity > 0 {
			result = append(result, CompetitiveWallItem{SceneID: items[index].SceneID, Quantity: quantity})
		}
	}
	return result
}

func (entry CompetitiveMap) rollCurrentWallItems(candidates []CompetitiveResolvedWallItemRule, itemSeed uint32, participantCount, capacity, baseCapacity int) []CompetitiveWallItem {
	legacy := newCompetitiveLegacyRandom(itemSeed, entry.ID)
	configured := make(map[string]*competitiveConfiguredRandom)
	quantities := make([]int16, len(candidates))
	floors := make([]int16, len(candidates))
	rules := flattenResolvedWallItemRules(candidates)

	for index, candidate := range candidates {
		rule := candidate.CompetitiveWallItemRule
		if rule.SceneID < 1 || rule.SceneID > 3 || rule.Maximum <= 0 || rule.Minimum > rule.Maximum || candidateChanceIsZero(candidate) {
			continue
		}
		quantities[index] = rollResolvedQuantity(candidate, float64(rule.Probability), legacy, configuredRandomFor(configured, itemSeed, entry.ID, candidate.OverrideID))
		floor := int16(3 + (participantCount+1)/2)
		if floor > rule.Maximum {
			floor = rule.Maximum
		}
		floors[index] = floor
	}
	allocated := finalizeBaseWallItemQuantities(rules, quantities, floors, capacity, baseCapacity)
	baseQuantity := 0
	for index, quantity := range allocated {
		if rules[index].SceneID >= 1 && rules[index].SceneID <= 3 {
			baseQuantity += int(quantity)
		}
	}
	remainingCapacity := capacity - baseQuantity
	if remainingCapacity > 0 {
		nonBaseQuantities := make([]int16, len(quantities))
		for index, candidate := range candidates {
			rule := candidate.CompetitiveWallItemRule
			if rule.SceneID >= 1 && rule.SceneID <= 3 {
				continue
			}
			probability := float64(rule.Probability)
			if candidate.ChancePercent == nil {
				probability = compensatedWallItemProbability(probability, capacity, remainingCapacity)
			}
			nonBaseQuantities[index] = rollResolvedQuantity(candidate, probability, legacy, configuredRandomFor(configured, itemSeed, entry.ID, candidate.OverrideID))
		}
		nonBaseAllocated := allocateWallItemQuantities(nonBaseQuantities, remainingCapacity, itemSeed^entry.ID^0xA17E4E5D)
		for index, quantity := range nonBaseAllocated {
			if rules[index].SceneID < 1 || rules[index].SceneID > 3 {
				allocated[index] = quantity
			}
		}
	}
	return competitiveWallItemsFromQuantities(rules, allocated, true)
}

func (entry CompetitiveMap) rollLiteralWallItems(candidates []CompetitiveResolvedWallItemRule, itemSeed uint32, capacity int) []CompetitiveWallItem {
	legacy := newCompetitiveLegacyRandom(itemSeed, entry.ID)
	configured := make(map[string]*competitiveConfiguredRandom)
	quantities := make([]int16, len(candidates))
	for index, candidate := range candidates {
		quantities[index] = rollResolvedQuantity(candidate, float64(candidate.Probability), legacy, configuredRandomFor(configured, itemSeed, entry.ID, candidate.OverrideID))
	}
	allocated := allocateWallItemQuantities(quantities, capacity, itemSeed^entry.ID^0xA17E4E5D)
	return competitiveWallItemsFromQuantities(flattenResolvedWallItemRules(candidates), allocated, false)
}

type competitiveLegacyRandom struct {
	state uint32
}

func newCompetitiveLegacyRandom(itemSeed, mapID uint32) *competitiveLegacyRandom {
	state := itemSeed ^ mapID*0x9E3779B9
	if state == 0 {
		state = 0xA341316C
	}
	return &competitiveLegacyRandom{state: state}
}

func (random *competitiveLegacyRandom) next() uint32 {
	random.state ^= random.state << 13
	random.state ^= random.state >> 17
	random.state ^= random.state << 5
	return random.state
}

type competitiveConfiguredRandom struct {
	state uint32
}

func newCompetitiveConfiguredRandom(itemSeed, mapID uint32, overrideID string) *competitiveConfiguredRandom {
	hash := sha256.New()
	_, _ = hash.Write([]byte(competitiveConfiguredRandomDomain))
	var encoded [8]byte
	binary.BigEndian.PutUint32(encoded[0:4], itemSeed)
	binary.BigEndian.PutUint32(encoded[4:8], mapID)
	_, _ = hash.Write(encoded[:])
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(overrideID)))
	_, _ = hash.Write(length[:])
	_, _ = hash.Write([]byte(overrideID))
	sum := hash.Sum(nil)
	state := binary.BigEndian.Uint32(sum[:4])
	if state == 0 {
		state = 0x6D2B79F5
	}
	return &competitiveConfiguredRandom{state: state}
}

func (random *competitiveConfiguredRandom) next() uint32 {
	random.state ^= random.state << 13
	random.state ^= random.state >> 17
	random.state ^= random.state << 5
	return random.state
}

func (random *competitiveConfiguredRandom) bounded(bound uint32) uint32 {
	if bound <= 1 {
		return 0
	}
	limit := (uint64(1) << 32) / uint64(bound) * uint64(bound)
	for {
		draw := random.next()
		if uint64(draw) < limit {
			return draw % bound
		}
	}
}

func configuredRandomFor(streams map[string]*competitiveConfiguredRandom, itemSeed, mapID uint32, overrideID string) *competitiveConfiguredRandom {
	if overrideID == "" {
		return nil
	}
	if stream := streams[overrideID]; stream != nil {
		return stream
	}
	stream := newCompetitiveConfiguredRandom(itemSeed, mapID, overrideID)
	streams[overrideID] = stream
	return stream
}

func candidateChanceIsZero(candidate CompetitiveResolvedWallItemRule) bool {
	if candidate.ChancePercent != nil {
		return *candidate.ChancePercent == 0
	}
	return candidate.Probability <= 0
}

func rollResolvedQuantity(candidate CompetitiveResolvedWallItemRule, nativeProbability float64, legacy *competitiveLegacyRandom, configured *competitiveConfiguredRandom) int16 {
	rule := candidate.CompetitiveWallItemRule
	if candidate.ChancePercent != nil {
		chance := uint32(*candidate.ChancePercent)
		if chance == 0 || rule.Minimum > rule.Maximum {
			return 0
		}
		if chance < 100 && configured.bounded(100) >= chance {
			return 0
		}
		width := uint32(int32(rule.Maximum)-int32(rule.Minimum)) + 1
		return rule.Minimum + int16(configured.bounded(width))
	}
	if nativeProbability <= 0 {
		return 0
	}
	minimum := rule.Minimum
	if minimum == 0 && rule.Maximum > 0 {
		minimum = 1
	}
	if minimum > rule.Maximum || rule.Maximum == 0 {
		return 0
	}
	if nativeProbability < 1 && float64(legacy.next())/4294967296.0 >= nativeProbability {
		return 0
	}
	quantity := minimum
	if width := uint32(rule.Maximum-minimum) + 1; width > 1 {
		quantity += int16(legacy.next() % width)
	}
	return quantity
}

func flattenResolvedWallItemRules(candidates []CompetitiveResolvedWallItemRule) []CompetitiveWallItemRule {
	rules := make([]CompetitiveWallItemRule, len(candidates))
	for index, candidate := range candidates {
		rules[index] = candidate.CompetitiveWallItemRule
	}
	return rules
}

func competitiveWallItemsFromQuantities(rules []CompetitiveWallItemRule, quantities []int16, baseFirst bool) []CompetitiveWallItem {
	items := make([]CompetitiveWallItem, 0, len(rules))
	appendMatching := func(wantBase bool) {
		for index, quantity := range quantities {
			isBase := rules[index].SceneID >= 1 && rules[index].SceneID <= 3
			if quantity > 0 && (!baseFirst || isBase == wantBase) {
				items = append(items, CompetitiveWallItem{SceneID: rules[index].SceneID, Quantity: quantity})
			}
		}
	}
	if baseFirst {
		appendMatching(true)
		appendMatching(false)
	} else {
		appendMatching(false)
	}
	return items
}

func mergeCompetitiveWallItems(groups ...[]CompetitiveWallItem) []CompetitiveWallItem {
	quantities := make(map[uint32]int)
	order := make([]uint32, 0)
	for _, group := range groups {
		for _, item := range group {
			if item.SceneID == 0 || item.Quantity <= 0 {
				continue
			}
			if _, exists := quantities[item.SceneID]; !exists {
				order = append(order, item.SceneID)
			}
			quantities[item.SceneID] += int(item.Quantity)
		}
	}
	result := make([]CompetitiveWallItem, 0, len(order))
	for _, sceneID := range order {
		quantity := quantities[sceneID]
		if quantity > 0 && quantity <= 32767 {
			result = append(result, CompetitiveWallItem{SceneID: sceneID, Quantity: int16(quantity)})
		}
	}
	return result
}
