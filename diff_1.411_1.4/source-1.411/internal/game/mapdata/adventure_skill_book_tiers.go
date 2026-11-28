package mapdata

import (
	"fmt"
	"math"
)

// AdventureSkillBookTier assigns learned-book levels by the authored stage's
// strongest base NPC. This is frozen at rule load, before any runtime difficulty
// or participant scaling. Every family remains eligible in the selected band.
type AdventureSkillBookTier struct {
	MaxBaseHealth uint32 `json:"max_base_health"`
	MinLevel      byte   `json:"min_level"`
	MaxLevel      byte   `json:"max_level"`
}

func (rules *AdventureRules) validateSkillBookTiers() error {
	if len(rules.SkillBookTiers) == 0 {
		return nil // Older isolated rules retain their original all-level policy.
	}
	if !rules.AllPetSkillBookLevels {
		return fmt.Errorf("adventure skill-book tiers require all_pet_skill_book_levels")
	}
	var previous AdventureSkillBookTier
	for index, tier := range rules.SkillBookTiers {
		// Two or more levels provide at least 16 unique books, more than the
		// native ten-slot inventory. Sampling never has to leave a stale ID.
		if tier.MaxBaseHealth == 0 || tier.MinLevel < 1 || tier.MaxLevel > 10 || tier.MinLevel >= tier.MaxLevel {
			return fmt.Errorf("adventure skill-book tier %d has invalid health/level bounds", index)
		}
		if index == 0 && tier.MinLevel != 1 || index > 0 &&
			(tier.MaxBaseHealth <= previous.MaxBaseHealth || tier.MinLevel < previous.MinLevel ||
				tier.MaxLevel < previous.MaxLevel || tier.MinLevel > previous.MaxLevel+1) {
			return fmt.Errorf("adventure skill-book tiers must increase without missing a level")
		}
		previous = tier
	}
	if previous.MaxBaseHealth != math.MaxUint32 || previous.MaxLevel != 10 {
		return fmt.Errorf("adventure skill-book tiers must cover every base health and levels 1..10")
	}
	return nil
}

func (rules *AdventureRules) setStageSkillBookBand(stage *AdventureStageRule) {
	if len(rules.SkillBookTiers) == 0 {
		return
	}
	var strongest uint32
	for _, group := range stage.NPCDropGroups {
		for _, profile := range group.CombatProfiles {
			strongest = max(strongest, profile.Health)
		}
	}
	for _, tier := range rules.SkillBookTiers {
		if strongest <= tier.MaxBaseHealth {
			stage.SkillBookMinLevel, stage.SkillBookMaxLevel = tier.MinLevel, tier.MaxLevel
			return
		}
	}
}

func (stage AdventureStageRule) skillBookCandidates() []uint32 {
	low, high := stage.SkillBookMinLevel, stage.SkillBookMaxLevel
	if low < 1 || high > 10 || low >= high {
		low, high = 1, 10
	}
	books := make([]uint32, 0, 8*int(high-low+1))
	for family := uint32(0); family < 8; family++ {
		for level := low; level <= high; level++ {
			books = append(books, 27000+family*10+uint32(level))
		}
	}
	return books
}
