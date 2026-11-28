// Package craftcatalog owns the original client-side synthesis and avatar
// forge definitions. Keeping these rules outside the protocol adapter makes
// item validation and persistence independently testable.
package craftcatalog

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"qqtang/internal/protocol/game"
)

// ForgeOperation values come from uiShop.pyc's g_Operator tuple (1, 3, 4).
// Value 2 is intentionally not assigned: it is not one of the three avatar
// forge actions exposed by this client.
type ForgeOperation byte

const (
	ForgeApply  ForgeOperation = 1
	ForgeRevert ForgeOperation = 3
	ForgeSplit  ForgeOperation = 4
)

func (operation ForgeOperation) Valid() bool {
	return operation == ForgeApply || operation == ForgeRevert || operation == ForgeSplit
}

type ForgeClass string

// Every forge category the client config can declare is implemented, so any
// equipment type listed in avatarforge.ini (including face and equip) can be
// forged instead of being treated as a reserved placeholder.
const (
	ForgeCap   ForgeClass = "cap"
	ForgeBody  ForgeClass = "body"
	ForgeWing  ForgeClass = "wing"
	ForgeBomb  ForgeClass = "bomb"
	ForgeFace  ForgeClass = "face"
	ForgeEquip ForgeClass = "equip"
)

// ForgeColor is the index consumed by the client's AvatarForge_wear path.
// The original config uses red for index 3 even though some item descriptions
// call the same visual family orange.
type ForgeColor byte

const (
	ForgeColorWhite ForgeColor = iota
	ForgeColorBlack
	ForgeColorBlue
	ForgeColorRed
	ForgeColorGreen
	ForgeColorPurple
)

var defaultForgeColorNames = map[string]ForgeColor{
	"white": ForgeColorWhite, "black": ForgeColorBlack,
	"blue": ForgeColorBlue, "red": ForgeColorRed,
	"green": ForgeColorGreen, "purple": ForgeColorPurple,
	"orange": ForgeColor(6), "yellow": ForgeColor(7), "pink": ForgeColor(8),
	"cyan": ForgeColor(9), "gold": ForgeColor(10), "silver": ForgeColor(11),
	"gray": ForgeColor(12), "brown": ForgeColor(13), "magenta": ForgeColor(14),
	"olive": ForgeColor(15), "teal": ForgeColor(16), "navy": ForgeColor(17),
	"maroon": ForgeColor(18), "lime": ForgeColor(19),
	"amethyst": ForgeColor(20), "ruby": ForgeColor(21), "sapphire": ForgeColor(22),
	"emerald": ForgeColor(23), "topaz": ForgeColor(24), "opal": ForgeColor(25),
	"garnet": ForgeColor(26), "aquamarine": ForgeColor(27), "turquoise": ForgeColor(28),
	"jade": ForgeColor(29), "pearl": ForgeColor(30), "bronze": ForgeColor(31),
	"copper": ForgeColor(32), "ivory": ForgeColor(33), "lavender": ForgeColor(34),
	"mint": ForgeColor(35), "peach": ForgeColor(36), "rose": ForgeColor(37),
	"indigo": ForgeColor(38), "salmon": ForgeColor(39),
	"rainbow": ForgeColor(40),
}

type ForgeItem struct {
	ItemID uint16
	Class  ForgeClass
}

type EffectForm struct {
	ID        byte
	Class     ForgeClass
	Level     byte
	Name      string
	Direction byte
}

type MaterialRule struct {
	ItemID                  uint16
	SuccessPercent          int
	LevelWeights            []LevelWeight
	ColorWeights            []ColorWeight
	BlackPercentBasisPoints int
}

type LevelWeight struct {
	Level  byte
	Weight uint64
}

type ColorWeight struct {
	Color  ForgeColor
	Weight uint64
}

type MaterialCost struct {
	ItemID   uint16
	Quantity uint32
}

type Catalog struct {
	Version   uint32
	Items     map[uint16]ForgeItem
	Effects   map[byte]EffectForm
	Colors    map[ForgeColor]string
	Materials map[uint16]MaterialRule
	Split     MaterialCost
	Revert    MaterialCost
}

