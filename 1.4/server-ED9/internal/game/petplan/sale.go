package petplan

// CardSalePrice accepts inventory card IDs only, never pet entity/type IDs.
// Unknown ranks intentionally have no fallback. C12's historical E means D.
func CardSalePrice(itemID uint16) (uint32, bool) {
	pet, ok := ByCardItem(itemID)
	if !ok {
		return 0, false
	}
	// The reviewed Dolphin card is the only per-card sale-price exception.
	// Keep its S rank/talents and every other rank-based quote unchanged.
	if itemID == 28052 {
		return 4000, true
	}
	return rankSalePrice(pet.Rank)
}

func rankSalePrice(rank Rank) (uint32, bool) {
	switch rank {
	case RankS:
		return 40000, true
	case RankA:
		return 800, true
	case RankB:
		return 800, true
	case RankC:
		return 200, true
	case RankD:
		return 100, true
	default:
		return 0, false
	}
}
