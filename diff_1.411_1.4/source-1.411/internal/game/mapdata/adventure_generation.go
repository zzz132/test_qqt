package mapdata

import (
	"fmt"
	"math"
)

const (
	adventureDropMapMix       = uint32(0x9E3779B9)
	adventureDropNPCMix       = uint32(0x85EBCA6B)
	adventureDropWallMix      = uint32(0xC2B2AE35)
	adventureDropMaterialMix  = uint32(0x27D4EB2F)
	adventureDropPetMix       = uint32(0xD168AAAD)
	adventureDropFallbackSeed = uint32(0xA341316C)
)

// AdventureWallItem is a protocol-independent hidden-wall selection. The
// legacy wire adapter is responsible for checking its narrower quantity type
// and converting it to GAME_ITEM_TYPE.
type AdventureWallItem struct {
	ItemID   uint32
	Quantity uint32
}

// SelectNPCDropInventory performs the server-owned deterministic weighted
// sample for one NPC type. The returned inventory is installed on every NPC
// instance in the group; the original client later chooses the visible subset
// when an instance is damaged or dies.
func (stage AdventureStageRule) SelectNPCDropInventory(group AdventureNPCDropGroup, itemSeed uint32) []AdventureNPCDropItem {
	selected := stage.selectNPCDropInventory(group, itemSeed)
	if stage.contestSAPetBonusApplied && group.contestSAPetResample {
		selected = stage.contestSAPetInventory(group, itemSeed, selected)
	}
	selected = stage.addMissingSkillBookDrop(selected, group, itemSeed)
	return stage.applyDropBonuses(selected, group.BossID, itemSeed)
}

func (stage AdventureStageRule) selectNPCDropInventory(group AdventureNPCDropGroup, itemSeed uint32) []AdventureNPCDropItem {
	state := itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(group.BossID)*adventureDropNPCMix
	if state == 0 {
		state = adventureDropFallbackSeed
	}
	// Avalanche the map/seed/NPC tuple before the probability check. Using the
	// raw xor/multiply value made adjacent NPC IDs visibly correlated.
	state = mixAdventureDropState(state)
	if pet := group.PetDrop; pet != nil && mixAdventureDropState(state^adventureDropPetMix)%100 < uint32(pet.ChancePercent) {
		return []AdventureNPCDropItem{{ItemID: pet.ItemID, Quantity: 1, Weight: 1,
			Kind: "pet-card", Name: pet.Name, Reference: "independent-boss-pet-drop"}}
	}
	var selected []AdventureNPCDropItem
	if state%100 < uint32(group.DropChance) {
		selected = selectAdventureNPCDropItems(group.NormalItems, int(group.DropCount), state)
	}
	// Use a separate random stream even if the original inventory roll failed.
	// Only materials enter this roll: cards, food and skill books keep their
	// original seed-by-seed selections. The shared stage seed keeps peers equal.
	bonusState := mixAdventureDropState(state ^ adventureDropMaterialMix)
	if group.ExtraMaterialChance == 0 || bonusState%100 >= uint32(group.ExtraMaterialChance) {
		return selected
	}
	materials := group.ExtraMaterialItems
	if len(materials) == 0 {
		for _, item := range group.NormalItems {
			if item.Kind == "material" {
				materials = append(materials, item)
			}
		}
	}
	bonus := selectAdventureNPCDropItems(materials, 1, bonusState)
	if len(bonus) == 0 {
		return selected
	}
	for index := range selected {
		if selected[index].ItemID == bonus[0].ItemID {
			quantity := uint32(selected[index].Quantity) + uint32(bonus[0].Quantity)
			if quantity > math.MaxUint16 {
				quantity = math.MaxUint16
			}
			selected[index].Quantity = uint16(quantity)
			return selected
		}
	}
	return append(selected, bonus[0])
}

