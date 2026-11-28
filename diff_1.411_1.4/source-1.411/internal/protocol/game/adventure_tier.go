package game

// AdventureCombatStats is the reviewed PVEDATA row, independent of balances.
type AdventureCombatStats struct {
	HP, BombCount, BombPower, Speed uint32
	BombRecoverySeconds             float32
}

func AdventureStatsForLevel(level byte) AdventureCombatStats {
	return adventureCombatStats[min(int(level), MaxAdventureLevel)]
}

// AdventureCombatPoints changes only the scene's PVEDATA lookup. It never
// changes persisted courage, profile progress, rewards or leaderboard points.
// Recheck the real level each scene, including courage penalties or GM changes
// since this preference was saved. A low-HP account cannot unlock higher HP.
func AdventureCombatPoints(points int64, override *byte) int64 {
	if override == nil || *override > MaxAdventureLevel {
		return points
	}
	actual := AdventureRankForPoints(points)
	if AdventureStatsForLevel(*override).HP >= AdventureStatsForLevel(actual.Level).HP {
		return points
	}
	return adventurePointThresholds[*override]
}

// The native combat field is still a DWORD. Full courage remains int64 until
// this final wire conversion, including the level 31..40 presentation adapter.
func AdventureCombatClientPoints(points int64, override *byte) uint32 {
	return AdventureClientPoints(AdventureCombatPoints(points, override))
}