type ForgePlan struct {
	Operation        ForgeOperation
	Succeeded        bool
	TargetItemID     uint16
	MaterialItemID   uint16
	MaterialQuantity uint32
	PreviousEffect   byte
	PreviousColor    byte
	Effect           byte
	Color            byte
}

type forgeRulesFile struct {
	Version   uint32                  `json:"version"`
	Materials []forgeMaterialRuleJSON `json:"materials"`
}

type forgeMaterialRuleJSON struct {
	ItemID         uint16            `json:"item_id"`
	SuccessPercent *int              `json:"success_percent"`
	LevelWeights   map[string]uint64 `json:"level_weights"`
	ColorWeights   map[string]uint64 `json:"color_weights"`
	BlackPercent   *json.Number      `json:"black_percent"`
}

//go:embed assets/forge-rules.json
var defaultForgeRulesJSON []byte

// LoadForge combines stable client-side forge definitions with server-owned
// material probabilities embedded in the binary. The probability rules never
// depend on itemCFG.py and cannot be overridden at runtime.
func LoadForge(clientRoot string) (*Catalog, error) {
	if strings.TrimSpace(clientRoot) == "" {
		return nil, fmt.Errorf("avatar forge client root is empty")
	}
	materialRules, err := loadDefaultForgeMaterialRules()
	if err != nil {
		return nil, err
	}
	file, err := os.Open(filepath.Join(clientRoot, "config", "avatarforge.ini"))
	if err != nil {
		return nil, fmt.Errorf("open avatar forge config: %w", err)
	}
	defer file.Close()
	return parseForge(file, materialRules)
}

