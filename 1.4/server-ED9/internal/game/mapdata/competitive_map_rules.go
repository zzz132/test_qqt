package mapdata

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"qqtang/internal/clientdata/sceneelement"
)

const CompetitiveMapRulesSchemaVersion uint32 = 3

//go:embed assets/competitive-map-rules.json
var defaultCompetitiveMapRulesJSON []byte

// DefaultCompetitiveMapRulesDigest identifies the exact embedded rules shared
// by the server and the offline practice helper.
func DefaultCompetitiveMapRulesDigest() [32]byte {
	return sha256.Sum256(defaultCompetitiveMapRulesJSON)
}

type CompetitiveWallItemPipelineProfile string

const (
	CompetitiveWallItemPipelineCurrent        CompetitiveWallItemPipelineProfile = "current"
	CompetitiveWallItemPipelineLiteralWall    CompetitiveWallItemPipelineProfile = "literal_wall"
	CompetitiveWallItemPipelineBoundedUniform CompetitiveWallItemPipelineProfile = "bounded_uniform"
)

type CompetitiveMapOverrideMode string

const CompetitiveMapOverrideReplace CompetitiveMapOverrideMode = "replace"

type CompetitiveMapOverrideLevel string

const (
	CompetitiveMapOverrideModeRule   CompetitiveMapOverrideLevel = "mode_rule"
	CompetitiveMapOverrideFamilyRule CompetitiveMapOverrideLevel = "family_rule"
	CompetitiveMapOverrideMapRule    CompetitiveMapOverrideLevel = "map_rule"
)

type CompetitiveWallItemRuleOrigin string

const (
	// Embedded remains available for unit-built maps. Loaded client maps never
	// promote their embedded wall table into the authoritative server rules.
	CompetitiveWallItemOriginEmbedded   CompetitiveWallItemRuleOrigin = "embedded"
	CompetitiveWallItemOriginModeRule   CompetitiveWallItemRuleOrigin = "mode_rule"
	CompetitiveWallItemOriginFamilyRule CompetitiveWallItemRuleOrigin = "family_rule"
	CompetitiveWallItemOriginMapRule    CompetitiveWallItemRuleOrigin = "map_rule"
)

// CompetitiveMapRules is the complete server-owned wall-item policy. Item
// distributions are declared once, then selected by mode, family, or map.
// The most specific selector wins.
type CompetitiveMapRules struct {
	SchemaVersion uint32                            `json:"schema_version"`
	Distributions []CompetitiveWallItemDistribution `json:"distributions"`
	ModeRules     []CompetitiveModeWallItemRule     `json:"mode_rules"`
	FamilyRules   []CompetitiveFamilyWallItemRule   `json:"family_rules"`
	MapRules      []CompetitiveMapWallItemRule      `json:"map_rules"`
}

type CompetitiveWallItemDistribution struct {
	ID              string                              `json:"id"`
	Name            string                              `json:"name"`
	Items           []CompetitiveMapConfiguredWallItem  `json:"items"`
	PipelineProfile *CompetitiveWallItemPipelineProfile `json:"pipeline_profile,omitempty"`
	TotalMinimum    int                                 `json:"total_minimum,omitempty"`
	TotalMaximum    int                                 `json:"total_maximum,omitempty"`
}

type CompetitiveModeWallItemRule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	NativeRuleID   uint32 `json:"native_rule_id"`
	DistributionID string `json:"distribution_id"`
}

type CompetitiveFamilyWallItemRule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Family         string `json:"family"`
	DistributionID string `json:"distribution_id"`
}

type CompetitiveMapWallItemRule struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	MapID          uint32 `json:"map_id"`
	DistributionID string `json:"distribution_id"`
}

type CompetitiveMapConfiguredWallItem struct {
	SceneID       uint32 `json:"scene_id"`
	Name          string `json:"name"`
	Minimum       int32  `json:"minimum"`
	Maximum       int32  `json:"maximum"`
	ChancePercent *uint8 `json:"chance_percent,omitempty"`
}

