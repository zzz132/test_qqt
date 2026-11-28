package mapdata

import (
	"encoding/binary"
	"sort"

	"qqtang/internal/game/petplan"
)

// WithContestSAPetDropBonus derives the contest view from the shared rules.
// Clone the group slice and pet records before changing probabilities: ordinary
// rooms, other contests and the immutable base catalog may share these values.
func (stage AdventureStageRule) WithContestSAPetDropBonus() AdventureStageRule {
	if stage.contestSAPetBonusApplied {
		return stage
	}
	stage.contestSAPetBonusApplied = true
	stage.NPCDropGroups = append([]AdventureNPCDropGroup(nil), stage.NPCDropGroups...)
	for index := range stage.NPCDropGroups {
		group := &stage.NPCDropGroups[index]
		weighted := false
		for _, item := range group.NormalItems {
			weighted = weighted || item.Kind == "pet-card" && item.Weight > 0 && contestSAPetCard(item.ItemID)
		}
		if weighted && group.DropCount > 0 && group.DropChance > 0 {
			// A direct S/A roll can coexist with a weighted A roll. Reweight
			// the complete original result, otherwise doubling the direct roll
			// would reduce the fallback A probability before its own bonus.
			group.contestSAPetResample = true
			if !group.contestSAPetChanceReady {
				group.contestSAPetChance = contestSAPositiveChance(*group)
				group.contestSAPetChanceReady = true
			}
			continue
		}
		if pet := group.PetDrop; pet != nil && contestSAPetCard(pet.ItemID) {
			copy := *pet
			copy.ChancePercent = byte(min(uint16(pet.ChancePercent)*2, 100))
			group.PetDrop = &copy
		}
	}
	return stage
}

// Calculate the original probability that the complete inventory contains at
// least one S/A card. Equal-weight non-targets are interchangeable while no
// target has been drawn, so memoizing their remaining counts avoids enumerating
// all ordered samples. This runs at catalog loading, not once per NPC death.
func contestSAPositiveChance(group AdventureNPCDropGroup) float64 {
	var direct float64
	if group.PetDrop != nil {
		direct = float64(group.PetDrop.ChancePercent) / 100
	}
	var targetWeight uint64
	byWeight := map[uint16]uint16{}
	for _, item := range group.NormalItems {
		if item.Weight == 0 {
			continue
		}
		if item.Kind == "pet-card" && contestSAPetCard(item.ItemID) {
			targetWeight += uint64(item.Weight)
		} else {
			byWeight[item.Weight]++
		}
	}
	weighted := 0.0
	if targetWeight > 0 && group.DropCount > 0 && group.DropChance > 0 {
		weights := make([]int, 0, len(byWeight))
		for weight := range byWeight {
			weights = append(weights, int(weight))
		}
		sort.Ints(weights)
		counts := make([]uint16, len(weights))
		for i, w := range weights {
			counts[i] = byWeight[uint16(w)]
		}
		memo := map[string]float64{}
		var avoid func(int) float64
		avoid = func(draws int) float64 {
			if draws == 0 {
				return 1
			}
			key := make([]byte, 2+len(counts)*2)
			binary.LittleEndian.PutUint16(key, uint16(draws))
			total := targetWeight
			for i, c := range counts {
				binary.LittleEndian.PutUint16(key[2+i*2:], c)
				total += uint64(weights[i]) * uint64(c)
			}
			if value, known := memo[string(key)]; known {
				return value
			}
			probability := 0.0
			for i, c := range counts {
				if c > 0 {
					counts[i]--
					probability += float64(uint64(weights[i])*uint64(c)) / float64(total) * avoid(draws-1)
					counts[i]++
				}
			}
			memo[string(key)] = probability
			return probability
		}
		weighted = (1 - avoid(min(int(group.DropCount), len(group.NormalItems)))) * float64(group.DropChance) / 100
	}
	positive := (1 - direct) * weighted
	if group.PetDrop != nil && contestSAPetCard(group.PetDrop.ItemID) {
		positive += direct
	}
	return max(0, min(positive, 1))
}

func contestSAInventory(items []AdventureNPCDropItem) bool {
	for _, item := range items {
		if item.Kind == "pet-card" && contestSAPetCard(item.ItemID) {
			return true
		}
	}
	return false
}

// Rejection sampling reweights full original inventories, not individual pool
// weights: every S/A-positive outcome has factor 2, preserving the original
// conditional distribution, quantities, slot count and multi-pet correlation.
// For baseline Q<=1/2, accept positives with 1 and negatives with
// (1-2Q)/(2*(1-Q)); total acceptance is 1/2 and every S/A marginal doubles.
// The whole positive class saturates at 100% for hypothetical high-rate pools.
func (stage AdventureStageRule) contestSAPetInventory(group AdventureNPCDropGroup, itemSeed uint32, first []AdventureNPCDropItem) []AdventureNPCDropItem {
	q := group.contestSAPetChance
	if q <= 0 {
		return first
	}
	accept := 0.0
	if q < 0.5 {
		accept = (1 - 2*q) / (2 * (1 - q))
	}
	selected := first
	for attempt := uint32(0); attempt < 128; attempt++ {
		if attempt > 0 {
			seed := mixAdventureDropState(itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(group.BossID)*adventureDropNPCMix ^ 0x23A19E57 ^ attempt*0x9E3779B9)
			selected = stage.selectNPCDropInventory(group, seed)
		}
		if contestSAInventory(selected) {
			return selected
		}
		roll := mixAdventureDropState(itemSeed ^ stage.MapID*adventureDropMapMix ^ uint32(group.BossID)*adventureDropNPCMix ^ 0xF49C2A61 ^ attempt*0x85EBCA6B)
		if float64(roll) < accept*4294967296.0 {
			return selected
		}
	}
	// The independent-proposal model reaches this bound with probability 2^-128.
	// Keep bounded work and an original valid inventory even for a hostile seed.
	return first
}

var contestSACards = func() map[uint32]bool {
	cards := map[uint32]bool{}
	for _, pet := range petplan.All() {
		if pet.Rank == petplan.RankS || pet.Rank == petplan.RankA {
			cards[uint32(pet.CardItemID)] = true
		}
	}
	return cards
}()

func contestSAPetCard(itemID uint32) bool { return contestSACards[itemID] }