func parseForge(reader io.Reader, materialRules map[uint16]MaterialRule) (*Catalog, error) {
	catalog := &Catalog{
		Items: make(map[uint16]ForgeItem), Effects: make(map[byte]EffectForm),
		Colors: make(map[ForgeColor]string), Materials: make(map[uint16]MaterialRule),
	}
	sections := make(map[string]map[string]string)
	section := ""
	scanner := bufio.NewScanner(reader)
	// The shipped 2008 INI uses bare carriage returns rather than CRLF.
	// bufio.ScanLines does not split that legacy form.
	scanner.Split(scanLegacyLines)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if sections[section] == nil {
				sections[section] = make(map[string]string)
			}
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found || section == "" {
			continue
		}
		sections[section][strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read avatar forge config: %w", err)
	}
	version, err := parseUint(sections["public"]["version"], 32, "public.version")
	if err != nil {
		return nil, err
	}
	catalog.Version = uint32(version)

	forgeTypeCount, err := parseUint(sections["forgetype"]["count"], 8, "forgetype.count")
	if err != nil {
		return nil, err
	}
	emptyReservedClasses := make(map[ForgeClass]bool)
	for index := uint64(1); index <= forgeTypeCount; index++ {
		name := fmt.Sprintf("forgetype.%d", index)
		values := sections[name]
		class := ForgeClass(strings.ToLower(values["typename"]))
		lineCount, parseErr := parseUint(values["count"], 16, name+".count")
		if parseErr != nil {
			return nil, parseErr
		}
		if !supportedForgeClass(class) {
			// Categories outside the implemented set are still accepted when
			// the client declares them empty, so an unfamiliar build stays
			// loadable without silently enabling rules the server does not
			// implement.  face and equip are implemented, so they only reach
			// this branch when they declare items the server cannot handle.
			if lineCount == 0 {
				emptyReservedClasses[class] = true
				continue
			}
			return nil, fmt.Errorf("%s has unsupported typename %q with %d item lines", name, class, lineCount)
		}
		for lineIndex := uint64(1); lineIndex <= lineCount; lineIndex++ {
			for _, token := range strings.Fields(values[fmt.Sprintf("item.%d", lineIndex)]) {
				itemID, parseErr := parseUint(token, 16, name+" item")
				if parseErr != nil {
					return nil, parseErr
				}
				id := uint16(itemID)
				if existing, found := catalog.Items[id]; found && existing.Class != class {
					return nil, fmt.Errorf("forge item %d belongs to both %s and %s", id, existing.Class, class)
				}
				catalog.Items[id] = ForgeItem{ItemID: id, Class: class}
			}
		}
	}

	formCount, err := parseUint(sections["effectform"]["formcount"], 8, "effectform.formcount")
	if err != nil {
		return nil, err
	}
	for index := uint64(1); index <= formCount; index++ {
		key := fmt.Sprintf("form.%d", index)
		name := strings.ToLower(sections["effectform"][key])
		class, level, parseErr := splitEffectName(name)
		if parseErr != nil {
			return nil, parseErr
		}
		if !supportedForgeClass(class) {
			if emptyReservedClasses[class] {
				continue
			}
			return nil, fmt.Errorf("invalid avatar forge effect form %q", name)
		}
		direction, _ := strconv.ParseUint(sections["effectform"][key+".direction"], 10, 8)
		catalog.Effects[byte(index)] = EffectForm{ID: byte(index), Class: class, Level: level, Name: name, Direction: byte(direction)}
	}

	// The full client config declares six categories (cap, body, wing, bomb,
	// face, equip) while trimmed builds declare only the first four, so the
	// completeness rule follows what the config actually ships: every declared
	// category needs its whole level ladder and the four core ones must exist.
	forgeClasses := make(map[ForgeClass]int)
	for _, form := range catalog.Effects {
		forgeClasses[form.Class]++
	}
	if len(catalog.Effects) != 5*len(forgeClasses) {
		return nil, fmt.Errorf("avatar forge effect forms are incomplete: effects=%d classes=%d", len(catalog.Effects), len(forgeClasses))
	}
	for _, class := range []ForgeClass{ForgeCap, ForgeBody, ForgeWing, ForgeBomb} {
		if forgeClasses[class] != 5 {
			return nil, fmt.Errorf("avatar forge effect class %q has %d forms, want 5", class, forgeClasses[class])
		}
	}

	colorCount, err := parseUint(sections["colorlist.1"]["colorcount"], 8, "colorlist.1.colorcount")
	if err != nil {
		return nil, err
	}
	for index := uint64(0); index < colorCount; index++ {
		name := strings.ToLower(sections["colorlist.1"][fmt.Sprintf("color.%d", index)])
		color, known := forgeColorByName(name)
		if !known || uint64(color) != index {
			return nil, fmt.Errorf("avatar forge color %d has incompatible name %q", index, name)
		}
		catalog.Colors[ForgeColor(index)] = name
	}

	materialIDs := strings.Fields(sections["material"]["item.1"])
	for _, token := range materialIDs {
		itemID, parseErr := parseUint(token, 16, "material item")
		if parseErr != nil {
			return nil, parseErr
		}
		rule, found := materialRules[uint16(itemID)]
		if !found {
			return nil, fmt.Errorf("avatar forge material %d has no configured probability rule", itemID)
		}
		catalog.Materials[rule.ItemID] = rule
	}
	if len(catalog.Materials) != len(materialRules) {
		return nil, fmt.Errorf("avatar forge rules contain %d materials, client config contains %d", len(materialRules), len(catalog.Materials))
	}
	for _, rule := range catalog.Materials {
		for _, candidate := range rule.LevelWeights {
			for class := range forgeClasses {
				if _, found := catalog.effectFor(class, candidate.Level); !found {
					return nil, fmt.Errorf("avatar forge material %d refers to unavailable level %d", rule.ItemID, candidate.Level)
				}
			}
		}
		for _, candidate := range rule.ColorWeights {
			if _, found := catalog.Colors[candidate.Color]; !found {
				return nil, fmt.Errorf("avatar forge material %d refers to unavailable color %d", rule.ItemID, candidate.Color)
			}
		}
	}
	if catalog.Split, err = parseCost(sections["split"], "split"); err != nil {
		return nil, err
	}
	if catalog.Revert, err = parseCost(sections["revert"], "revert"); err != nil {
		return nil, err
	}
	if len(catalog.Items) == 0 || len(forgeClasses) < 4 || len(catalog.Colors) != len(defaultForgeColorNames) || len(catalog.Materials) != len(materialIDs) {
		return nil, fmt.Errorf("avatar forge config is incomplete: items=%d effects=%d colors=%d materials=%d", len(catalog.Items), len(catalog.Effects), len(catalog.Colors), len(catalog.Materials))
	}
	return catalog, nil
}