func (item CompetitiveMapConfiguredWallItem) EffectiveChancePercent() uint8 {
	if item.ChancePercent == nil {
		return 100
	}
	return *item.ChancePercent
}

type CompetitiveResolvedWallItemRule struct {
	CompetitiveWallItemRule
	Origin        CompetitiveWallItemRuleOrigin `json:"origin"`
	OverrideID    string                        `json:"override_id,omitempty"`
	ChancePercent *uint8                        `json:"chance_percent,omitempty"`
}

type CompetitiveAppliedWallItemOverride struct {
	ID             string                      `json:"id"`
	Level          CompetitiveMapOverrideLevel `json:"level"`
	Mode           CompetitiveMapOverrideMode  `json:"mode"`
	DistributionID string                      `json:"distribution_id"`
}

// LoadDefaultCompetitiveMapRules reads the server-owned rules embedded in the
// binary. These rules are versioned with the server and have no runtime file
// override.
func LoadDefaultCompetitiveMapRules() (*CompetitiveMapRules, error) {
	decoder := json.NewDecoder(bytes.NewReader(defaultCompetitiveMapRulesJSON))
	decoder.DisallowUnknownFields()
	var rules CompetitiveMapRules
	if err := decoder.Decode(&rules); err != nil {
		return nil, fmt.Errorf("decode embedded competitive map rules: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("decode embedded competitive map rules: trailing JSON value")
		}
		return nil, fmt.Errorf("decode embedded competitive map rules: %w", err)
	}
	if rules.SchemaVersion != CompetitiveMapRulesSchemaVersion {
		return nil, fmt.Errorf("competitive map rules schema_version %d, want %d", rules.SchemaVersion, CompetitiveMapRulesSchemaVersion)
	}
	if err := rules.validateStructure(); err != nil {
		return nil, fmt.Errorf("competitive map rules: %w", err)
	}
	return &rules, nil
}

