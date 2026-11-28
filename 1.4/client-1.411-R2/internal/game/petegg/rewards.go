// Package petegg defines the contents of freely collectible Boss pet-drop eggs.
package petegg

import "qqtang/internal/game/petplan"

// SceneID is a scene-only shell, never an inventory item or a pet card.
const SceneID = uint32(34990)

type Reward struct {
	ItemID   uint16
	Quantity uint32
}

func IsCard(id uint32) bool { return id >= 28001 && id <= 28078 || petplan.IsPlanCard(id) }

// Supplement uses a separate server random stream; it cannot change the pet roll.
func Supplement(roll uint32) Reward {
	if roll >= 100 {
		return Reward{}
	}
	limits := []struct {
		end    uint32
		reward Reward
	}{
		{70, Reward{}}, {78, Reward{26002, 1}}, {83, Reward{26003, 1}},
		{85, Reward{26004, 1}}, {86, Reward{26010, 2}}, {88, Reward{26009, 1}},
		{95, Reward{26005, 1}}, {99, Reward{26006, 1}}, {100, Reward{26007, 1}},
	}
	for _, entry := range limits {
		if roll < entry.end {
			return entry.reward
		}
	}
	return Reward{}
}

func (r Reward) Valid() bool {
	if r.ItemID == 0 {
		return r.Quantity == 0
	}
	if IsCard(uint32(r.ItemID)) {
		return r.Quantity == 1
	}
	for n := uint32(0); n < 100; n++ {
		if candidate := Supplement(n); candidate.ItemID != 0 && candidate == r {
			return true
		}
	}
	return false
}