func supportedForgeClass(class ForgeClass) bool {
	switch class {
	case ForgeCap, ForgeBody, ForgeWing, ForgeBomb, ForgeFace, ForgeEquip:
		return true
	}
	return false
}

func scanLegacyLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for index, value := range data {
		if value != '\r' && value != '\n' {
			continue
		}
		advance = index + 1
		if value == '\r' && advance < len(data) && data[advance] == '\n' {
			advance++
		}
		return advance, data[:index], nil
	}
	if atEOF && len(data) != 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

func loadDefaultForgeMaterialRules() (map[uint16]MaterialRule, error) {
	return decodeForgeMaterialRules(bytes.NewReader(defaultForgeRulesJSON))
}

func decodeForgeMaterialRules(reader io.Reader) (map[uint16]MaterialRule, error) {
	var configured forgeRulesFile
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&configured); err != nil {
		return nil, fmt.Errorf("decode avatar forge rules: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode avatar forge rules: multiple JSON values")
		}
		return nil, fmt.Errorf("decode avatar forge rules: %w", err)
	}
	if configured.Version != 2 {
		return nil, fmt.Errorf("avatar forge rules version %d, want 2", configured.Version)
	}

	rules := make(map[uint16]MaterialRule, len(configured.Materials))
	for index, source := range configured.Materials {
		field := fmt.Sprintf("materials[%d]", index)
		if source.ItemID == 0 {
			return nil, fmt.Errorf("avatar forge %s.item_id is zero", field)
		}
		if _, found := rules[source.ItemID]; found {
			return nil, fmt.Errorf("avatar forge material %d is duplicated", source.ItemID)
		}
		if source.SuccessPercent == nil {
			return nil, fmt.Errorf("avatar forge material %d has no success_percent", source.ItemID)
		}
		if *source.SuccessPercent < 0 || *source.SuccessPercent > 100 {
			return nil, fmt.Errorf("avatar forge material %d success_percent is outside 0..100", source.ItemID)
		}
		if source.BlackPercent == nil {
			return nil, fmt.Errorf("avatar forge material %d has no black_percent", source.ItemID)
		}
		blackBasisPoints, parseErr := percentToBasisPoints(*source.BlackPercent)
		if parseErr != nil {
			return nil, fmt.Errorf("avatar forge material %d black_percent: %w", source.ItemID, parseErr)
		}
		if blackBasisPoints < 0 || blackBasisPoints > 10000 {
			return nil, fmt.Errorf("avatar forge material %d black_percent is outside 0..100", source.ItemID)
		}

		rule := MaterialRule{
			ItemID: source.ItemID, SuccessPercent: *source.SuccessPercent,
			BlackPercentBasisPoints: blackBasisPoints,
		}
		levelTotal := uint64(0)
		seenLevels := make(map[byte]bool, len(source.LevelWeights))
		for value, weight := range source.LevelWeights {
			level, parseErr := strconv.ParseUint(value, 10, 8)
			if parseErr != nil || level < 1 || level > 5 {
				return nil, fmt.Errorf("avatar forge material %d has invalid level %q", source.ItemID, value)
			}
			if seenLevels[byte(level)] {
				return nil, fmt.Errorf("avatar forge material %d has duplicate level %d", source.ItemID, level)
			}
			seenLevels[byte(level)] = true
			if addErr := addForgeWeight(&levelTotal, weight); addErr != nil {
				return nil, fmt.Errorf("avatar forge material %d level_weights: %w", source.ItemID, addErr)
			}
			rule.LevelWeights = append(rule.LevelWeights, LevelWeight{Level: byte(level), Weight: weight})
		}
		if levelTotal == 0 {
			return nil, fmt.Errorf("avatar forge material %d level_weights has no positive weight", source.ItemID)
		}
		sortLevelWeights(rule.LevelWeights)

		colorTotal := uint64(0)
		seenColors := make(map[ForgeColor]bool, len(source.ColorWeights))
		for value, weight := range source.ColorWeights {
			color, found := forgeColorByName(strings.ToLower(strings.TrimSpace(value)))
			if !found || color == ForgeColorWhite || color == ForgeColorBlack {
				return nil, fmt.Errorf("avatar forge material %d has invalid ordinary color %q", source.ItemID, value)
			}
			if seenColors[color] {
				return nil, fmt.Errorf("avatar forge material %d has duplicate color %q", source.ItemID, value)
			}
			seenColors[color] = true
			if addErr := addForgeWeight(&colorTotal, weight); addErr != nil {
				return nil, fmt.Errorf("avatar forge material %d color_weights: %w", source.ItemID, addErr)
			}
			rule.ColorWeights = append(rule.ColorWeights, ColorWeight{Color: color, Weight: weight})
		}
		if colorTotal == 0 {
			return nil, fmt.Errorf("avatar forge material %d color_weights has no positive weight", source.ItemID)
		}
		sortColorWeights(rule.ColorWeights)
		rules[rule.ItemID] = rule
	}
	if len(rules) == 0 {
		return nil, fmt.Errorf("avatar forge rules contain no materials")
	}
	return rules, nil
}

