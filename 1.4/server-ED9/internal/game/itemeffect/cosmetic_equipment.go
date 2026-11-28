package itemeffect

import (
	_ "embed"
	"encoding/json"
)

//go:embed cosmetic_equipment.json
var cosmeticEquipmentJSON []byte

var cosmeticEquipmentIDs = func() map[uint32]bool {
	var items []struct {
		ID uint32 `json:"item_id"`
	}
	if err := json.Unmarshal(cosmeticEquipmentJSON, &items); err != nil {
		panic(err)
	}
	ids := make(map[uint32]bool, len(items))
	for _, item := range items {
		ids[item.ID] = true
	}
	return ids
}()

// EquipmentRewardDisabled covers the reviewed shop appearances and wedding
// rings. The identities also suppress rewards from old installed descriptions.
func EquipmentRewardDisabled(itemID uint32) bool {
	return cosmeticEquipmentIDs[itemID]
}