func selectAdventureNPCDropItems(items []AdventureNPCDropItem, count int, state uint32) []AdventureNPCDropItem {
	candidates := append([]AdventureNPCDropItem(nil), items...)
	if count > len(candidates) {
		count = len(candidates)
	}
	if count <= 0 {
		return nil
	}
	listedMaterials := make([]AdventureNPCDropItem, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.MaterialRarityWeight > 0 {
			listedMaterials = append(listedMaterials, candidate)
		}
	}
	selected := make([]AdventureNPCDropItem, 0, count)
	for len(selected) < count && len(candidates) > 0 {
		var totalWeight uint32
		for _, candidate := range candidates {
			totalWeight += uint32(candidate.Weight)
		}
		if totalWeight == 0 {
			break
		}
		state = mixAdventureDropState(state + uint32(len(selected)+1)*adventureDropNPCMix)
		draw := state % totalWeight
		chosen := selectAdventureOriginalWeightedItem(candidates, draw)
		item := candidates[chosen]
		if item.MaterialRarityWeight > 0 {
			// Resolve only the listed material's identity by 3/2/1 weight.
			// The original weighted shadow draw and its removal stay intact,
			// so pet food, pet cards and unlisted materials are unchanged for
			// every seed, including subsequent draws without replacement.
			rarerIndex := selectAdventureListedMaterial(listedMaterials, mixAdventureDropState(state^adventureDropWallMix))
			item = listedMaterials[rarerIndex]
			listedMaterials = append(listedMaterials[:rarerIndex], listedMaterials[rarerIndex+1:]...)
		}
		selected = append(selected, item)
		candidates = append(candidates[:chosen], candidates[chosen+1:]...)
	}
	return selected
}

func selectAdventureOriginalWeightedItem(candidates []AdventureNPCDropItem, draw uint32) int {
	for index, candidate := range candidates {
		if draw < uint32(candidate.Weight) {
			return index
		}
		draw -= uint32(candidate.Weight)
	}
	return len(candidates) - 1
}

func selectAdventureListedMaterial(candidates []AdventureNPCDropItem, draw uint32) int {
	var total uint32
	for _, candidate := range candidates {
		total += uint32(candidate.MaterialRarityWeight)
	}
	if total == 0 {
		return -1
	}
	draw %= total
	for index, candidate := range candidates {
		if draw < uint32(candidate.MaterialRarityWeight) {
			return index
		}
		draw -= uint32(candidate.MaterialRarityWeight)
	}
	return len(candidates) - 1
}

// SelectWallItemInventory performs the route-specific hidden-wall rolls. It
// only knows static map policy; client scene-element support is deliberately a
// wire-adapter concern.
func (stage AdventureStageRule) SelectWallItemInventory(itemSeed uint32) ([]AdventureWallItem, error) {
	rolls := int(stage.WallDropRolls)
	if rolls == 0 {
		return nil, nil
	}
	if rolls > 5 || stage.WallDropChance == 0 || stage.WallDropChance > 100 {
		return nil, fmt.Errorf("map %d wall roll policy %d/%d is invalid", stage.MapID, rolls, stage.WallDropChance)
	}
	candidates := make([]AdventureNPCDropItem, 0, len(stage.WallItems))
	for _, item := range stage.WallItems {
		if item.Kind == "material" {
			candidates = append(candidates, item)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("map %d has no wall material candidates", stage.MapID)
	}

	state := itemSeed ^ stage.MapID*adventureDropMapMix ^ adventureDropWallMix
	if state == 0 {
		state = adventureDropFallbackSeed
	}
	quantities := make(map[uint32]uint32, len(candidates))
	for index := 0; index < rolls; index++ {
		state = mixAdventureDropState(state + uint32(index+1)*adventureDropWallMix)
		if state%100 >= uint32(stage.WallDropChance) {
			continue
		}
		state = mixAdventureDropState(state + adventureDropNPCMix)
		selected := selectAdventureWallMaterial(candidates, state%uint32(len(candidates)), mixAdventureDropState(state^adventureDropNPCMix))
		quantities[selected.ItemID] += uint32(selected.Quantity) + uint32(stage.materialQuantityBonus)
	}

	items := make([]AdventureWallItem, 0, len(quantities))
	for _, candidate := range candidates {
		if quantity := quantities[candidate.ItemID]; quantity > 0 {
			items = append(items, AdventureWallItem{ItemID: candidate.ItemID, Quantity: quantity})
		}
	}
	return items, nil
}

func selectAdventureWallMaterial(candidates []AdventureNPCDropItem, draw, rarityDraw uint32) AdventureNPCDropItem {
	selected := candidates[int(draw)]
	if selected.MaterialRarityWeight == 0 {
		return selected
	}
	return candidates[selectAdventureListedMaterial(candidates, rarityDraw)]
}

func mixAdventureDropState(state uint32) uint32 {
	state ^= state >> 16
	state *= 0x7FEB352D
	state ^= state >> 15
	state *= 0x846CA68B
	state ^= state >> 16
	return state
}