func percentToBasisPoints(percent json.Number) (int, error) {
	value, ok := new(big.Rat).SetString(percent.String())
	if !ok {
		return 0, fmt.Errorf("%q is not a number", percent)
	}
	scaled := new(big.Rat).Mul(value, big.NewRat(100, 1))
	if !scaled.IsInt() {
		return 0, fmt.Errorf("%s has more than two decimal places", percent)
	}
	if !scaled.Num().IsInt64() {
		return 0, fmt.Errorf("%s is outside the supported range", percent)
	}
	return int(scaled.Num().Int64()), nil
}

func forgeColorByName(name string) (ForgeColor, bool) {
	color, found := defaultForgeColorNames[name]
	return color, found
}

func addForgeWeight(total *uint64, weight uint64) error {
	if ^uint64(0)-*total < weight {
		return fmt.Errorf("weight total overflows uint64")
	}
	*total += weight
	return nil
}

func sortLevelWeights(values []LevelWeight) {
	for index := 1; index < len(values); index++ {
		for cursor := index; cursor > 0 && values[cursor].Level < values[cursor-1].Level; cursor-- {
			values[cursor], values[cursor-1] = values[cursor-1], values[cursor]
		}
	}
}

func sortColorWeights(values []ColorWeight) {
	for index := 1; index < len(values); index++ {
		for cursor := index; cursor > 0 && values[cursor].Color < values[cursor-1].Color; cursor-- {
			values[cursor], values[cursor-1] = values[cursor-1], values[cursor]
		}
	}
}

