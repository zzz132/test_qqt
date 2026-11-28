package mapdata

import "math"

// WithDropQuantityBonuses returns a stage value with ordinary-adventure loot
// policy. Call it with false for contests; it neither changes shared rules nor
// accumulates bonuses when called again. Success chances and weighted shadow
// draws and original pet quantities stay unchanged.
func (stage AdventureStageRule) WithDropQuantityBonuses(_ byte, ordinaryAdventure bool) AdventureStageRule {
	stage.materialQuantityBonus, stage.petQuantityBonus = 0, 0
	stage.expandSkillBooks = false
	if !ordinaryAdventure {
		return stage
	}
	stage.expandSkillBooks = stage.AllPetSkillBookLevels
	// Difficulty mode has been retired. Stale saved difficulty values cannot
	// add materials or extra pets; original selected quantities are retained.
	return stage
}

// These eight itemCFG families each have ten contiguous, client-recognized
// levels. An existing skill-book shadow slot selects from its stage's level
// band, without replacement within one inventory. No new roll can replace or
// dilute an existing pet, food, material, or recipe selection.
var adventureSkillBookFamilies = [...]string{
	"糖币加加", "勇气加加", "积分加加", "声望加加",
	"材料多多", "积分多多", "勇气多多", "亲密多多",
}

func (stage AdventureStageRule) addMissingSkillBookDrop(selected []AdventureNPCDropItem, group AdventureNPCDropGroup, itemSeed uint32) []AdventureNPCDropItem {
	if !stage.expandSkillBooks || stage.MissingSkillBookChancePercent == 0 || group.DropCount == 0 || group.DropChance == 0 || len(selected) >= 10 {
		return selected
	}
	for _, item := range group.NormalItems {
		if item.Kind == "pet-skill-book" {
			return selected // Keep the exact existing skill-slot probability.
		}
	}
	for _, item := range selected {
		if item.Kind == "pet-card" {
			// Preserve the number of native subset slots whenever a pet was
			// selected, including both independent and weighted pet rolls.
			return selected
		}
	}
	state := mixAdventureDropState(itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(group.BossID)*adventureDropNPCMix ^ 0x83D2E6A9)
	if state%100 < uint32(stage.MissingSkillBookChancePercent) {
		selected = append(selected, AdventureNPCDropItem{ItemID: 27001, Quantity: 1, Weight: 1, Kind: "pet-skill-book"})
	}
	return selected
}

func (stage AdventureStageRule) applyDropBonuses(selected []AdventureNPCDropItem, bossID uint16, itemSeed uint32) []AdventureNPCDropItem {
	state := mixAdventureDropState(itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(bossID)*adventureDropNPCMix ^ 0x6C8E9CF5)
	var remaining []uint32
	if stage.expandSkillBooks {
		remaining = stage.skillBookCandidates()
	}
	for index := range selected {
		item := &selected[index]
		switch item.Kind {
		case "material":
			item.Quantity = saturatingAdventureDropQuantity(item.Quantity, stage.materialQuantityBonus)
		case "pet-card":
			item.Quantity = saturatingAdventureDropQuantity(item.Quantity, stage.petQuantityBonus)
		case "pet-skill-book":
			if len(remaining) == 0 {
				continue
			}
			state = mixAdventureDropState(state + uint32(index+1)*adventureDropNPCMix)
			draw := int(state % uint32(len(remaining)))
			item.ItemID = remaining[draw]
			family, level := (item.ItemID-27001)/10, (item.ItemID-27001)%10+1
			item.Name = adventureSkillBookFamilies[family] + adventureSkillLevelNames[level-1]
			item.Reference = "ordinary-adventure-stage-skill-book-band-20261023"
			remaining = append(remaining[:draw], remaining[draw+1:]...)
		}
	}
	return selected
}

var adventureSkillLevelNames = [...]string{"1级", "2级", "3级", "4级", "5级", "6级", "7级", "8级", "9级", "10级"}

func saturatingAdventureDropQuantity(quantity, bonus uint16) uint16 {
	return uint16(min(uint32(quantity)+uint32(bonus), math.MaxUint16))
}
