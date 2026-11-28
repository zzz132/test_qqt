package game

import "sort"

// InventoryPage is a view, never a saveable account snapshot. Ownership stays
// complete in PlayerProfile.Inventory and ToLocalLoginConfig for persistence.
type InventoryPage struct {
	Index, Pages, Total int
	Items               []ItemInfo
}

// ClientInventoryPage keeps the current role's equipped items and native room
// cards in every page, then pages the remaining kinds. No retail structure or
// 500-entry wire bound is enlarged. All kinds remain reachable by paging.
func (profile PlayerProfile) ClientInventoryPage(page int) InventoryPage {
	items := profile.ToLocalLoginConfig().Items
	result := InventoryPage{Pages: 1, Total: len(items)}
	if len(items) <= MaxItemInfoCount {
		result.Items = items
		return result
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ItemID < items[j].ItemID })
	pinned, rest := make([]ItemInfo, 0), make([]ItemInfo, 0)
	for _, item := range items {
		keep := item.ItemStatus == ItemStatusActive && (item.ItemRoleID == 0 || item.ItemRoleID == profile.GameInfo.RoleID)
		switch item.ItemID {
		case SinglePlayerAdventureCardItemID, SinglePlayerBossCardItemID, CompetitiveAICardItemID, 294:
			keep = true
		}
		if keep {
			pinned = append(pinned, item)
		} else {
			rest = append(rest, item)
		}
	}
	// Malformed legacy statuses must not turn a zero page size into a login
	// failure or hide ownership permanently. Fall back to ordinary paging.
	if len(pinned) >= MaxItemInfoCount {
		pinned, rest = nil, items
	}
	size := MaxItemInfoCount - len(pinned)
	result.Pages = max(1, (len(rest)+size-1)/size)
	result.Index = max(0, min(page, result.Pages-1))
	start := result.Index * size
	result.Items = append(pinned, rest[start:min(start+size, len(rest))]...)
	return result
}