func (catalog *Catalog) Plan(operation ForgeOperation, item game.ItemInfo, materialID uint16, entropy io.Reader) (ForgePlan, error) {
	if catalog == nil || !operation.Valid() || item.ItemID == 0 || !item.Active() {
		return ForgePlan{}, fmt.Errorf("invalid avatar forge request")
	}
	plan := ForgePlan{
		Operation: operation, TargetItemID: item.ItemID, MaterialItemID: materialID,
		PreviousEffect: item.ItemEffect, PreviousColor: item.ItemColor,
	}
	switch operation {
	case ForgeApply:
		definition, found := catalog.Items[item.ItemID]
		if !found {
			return ForgePlan{}, fmt.Errorf("item %d is not listed by avatarforge.ini", item.ItemID)
		}
		material, found := catalog.Materials[materialID]
		if !found {
			return ForgePlan{}, fmt.Errorf("item %d is not an avatar forge crystal", materialID)
		}
		plan.MaterialQuantity = 1
		plan.Effect = item.ItemEffect
		plan.Color = item.ItemColor
		succeeded, err := rollPercent(entropy, material.SuccessPercent)
		if err != nil {
			return ForgePlan{}, err
		}
		if !succeeded {
			return plan, nil
		}
		currentLevel := byte(0)
		if item.ItemEffect != 0 {
			current, ok := catalog.Effects[item.ItemEffect]
			if !ok || current.Class != definition.Class {
				return ForgePlan{}, fmt.Errorf("item %d has incompatible forge effect %d", item.ItemID, item.ItemEffect)
			}
			currentLevel = current.Level
		}
		levelIndex, err := chooseLevelIndex(entropy, material.LevelWeights)
		if err != nil {
			return ForgePlan{}, err
		}
		colorIndex, err := chooseColorIndex(entropy, material.ColorWeights)
		if err != nil {
			return ForgePlan{}, err
		}
		selectedLevel := material.LevelWeights[levelIndex].Level
		if currentLevel == 0 || selectedLevel > currentLevel {
			form, found := catalog.effectFor(definition.Class, selectedLevel)
			if !found {
				return ForgePlan{}, fmt.Errorf("no %s level %d effect form", definition.Class, selectedLevel)
			}
			plan.Effect = form.ID
		}
		plan.Succeeded = true
		plan.Color = byte(material.ColorWeights[colorIndex].Color)
		black, err := rollBasisPoints(entropy, material.BlackPercentBasisPoints)
		if err != nil {
			return ForgePlan{}, err
		}
		if black {
			plan.Color = byte(ForgeColorBlack)
		}
	case ForgeSplit:
		plan.Succeeded = true
		if materialID != catalog.Split.ItemID {
			return ForgePlan{}, fmt.Errorf("split material %d, want %d", materialID, catalog.Split.ItemID)
		}
		if item.ItemColor == 0 {
			return ForgePlan{}, fmt.Errorf("item %d has no forge color to split", item.ItemID)
		}
		plan.MaterialQuantity = catalog.Split.Quantity
		plan.Effect = item.ItemEffect
		plan.Color = 0
	case ForgeRevert:
		plan.Succeeded = true
		if materialID != catalog.Revert.ItemID {
			return ForgePlan{}, fmt.Errorf("revert material %d, want %d", materialID, catalog.Revert.ItemID)
		}
		if item.ItemEffect == 0 && item.ItemColor == 0 {
			return ForgePlan{}, fmt.Errorf("item %d has no forge color or effect to revert", item.ItemID)
		}
		plan.MaterialQuantity = catalog.Revert.Quantity
		plan.Effect = 0
		plan.Color = 0
	}
	return plan, nil
}

func rollPercent(entropy io.Reader, percent int) (bool, error) {
	if entropy == nil {
		return false, fmt.Errorf("avatar forge entropy reader is nil")
	}
	if percent < 0 || percent > 100 {
		return false, fmt.Errorf("avatar forge success percent %d is outside 0..100", percent)
	}
	if percent == 0 || percent == 100 {
		return percent == 100, nil
	}
	// Discard the high tail so mapping a random byte to 0..99 is unbiased.
	const unbiasedLimit = 200
	for {
		var value [1]byte
		if _, err := io.ReadFull(entropy, value[:]); err != nil {
			return false, fmt.Errorf("read avatar forge probability entropy: %w", err)
		}
		if int(value[0]) >= unbiasedLimit {
			continue
		}
		return int(value[0])%100 < percent, nil
	}
}

func rollBasisPoints(entropy io.Reader, basisPoints int) (bool, error) {
	if entropy == nil {
		return false, fmt.Errorf("avatar forge entropy reader is nil")
	}
	if basisPoints < 0 || basisPoints > 10000 {
		return false, fmt.Errorf("avatar forge probability %d basis points is outside 0..10000", basisPoints)
	}
	if basisPoints == 0 || basisPoints == 10000 {
		return basisPoints == 10000, nil
	}
	// Discard the high tail so mapping a uint16 to 0..9999 is unbiased.
	const unbiasedLimit = 60000
	for {
		var raw [2]byte
		if _, err := io.ReadFull(entropy, raw[:]); err != nil {
			return false, fmt.Errorf("read avatar forge probability entropy: %w", err)
		}
		value := int(binary.LittleEndian.Uint16(raw[:]))
		if value >= unbiasedLimit {
			continue
		}
		return value%10000 < basisPoints, nil
	}
}