func (rules *CompetitiveMapRules) validateStructure() error {
	if rules == nil {
		return fmt.Errorf("rules are nil")
	}

	distributionIDs := make(map[string]struct{}, len(rules.Distributions))
	for index := range rules.Distributions {
		distribution := &rules.Distributions[index]
		if err := validateUniqueID(distribution.ID, distributionIDs); err != nil {
			return fmt.Errorf("distributions[%d]: %w", index, err)
		}
		if err := validateRuleName(distribution.Name); err != nil {
			return fmt.Errorf("distributions[%d].name: %w", index, err)
		}
		if err := validateConfiguredItems(distribution.Items); err != nil {
			return fmt.Errorf("distributions[%d]: %w", index, err)
		}
		if err := validatePipelineProfile(distribution.PipelineProfile); err != nil {
			return fmt.Errorf("distributions[%d]: %w", index, err)
		}
		if distribution.PipelineProfile != nil && *distribution.PipelineProfile == CompetitiveWallItemPipelineBoundedUniform {
			minimum, maximum := 0, 0
			for _, item := range distribution.Items {
				if item.EffectiveChancePercent() != 100 {
					return fmt.Errorf("distributions[%d] bounded_uniform item %d must have 100%% chance", index, item.SceneID)
				}
				minimum += int(item.Minimum)
				maximum += int(item.Maximum)
			}
			if distribution.TotalMinimum < 0 || distribution.TotalMaximum < distribution.TotalMinimum || distribution.TotalMaximum < minimum || distribution.TotalMinimum > maximum {
				return fmt.Errorf("distributions[%d] total range %d..%d cannot be reached by item ranges %d..%d", index, distribution.TotalMinimum, distribution.TotalMaximum, minimum, maximum)
			}
		} else if distribution.TotalMinimum != 0 || distribution.TotalMaximum != 0 {
			return fmt.Errorf("distributions[%d] total range requires bounded_uniform pipeline", index)
		}
	}

	selectorIDs := make(map[string]struct{}, len(rules.ModeRules)+len(rules.FamilyRules)+len(rules.MapRules))
	seenNativeRules := make(map[uint32]struct{}, len(rules.ModeRules))
	for index := range rules.ModeRules {
		rule := &rules.ModeRules[index]
		if err := validateSelector(rule.ID, rule.Name, rule.DistributionID, selectorIDs, distributionIDs); err != nil {
			return fmt.Errorf("mode_rules[%d]: %w", index, err)
		}
		if rule.NativeRuleID == 0 {
			return fmt.Errorf("mode_rules[%d].native_rule_id must be non-zero", index)
		}
		if _, duplicate := seenNativeRules[rule.NativeRuleID]; duplicate {
			return fmt.Errorf("mode_rules repeats native_rule_id %d", rule.NativeRuleID)
		}
		seenNativeRules[rule.NativeRuleID] = struct{}{}
		if _, ok := LookupCompetitiveRuleByNativeID(rule.NativeRuleID); !ok {
			return fmt.Errorf("mode_rules[%d] references unknown native_rule_id %d", index, rule.NativeRuleID)
		}
	}

	seenFamilies := make(map[string]struct{}, len(rules.FamilyRules))
	for index := range rules.FamilyRules {
		rule := &rules.FamilyRules[index]
		if err := validateSelector(rule.ID, rule.Name, rule.DistributionID, selectorIDs, distributionIDs); err != nil {
			return fmt.Errorf("family_rules[%d]: %w", index, err)
		}
		if rule.Family == "" || strings.TrimSpace(rule.Family) != rule.Family {
			return fmt.Errorf("family_rules[%d].family must be a non-empty trimmed value", index)
		}
		if _, duplicate := seenFamilies[rule.Family]; duplicate {
			return fmt.Errorf("family_rules repeats family %q", rule.Family)
		}
		seenFamilies[rule.Family] = struct{}{}
	}

	seenMaps := make(map[uint32]struct{}, len(rules.MapRules))
	for index := range rules.MapRules {
		rule := &rules.MapRules[index]
		if err := validateSelector(rule.ID, rule.Name, rule.DistributionID, selectorIDs, distributionIDs); err != nil {
			return fmt.Errorf("map_rules[%d]: %w", index, err)
		}
		if rule.MapID == 0 {
			return fmt.Errorf("map_rules[%d].map_id must be non-zero", index)
		}
		if _, duplicate := seenMaps[rule.MapID]; duplicate {
			return fmt.Errorf("map_rules repeats map_id %d", rule.MapID)
		}
		seenMaps[rule.MapID] = struct{}{}
	}
	return nil
}

func validateSelector(id, name, distributionID string, seenIDs, distributionIDs map[string]struct{}) error {
	if err := validateUniqueID(id, seenIDs); err != nil {
		return err
	}
	if err := validateRuleName(name); err != nil {
		return fmt.Errorf("name: %w", err)
	}
	if _, ok := distributionIDs[distributionID]; !ok {
		return fmt.Errorf("distribution_id %q does not exist", distributionID)
	}
	return nil
}

func validateUniqueID(id string, seen map[string]struct{}) error {
	if id == "" || strings.TrimSpace(id) != id {
		return fmt.Errorf("id must be a non-empty trimmed value")
	}
	if _, duplicate := seen[id]; duplicate {
		return fmt.Errorf("duplicate id %q", id)
	}
	seen[id] = struct{}{}
	return nil
}

func validateRuleName(name string) error {
	if name == "" || strings.TrimSpace(name) != name {
		return fmt.Errorf("must be a non-empty trimmed value")
	}
	return nil
}

func validatePipelineProfile(profile *CompetitiveWallItemPipelineProfile) error {
	if profile != nil && *profile != CompetitiveWallItemPipelineCurrent && *profile != CompetitiveWallItemPipelineLiteralWall && *profile != CompetitiveWallItemPipelineBoundedUniform {
		return fmt.Errorf("pipeline_profile %q is unsupported", *profile)
	}
	return nil
}

