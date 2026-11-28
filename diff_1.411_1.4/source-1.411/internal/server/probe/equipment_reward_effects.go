package probe

import (
	"math"
	"time"

	"qqtang/internal/game/itemeffect"
	"qqtang/internal/protocol/game"
)

// Equipment bonuses are additive across worn items, never across owned
// quantities, other roles, collected items or duplicate inventory projections.
func (server *Server) equipmentRewardPercent(profile game.PlayerProfile, roleID byte, kind itemeffect.Kind, trigger itemeffect.Trigger) uint32 {
	if server == nil || server.itemEffectCatalog == nil || roleID == 0 {
		return 0
	}
	now := time.Now()
	seen := make(map[uint16]bool)
	var percent uint64
	for _, item := range profile.Inventory {
		if item.ItemStatus != game.ItemStatusActive || item.ItemRoleID != roleID || !item.ActiveAt(now) || seen[item.ItemID] {
			continue
		}
		seen[item.ItemID] = true
		definition, ok := server.itemEffectCatalog.Lookup(uint32(item.ItemID))
		if !ok || definition.Source != itemeffect.SourceEquipment {
			continue
		}
		for _, rule := range definition.Rules {
			if rule.Kind == kind && rule.Trigger == trigger && rule.Status == itemeffect.StatusImplemented && rule.Percent > 0 {
				percent += uint64(rule.Percent)
			}
		}
	}
	// Equipment and backgrounds share a maximum 20% bonus for competitive
	// points / adventure courage. VIP, staff, pet and event bonuses are applied
	// separately by their existing layers and are intentionally untouched.
	if kind == itemeffect.KindPointsPercent || kind == itemeffect.KindCouragePercent {
		return uint32(min(percent, uint64(20)))
	}
	return uint32(min(percent, math.MaxUint32))
}

func addEquipmentRewardPercent(base, percent uint32) uint32 {
	return uint32(min(uint64(base)+uint64(base)*uint64(percent)/100, math.MaxUint32))
}