func (catalog *Catalog) effectFor(class ForgeClass, level byte) (EffectForm, bool) {
	for _, form := range catalog.Effects {
		if form.Class == class && form.Level == level {
			return form, true
		}
	}
	return EffectForm{}, false
}

func chooseLevelIndex(entropy io.Reader, candidates []LevelWeight) (int, error) {
	weights := make([]uint64, len(candidates))
	for index, candidate := range candidates {
		weights[index] = candidate.Weight
	}
	return chooseWeightedIndex(entropy, weights)
}

func chooseColorIndex(entropy io.Reader, candidates []ColorWeight) (int, error) {
	weights := make([]uint64, len(candidates))
	for index, candidate := range candidates {
		weights[index] = candidate.Weight
	}
	return chooseWeightedIndex(entropy, weights)
}

func chooseWeightedIndex(entropy io.Reader, weights []uint64) (int, error) {
	if entropy == nil {
		return 0, fmt.Errorf("avatar forge entropy reader is nil")
	}
	total := uint64(0)
	onlyPositive := -1
	for index, weight := range weights {
		if err := addForgeWeight(&total, weight); err != nil {
			return 0, fmt.Errorf("avatar forge candidate weights: %w", err)
		}
		if weight > 0 {
			if onlyPositive == -1 {
				onlyPositive = index
			} else {
				onlyPositive = -2
			}
		}
	}
	if total == 0 {
		return 0, fmt.Errorf("avatar forge candidate weights have no positive value")
	}
	if onlyPositive >= 0 {
		return onlyPositive, nil
	}
	// Reject the short leading range so modulo maps every accepted uint64 to
	// each weight bucket equally often.
	threshold := -total % total
	for {
		var raw [8]byte
		if _, err := io.ReadFull(entropy, raw[:]); err != nil {
			return 0, fmt.Errorf("read avatar forge entropy: %w", err)
		}
		value := binary.LittleEndian.Uint64(raw[:])
		if value < threshold {
			continue
		}
		selected := value % total
		for index, weight := range weights {
			if selected < weight {
				return index, nil
			}
			selected -= weight
		}
	}
}

func parseEffectName(name string) (ForgeClass, byte, error) {
	class, level, err := splitEffectName(name)
	if err != nil || !supportedForgeClass(class) {
		return "", 0, fmt.Errorf("invalid avatar forge effect form %q", name)
	}
	return class, level, nil
}

func splitEffectName(name string) (ForgeClass, byte, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	separator := len(name)
	for separator > 0 && name[separator-1] >= '0' && name[separator-1] <= '9' {
		separator--
	}
	if separator == 0 || separator == len(name) {
		return "", 0, fmt.Errorf("invalid avatar forge effect form %q", name)
	}
	level, err := strconv.ParseUint(name[separator:], 10, 8)
	if err != nil || level < 1 || level > 5 {
		return "", 0, fmt.Errorf("invalid avatar forge effect form %q", name)
	}
	return ForgeClass(name[:separator]), byte(level), nil
}

func parseCost(values map[string]string, name string) (MaterialCost, error) {
	itemID, err := parseUint(values["itemid"], 16, name+".itemid")
	if err != nil {
		return MaterialCost{}, err
	}
	quantity, err := parseUint(values["itemnum"], 32, name+".itemnum")
	if err != nil {
		return MaterialCost{}, err
	}
	return MaterialCost{ItemID: uint16(itemID), Quantity: uint32(quantity)}, nil
}

func parseUint(value string, bits int, field string) (uint64, error) {
	parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, bits)
	if err != nil {
		return 0, fmt.Errorf("parse avatar forge %s=%q: %w", field, value, err)
	}
	return parsed, nil
}