func validateConfiguredItems(items []CompetitiveMapConfiguredWallItem) error {
	seenItems := make(map[uint32]struct{}, len(items))
	for index, item := range items {
		if item.SceneID == 0 || !sceneelement.IsClientID(item.SceneID) {
			return fmt.Errorf("items[%d].scene_id %d is not recognized by the client scene-element factory", index, item.SceneID)
		}
		if err := validateRuleName(item.Name); err != nil {
			return fmt.Errorf("items[%d].name %w", index, err)
		}
		if _, duplicate := seenItems[item.SceneID]; duplicate {
			return fmt.Errorf("items repeats scene_id %d", item.SceneID)
		}
		seenItems[item.SceneID] = struct{}{}
		if item.Minimum < 0 || item.Maximum < item.Minimum || item.Maximum > 32767 {
			return fmt.Errorf("items[%d] quantity range %d..%d is outside 0..32767", index, item.Minimum, item.Maximum)
		}
		if item.EffectiveChancePercent() > 100 {
			return fmt.Errorf("items[%d].chance_percent %d is outside 0..100", index, item.EffectiveChancePercent())
		}
	}
	return nil
}

func (catalog *Catalog) ApplyCompetitiveMapRules(rules *CompetitiveMapRules) error {
	if catalog == nil {
		return fmt.Errorf("competitive map catalog is nil")
	}
	if rules == nil {
		return fmt.Errorf("competitive map rules are nil")
	}
	if err := rules.validateStructure(); err != nil {
		return fmt.Errorf("competitive map rules: %w", err)
	}

	distributionByID := make(map[string]CompetitiveWallItemDistribution, len(rules.Distributions))
	for _, distribution := range rules.Distributions {
		distributionByID[distribution.ID] = distribution
	}
	modeByNativeRule := make(map[uint32]CompetitiveModeWallItemRule, len(rules.ModeRules))
	for _, rule := range rules.ModeRules {
		modeByNativeRule[rule.NativeRuleID] = rule
	}
	familyByName := make(map[string]CompetitiveFamilyWallItemRule, len(rules.FamilyRules))
	for _, rule := range rules.FamilyRules {
		familyByName[rule.Family] = rule
	}
	mapRuleByMap := make(map[uint32]CompetitiveMapWallItemRule, len(rules.MapRules))
	for _, rule := range rules.MapRules {
		if _, ok := catalog.competitiveMaps[rule.MapID]; !ok {
			return fmt.Errorf("map rule %q references uninstalled competitive map %d", rule.ID, rule.MapID)
		}
		mapRuleByMap[rule.MapID] = rule
	}
	installedFamilies := make(map[string]struct{})
	for _, entry := range catalog.competitiveMaps {
		installedFamilies[entry.Family] = struct{}{}
	}
	for _, rule := range rules.FamilyRules {
		if _, ok := installedFamilies[rule.Family]; !ok {
			return fmt.Errorf("family rule %q references uninstalled family %q", rule.ID, rule.Family)
		}
	}

	for _, mapID := range catalog.AllCompetitiveIDs() {
		entry := catalog.competitiveMaps[mapID]
		modeRule, ok := modeByNativeRule[entry.NativeRule]
		if !ok {
			return fmt.Errorf("competitive map %d native rule %d has no JSON mode rule", mapID, entry.NativeRule)
		}

		entry.WallItemRules = nil
		entry.ResolvedWallItemRules = nil
		entry.AppliedWallItemOverrideIDs = nil
		entry.AppliedWallItemOverrides = nil
		entry.WallItemPipelineProfile = CompetitiveWallItemPipelineCurrent
		entry.WallItemTotalMinimum = 0
		entry.WallItemTotalMaximum = 0
		if err := applyCompetitiveDistribution(&entry, modeRule.ID, modeRule.DistributionID, CompetitiveMapOverrideModeRule, distributionByID[modeRule.DistributionID]); err != nil {
			return err
		}

		if familyRule, hasFamilyRule := familyByName[entry.Family]; hasFamilyRule {
			if err := applyCompetitiveDistribution(&entry, familyRule.ID, familyRule.DistributionID, CompetitiveMapOverrideFamilyRule, distributionByID[familyRule.DistributionID]); err != nil {
				return err
			}
		}

		mapRule, hasMapRule := mapRuleByMap[mapID]
		if entry.RequiredItemField != 0 && !hasMapRule {
			return fmt.Errorf("item-field competitive map %d (%s) requires an explicit JSON map rule", mapID, entry.Name)
		}
		if hasMapRule {
			if err := applyCompetitiveDistribution(&entry, mapRule.ID, mapRule.DistributionID, CompetitiveMapOverrideMapRule, distributionByID[mapRule.DistributionID]); err != nil {
				return err
			}
		}
		catalog.competitiveMaps[mapID] = entry
	}
	return nil
}

