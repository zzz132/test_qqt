package game

// AdventureClientLevelStep is the size of one native DWORD level interval.
// It keeps every 30..40 level below signed INT_MAX as well as UINT_MAX, since
// the legacy XML percentage reader uses signed comparisons and FILD.
const AdventureClientLevelStep uint32 = 100_000_000

// AdventureClientPoints transports level and progress through the original
// 32-bit ExtPoint slot. Original 0..29 balances retain their byte-for-byte
// representation. Only the client presentation/gameplay reader uses this
// projection; persistence, settlement, GM and rankings always use int64.
func AdventureClientPoints(points int64) uint32 {
	if points <= 0 {
		return 0
	}
	if points <= LegacyAdventureExperience {
		return uint32(points)
	}
	rank := AdventureRankForPoints(points)
	start := uint32(LegacyAdventureExperience) + uint32(rank.Level-LegacyAdventureLevel)*AdventureClientLevelStep
	if rank.Level == MaxAdventureLevel {
		return start
	}
	width := adventurePointThresholds[int(rank.Level)+1] - rank.MinPoints
	progress := (points - rank.MinPoints) * int64(AdventureClientLevelStep) / width
	return start + uint32(progress)
}
