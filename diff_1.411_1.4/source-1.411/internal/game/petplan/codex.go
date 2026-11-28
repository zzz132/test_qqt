package petplan

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"math/bits"
)

// A basis point is 0.01%; keep C/A's half-percent bonuses out of integer-percent math.
const CodexBonusDenominator uint64 = 10000

// CodexReleaseMinimumLevel gates new release bonuses; previously earned bonuses remain valid.
const CodexReleaseMinimumLevel uint16 = 4

var CodexTargets = [...]string{"积分", "勇气", "糖币", "亲密", "材料"}

// EffectiveCodexBasisPoints keeps historic stored/catalog rates readable.
// Intimacy alone retains one fifth of its percentage bonus (75% -> 15%).
func EffectiveCodexBasisPoints(target string, raw uint32) uint32 {
	if target == "亲密" {
		return raw / 5
	}
	return raw
}

// RewardGroupNumerator adds the pet's fixed and codex bonuses to the original
// base. A triggered double contributes another 100% of that same base.
// Explicit reward prohibitions must be enforced by the caller.
func RewardGroupNumerator(bonusBPS int64, doubled bool) uint64 {
	if doubled {
		if bonusBPS > math.MaxInt64-10000 {
			bonusBPS = math.MaxInt64
		} else {
			bonusBPS += 10000
		}
	}
	if bonusBPS < -10000 {
		bonusBPS = -10000
	}
	// All callers combine signed int32 percentages and uint32 codex rates.
	// This bound also keeps adding the 100% base safe for arbitrary inputs.
	if bonusBPS > math.MaxInt64-10000 {
		bonusBPS = math.MaxInt64 - 10000
	}
	return uint64(10000 + bonusBPS)
}

// RewardWithRemainder applies the single pet group, then adds old fractional
// credit once. A wide product makes extreme rates saturate instead of wrap.
func RewardWithRemainder(base uint32, bonusBPS int64, doubled bool, remainder uint32) (uint32, uint32) {
	hi, lo := bits.Mul64(uint64(base), RewardGroupNumerator(bonusBPS, doubled))
	lo, carry := bits.Add64(lo, uint64(remainder), 0)
	hi += carry
	upper, rest := bits.Div64(0, hi, CodexBonusDenominator)
	value, rest := bits.Div64(rest, lo, CodexBonusDenominator)
	if upper != 0 || value > math.MaxUint32 {
		return math.MaxUint32, uint32(rest)
	}
	return uint32(value), uint32(rest)
}

type CodexBonus struct {
	Target      string
	BasisPoints uint32
}

type CodexPet struct {
	Pet
	Bonuses []CodexBonus
}

//go:embed pet_codex_plan.json
var codexPlanJSON []byte

type codexPlan struct {
	Rates      map[Rank]uint32 `json:"rank_bonus_basis_points"`
	Counts     map[Rank]int    `json:"rank_attribute_counts"`
	Collection []struct {
		CardItemID uint16            `json:"card_item_id"`
		Bonuses    map[string]uint32 `json:"bonuses"`
	} `json:"collection"`
	Entries []struct {
		CardItemID uint16   `json:"card_item_id"`
		Targets    []string `json:"targets"`
	} `json:"entries"`
}

func loadCodexPlan() ([]CodexPet, []CodexPet) {
	var plan codexPlan
	if err := json.Unmarshal(codexPlanJSON, &plan); err != nil {
		panic(err)
	}
	result := make([]CodexPet, 0, len(plan.Entries))
	seen := make(map[uint16]bool)
	for _, entry := range plan.Entries {
		pet, ok := ByCardItem(entry.CardItemID)
		if !ok || IsPreviewCard(entry.CardItemID) || seen[entry.CardItemID] || plan.Rates[pet.Rank] == 0 || len(entry.Targets) != plan.Counts[pet.Rank] {
			panic(fmt.Sprintf("invalid pet codex card %d", entry.CardItemID))
		}
		seen[entry.CardItemID] = true
		bonuses := make([]CodexBonus, 0, len(entry.Targets))
		used := make(map[string]bool)
		for _, target := range entry.Targets {
			known := false
			for _, allowed := range CodexTargets {
				if target == allowed {
					known = true
				}
			}
			if !known || used[target] {
				panic(fmt.Sprintf("invalid pet codex target %q", target))
			}
			used[target] = true
			bonuses = append(bonuses, CodexBonus{Target: target, BasisPoints: plan.Rates[pet.Rank]})
		}
		result = append(result, CodexPet{Pet: pet, Bonuses: bonuses})
	}
	expected := 0
	for _, p := range All() {
		if !IsPreviewCard(p.CardItemID) {
			expected++
		}
	}
	if len(result) != expected {
		panic("pet codex plan does not cover the rated pet catalog")
	}
	collection := make([]CodexPet, 0, len(plan.Collection))
	for _, entry := range plan.Collection {
		id := entry.CardItemID
		pet, ok := ByCardItem(id)
		if !ok || seen[id] || !IsPreviewCard(id) || len(entry.Bonuses) != plan.Counts[pet.Rank] {
			panic(fmt.Sprintf("invalid collectible pet codex card %d", id))
		}
		seen[id] = true
		bonuses := make([]CodexBonus, 0, len(entry.Bonuses))
		for _, target := range CodexTargets {
			if rate := entry.Bonuses[target]; rate > 0 && rate <= uint32(CodexBonusDenominator) {
				bonuses = append(bonuses, CodexBonus{Target: target, BasisPoints: rate})
			}
		}
		if len(bonuses) != len(entry.Bonuses) {
			panic(fmt.Sprintf("invalid collectible pet codex bonus for card %d", id))
		}
		collection = append(collection, CodexPet{Pet: pet, Bonuses: bonuses})
	}
	return result, collection
}

var codexCatalog, collectionCatalog = loadCodexPlan()

// AllCodex returns the fixed, reviewed display order and one/two fixed rewards.
// These account bonuses are separate from a carried pet's innate talents.
func AllCodex() []CodexPet {
	return copyCodexCatalog(codexCatalog)
}

// CodexCollection contains the pets whose fixed bonuses vest after adoption.
func CodexCollection() []CodexPet {
	return copyCodexCatalog(collectionCatalog)
}

func copyCodexCatalog(catalog []CodexPet) []CodexPet {
	result := make([]CodexPet, len(catalog))
	for i, entry := range catalog {
		result[i] = entry
		result[i].Talents = append([]Talent(nil), entry.Talents...)
		result[i].Bonuses = append([]CodexBonus(nil), entry.Bonuses...)
	}
	return result
}

func CodexByPetType(petTypeID uint32) (CodexPet, bool) {
	for _, entry := range codexCatalog {
		if entry.PetTypeID == petTypeID {
			entry.Bonuses = append([]CodexBonus(nil), entry.Bonuses...)
			entry.Talents = append([]Talent(nil), entry.Talents...)
			return entry, true
		}
	}
	return CodexPet{}, false
}
