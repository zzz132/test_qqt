package match

import (
	"fmt"
	"math/rand/v2"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/protocol/game"
)

// Battle mutex is held. Freeze the one victory drop across retries/handoffs.
func (b *CompetitiveBattle) princeEquipmentLocked() uint32 {
	if b.princeEquipment == 0 {
		b.princeEquipment = princeEquipmentForRoll(b.bossID == GoldenPrinceID, rand.IntN(100))
	}
	return b.princeEquipment
}

func princeEquipmentForRoll(inner bool, roll int) uint32 {
	const (
		helmet = iota
		armor
		cape
		lance
		bubble
		background
	)
	pool := authoreditems.TigerArmorPool(inner)
	switch {
	case roll < 5:
		return pool[bubble]
	case roll < 15:
		return pool[armor]
	case roll < 30:
		return pool[helmet]
	case roll < 50:
		return pool[cape]
	case roll < 70:
		return pool[lance]
	default:
		return pool[background]
	}
}

// ConfirmPrinceEquipmentPlacement freezes the owner's chosen floor cell.
func (b *CompetitiveBattle) ConfirmPrinceEquipmentPlacement(reporter uint16, tick uint32, item game.GameItem) (game.GameItem, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if reporter != b.arbitratorID || !b.concluded || !b.bossVictoryGrace || tick != b.bossVictoryClientTime || b.princeEquipment == 0 {
		return game.GameItem{}, fmt.Errorf("equipment placement outside prince victory owner/epoch")
	}
	if item.ItemID != b.princeEquipment {
		return game.GameItem{}, fmt.Errorf("equipment placement changed item identity")
	}
	if b.princeEquipmentPlacement.ItemID == 0 {
		b.princeEquipmentPlacement = item
	}
	// A replay or a new owner receives the immutable original placement.
	return b.princeEquipmentPlacement, nil
}

func (b *CompetitiveBattle) princeEquipmentPickupCellLocked(itemID uint32, x, y uint16) bool {
	item := b.princeEquipmentPlacement
	return item.ItemID == itemID && uint16(item.Row) == y/40 && uint16(item.Col) == x/40
}
