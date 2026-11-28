package application

import (
	"fmt"
	"math"
	"time"

	"qqtang/internal/game/authoreditems"
	"qqtang/internal/game/equipment"
	"qqtang/internal/protocol/game"
)

const BossEquipmentPeriodSeconds = 30 * game.ItemPeriodSecondsPerDay

// Both competitive Boss and adventure loot enter this settlement path after
// validated pickup accounting. Equipment contributes one 30-day term per
// pickup, not a permanent quantity stack. Other drops retain their stock rules.
func addCollectedInventoryItems(updated *game.PlayerProfile, collectedItems map[uint32]uint32, catalog *equipment.Catalog) error {
	if updated == nil {
		return fmt.Errorf("collected-item profile is nil")
	}
	now := time.Now().UTC()
	for itemID, quantity := range collectedItems {
		if itemID == 0 || itemID > math.MaxUint16 {
			return fmt.Errorf("collected item ID %d is outside uint16 inventory range", itemID)
		}
		if quantity == 0 {
			continue
		}
		index := inventoryIndex(updated.Inventory, uint16(itemID))
		item := game.ItemInfo{ItemID: uint16(itemID)}
		if index >= 0 {
			item = updated.Inventory[index]
		}
		if _, cosmetic := catalog.Lookup(item.ItemID); cosmetic || authoreditems.IsTigerArmor(itemID) {
			// Existing legitimate permanent ownership must not be shortened by a
			// random drop. Originless legacy permanent grants are preserved too.
			if item.NumOfItem > 0 && (item.BuyTime == 0 || item.AvailPeriod == game.LocalPermanentAvailablePeriod) {
				continue
			}
			period := uint64(quantity) * uint64(BossEquipmentPeriodSeconds)
			if item.ActiveAt(now) {
				period += uint64(int64(item.BuyTime) + int64(item.AvailPeriod) - now.Unix())
			}
			if period >= uint64(game.LocalPermanentAvailablePeriod) {
				return fmt.Errorf("collected equipment %d term exceeds supported duration", itemID)
			}
			item.NumOfItem, item.BuyTime, item.AvailPeriod = 1, uint32(now.Unix()), uint32(period)
			if index >= 0 {
				updated.Inventory[index] = item
			} else {
				updated.Inventory = append(updated.Inventory, item)
			}
			continue
		}
		if err := updated.SetPermanentInventoryItem(item.ItemID, saturatingAdd(item.NumOfItem, quantity)); err != nil {
			return fmt.Errorf("add collected item %d: %w", itemID, err)
		}
	}
	return nil
}