func applyCompetitiveDistribution(entry *CompetitiveMap, selectorID, distributionID string, level CompetitiveMapOverrideLevel, distribution CompetitiveWallItemDistribution) error {
	if err := validateDistributionForMap(*entry, selectorID, distribution.Items); err != nil {
		return err
	}
	entry.ResolvedWallItemRules = nil
	entry.WallItemPipelineProfile = CompetitiveWallItemPipelineCurrent
	entry.WallItemTotalMinimum = distribution.TotalMinimum
	entry.WallItemTotalMaximum = distribution.TotalMaximum
	if distribution.PipelineProfile != nil {
		entry.WallItemPipelineProfile = *distribution.PipelineProfile
	}

	origin := CompetitiveWallItemOriginModeRule
	switch level {
	case CompetitiveMapOverrideFamilyRule:
		origin = CompetitiveWallItemOriginFamilyRule
	case CompetitiveMapOverrideMapRule:
		origin = CompetitiveWallItemOriginMapRule
	}
	for _, item := range distribution.Items {
		chance := item.EffectiveChancePercent()
		entry.ResolvedWallItemRules = append(entry.ResolvedWallItemRules, CompetitiveResolvedWallItemRule{
			CompetitiveWallItemRule: CompetitiveWallItemRule{
				SceneID: item.SceneID, Minimum: int16(item.Minimum), Maximum: int16(item.Maximum), Probability: float32(chance) / 100,
			},
			Origin: origin, OverrideID: selectorID, ChancePercent: &chance,
		})
	}
	entry.AppliedWallItemOverrideIDs = append(entry.AppliedWallItemOverrideIDs, selectorID)
	entry.AppliedWallItemOverrides = append(entry.AppliedWallItemOverrides, CompetitiveAppliedWallItemOverride{
		ID: selectorID, Level: level, Mode: CompetitiveMapOverrideReplace, DistributionID: distributionID,
	})
	entry.syncResolvedWallItemRules()
	return nil
}

func validateDistributionForMap(entry CompetitiveMap, selectorID string, items []CompetitiveMapConfiguredWallItem) error {
	if entry.NativeRule != 1 {
		return nil
	}
	for _, item := range items {
		if !sceneelement.IsDeterministicCompetitivePickup(sceneelement.ID(item.SceneID)) {
			return fmt.Errorf("competitive map rule %q may apply scene ID %d to rule-1 map %d, but the deterministic battle engine does not support it", selectorID, item.SceneID, entry.ID)
		}
	}
	return nil
}

func (entry *CompetitiveMap) syncResolvedWallItemRules() {
	entry.WallItemRules = make([]CompetitiveWallItemRule, len(entry.ResolvedWallItemRules))
	for index, resolved := range entry.ResolvedWallItemRules {
		entry.WallItemRules[index] = resolved.CompetitiveWallItemRule
	}
}

func cloneCompetitiveResolvedWallItemRules(rules []CompetitiveResolvedWallItemRule) []CompetitiveResolvedWallItemRule {
	result := append([]CompetitiveResolvedWallItemRule(nil), rules...)
	for index := range result {
		if result[index].ChancePercent != nil {
			chance := *result[index].ChancePercent
			result[index].ChancePercent = &chance
		}
	}
	return result
}
